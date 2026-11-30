#include "ApiSpec.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QRegularExpression>
#include <QSet>

#include <algorithm>
#include <vector>

// Records the original key order of every "properties" object in the raw JSON text
// (QJsonObject keeps keys sorted, but forms should follow the order of the spec).
struct PropertyOrderScanner {
    static QHash<QString, QStringList> scan(const QByteArray &s)
    {
        struct Frame {
            bool isObject;
            bool isProps;
            bool expectKey;
            QString lastKey;
            QStringList keys;
        };
        QHash<QString, QStringList> out;
        std::vector<Frame> stack;
        stack.reserve(64);
        const qsizetype n = s.size();
        qsizetype i = 0;
        while (i < n) {
            const char c = s[i];
            if (c == '"') {
                const qsizetype start = ++i;
                while (i < n && s[i] != '"') {
                    if (s[i] == '\\')
                        ++i;
                    ++i;
                }
                if (!stack.empty() && stack.back().isObject && stack.back().expectKey) {
                    Frame &f = stack.back();
                    f.lastKey = QString::fromUtf8(s.constData() + start, i - start);
                    if (f.isProps)
                        f.keys << f.lastKey;
                    f.expectKey = false;
                }
                ++i;
                continue;
            }
            if (c == '{' || c == '[') {
                const bool props = c == '{' && !stack.empty() && stack.back().isObject
                                   && stack.back().lastKey == QLatin1String("properties");
                stack.push_back({c == '{', props, c == '{', {}, {}});
            } else if (c == '}' || c == ']') {
                if (!stack.empty()) {
                    const Frame f = std::move(stack.back());
                    stack.pop_back();
                    if (f.isProps && f.keys.size() > 1) {
                        QStringList sorted = f.keys;
                        sorted.sort();
                        out.insert(sorted.join(QChar(0x1f)), f.keys);
                    }
                }
            } else if (c == ',') {
                if (!stack.empty() && stack.back().isObject)
                    stack.back().expectKey = true;
            }
            ++i;
        }
        return out;
    }
};

namespace {
QString humanize(const QString &key)
{
    QString s = key;
    s.replace(u'_', u' ');
    if (!s.isEmpty())
        s[0] = s[0].toUpper();
    return s;
}

QStringList methodsOf(const QJsonObject &item)
{
    QStringList m;
    for (const char *k : {"get", "put", "post", "delete"})
        if (item.contains(QLatin1String(k)))
            m << QString::fromLatin1(k).toUpper();
    return m;
}

QStringList toStringList(const QJsonValue &v)
{
    QStringList out;
    for (const QJsonValue &e : v.toArray())
        out << (e.isString() ? e.toString() : QString::number(e.toDouble()));
    return out;
}
} // namespace

QSharedPointer<ApiSpec> ApiSpec::fromJson(const QByteArray &json, QString *error)
{
    QJsonParseError pe{};
    const QJsonDocument doc = QJsonDocument::fromJson(json, &pe);
    if (!doc.isObject() || !doc.object().contains(QStringLiteral("paths"))) {
        if (error)
            *error = doc.isNull() ? pe.errorString() : QStringLiteral("Not an OpenAPI document");
        return {};
    }
    auto spec = QSharedPointer<ApiSpec>::create();
    spec->m_root = doc.object();
    spec->m_paths = spec->m_root.value(u"paths").toObject();
    spec->m_propertyOrder = PropertyOrderScanner::scan(json);
    spec->build();
    return spec;
}

QStringList ApiSpec::orderedKeys(const QJsonObject &properties) const
{
    const QStringList keys = properties.keys();
    QStringList sorted = keys;
    sorted.sort();
    const auto it = m_propertyOrder.constFind(sorted.join(QChar(0x1f)));
    return (it != m_propertyOrder.constEnd() && it->size() == keys.size()) ? *it : keys;
}

QJsonObject ApiSpec::resolve(const QJsonValue &schema, int depth) const
{
    if (depth > 16 || !schema.isObject())
        return {};
    QJsonObject o = schema.toObject();

    if (o.contains(u"$ref")) {
        const QString ref = o.value(u"$ref").toString();
        QJsonValue target = m_root;
        for (const QString &part : ref.mid(2).split(u'/'))
            target = target.toObject().value(part);
        QJsonObject r = resolve(target, depth + 1);
        for (auto it = o.begin(); it != o.end(); ++it)
            if (it.key() != QLatin1String("$ref"))
                r.insert(it.key(), it.value());
        return r;
    }

    const char *combiner = o.contains(u"allOf") ? "allOf" : o.contains(u"oneOf") ? "oneOf" : o.contains(u"anyOf") ? "anyOf" : nullptr;
    if (combiner) {
        QJsonObject merged;
        QJsonObject props;
        QJsonArray order;
        QJsonArray required;
        auto mergeProps = [&](const QJsonObject &r) {
            const QJsonObject p = r.value(u"properties").toObject();
            const QJsonArray ord = r.value(u"x-order").toArray();
            const QStringList keys = ord.isEmpty() ? orderedKeys(p) : toStringList(ord);
            for (const QString &k : keys) {
                if (!props.contains(k))
                    order.append(k);
                props.insert(k, p.value(k));
            }
            for (const QJsonValue &req : r.value(u"required").toArray())
                required.append(req);
        };
        for (const QJsonValue &part : o.value(QLatin1String(combiner)).toArray()) {
            const QJsonObject r = resolve(part, depth + 1);
            mergeProps(r);
            for (auto it = r.begin(); it != r.end(); ++it)
                if (!merged.contains(it.key()) && it.key() != QLatin1String("properties")
                    && it.key() != QLatin1String("x-order") && it.key() != QLatin1String("required"))
                    merged.insert(it.key(), it.value());
        }
        if (o.contains(u"properties"))
            mergeProps(o);
        for (auto it = o.begin(); it != o.end(); ++it)
            if (it.key() != QLatin1String(combiner) && it.key() != QLatin1String("properties"))
                merged.insert(it.key(), it.value());
        if (!props.isEmpty()) {
            merged.insert(QStringLiteral("properties"), props);
            merged.insert(QStringLiteral("x-order"), order);
            merged.insert(QStringLiteral("required"), required);
            if (!merged.contains(u"type"))
                merged.insert(QStringLiteral("type"), QStringLiteral("object"));
        }
        return merged;
    }

    if (o.contains(u"properties") && !o.contains(u"x-order")) {
        QJsonArray order;
        for (const QString &k : orderedKeys(o.value(u"properties").toObject()))
            order.append(k);
        o.insert(QStringLiteral("x-order"), order);
    }
    return o;
}

QString SpecEndpoint::boundPath() const
{
    return ApiSpec::fillParams(path, bound);
}

QString SpecEndpoint::boundItemPath() const
{
    return ApiSpec::fillParams(itemPath, bound);
}

QString ApiSpec::fillParams(QString path, const QHash<QString, QString> &values)
{
    for (auto it = values.begin(); it != values.end(); ++it)
        path.replace(u'{' + it.key() + u'}', it.value());
    return path;
}

// "#/x-schemas/modem_select" -> the variant whose "devices" list contains the model.
QJsonValue ApiSpec::xschema(const QJsonValue &v, const QString &model) const
{
    QJsonValue t = v;
    if (v.isObject() && v.toObject().contains(u"$ref")) {
        t = m_root;
        for (const QString &part : v.toObject().value(u"$ref").toString().mid(2).split(u'/'))
            t = t.toObject().value(part);
    }
    if (!t.isArray())
        return t;
    const QJsonArray variants = t.toArray();
    for (const QJsonValue &var : variants) {
        for (const QJsonValue &d : var.toObject().value(u"devices").toArray())
            if (!model.isEmpty() && model.startsWith(d.toString(), Qt::CaseInsensitive))
                return var;
    }
    return variants.isEmpty() ? QJsonValue() : variants.first();
}

QList<SpecParam> ApiSpec::paramsOf(const QJsonObject &item, const QStringList &names) const
{
    // Path parameters are declared on the path item or on its operations.
    QHash<QString, QJsonObject> defs;
    auto collect = [&](const QJsonArray &list) {
        for (const QJsonValue &p : list) {
            const QJsonObject o = resolve(p);
            if (o.value(u"in").toString() == QLatin1String("path"))
                defs.insert(o.value(u"name").toString(), o);
        }
    };
    collect(item.value(u"parameters").toArray());
    for (const char *m : {"get", "post", "put", "delete"})
        collect(item.value(QLatin1String(m)).toObject().value(u"parameters").toArray());

    static const QRegularExpression fieldRe(QStringLiteral(R"(\[\*\]\.([A-Za-z0-9_\-]+))"));
    QList<SpecParam> out;
    for (const QString &n : names) {
        const QJsonObject d = defs.value(n);
        const QJsonObject xw = d.value(u"x-web").toObject();
        SpecParam p;
        p.name = n;
        p.label = xw.value(u"pretty").toString();
        if (p.label.isEmpty())
            p.label = d.value(u"description").toString();
        if (p.label.isEmpty())
            p.label = humanize(n);
        p.source = xw.value(u"parameter_endpoint").toString();
        const auto m = fieldRe.match(xw.value(u"parameter_filter").toString());
        p.field = m.hasMatch() ? m.captured(1) : QStringLiteral("id");
        out << p;
    }
    return out;
}

QList<SpecField> ApiSpec::fields(const QJsonObject &schemaIn, const QString &model) const
{
    const QJsonObject schema = resolve(schemaIn);
    const QJsonObject props = schema.value(u"properties").toObject();
    const QStringList order = toStringList(schema.value(u"x-order"));
    const QSet<QString> required = [&] {
        QSet<QString> s;
        for (const QJsonValue &v : schema.value(u"required").toArray())
            s.insert(v.toString());
        return s;
    }();
    static const QRegularExpression secretRe(QStringLiteral("pass|secret|psk|private_key|token|_key$"),
                                             QRegularExpression::CaseInsensitiveOption);

    QList<SpecField> out;
    for (const QString &key : order.isEmpty() ? props.keys() : order) {
        const QJsonObject p = resolve(props.value(key));
        const QJsonObject xw = p.value(u"x-web").toObject();
        if (p.value(u"deprecated").toBool() || xw.value(u"hidden").toBool())
            continue;

        SpecField f;
        f.key = key;
        f.label = xw.value(u"pretty").toString();
        if (f.label.isEmpty())
            f.label = humanize(key);
        f.description = p.value(u"description").toString();
        f.type = p.value(u"type").toString();
        f.format = p.value(u"format").toString();
        f.group = xw.value(u"group").toString();
        f.defaultValue = p.value(u"default");
        f.readOnly = p.value(u"readOnly").toBool() || key == QLatin1String("id");
        f.required = required.contains(key);
        f.unique = xw.value(u"unique").toBool();

        QJsonObject enumSource = p;
        if (f.type == QLatin1String("array")) {
            f.isArray = true;
            enumSource = resolve(p.value(u"items"));
        }
        f.enumValues = toStringList(enumSource.value(u"enum"));
        // Model-dependent option lists (modems, SIM cards, events...) live in x-schemas.
        if (xw.contains(u"enum-depends")) {
            const QJsonObject variant = xschema(xw.value(u"enum-depends"), model).toObject();
            const QStringList values = toStringList(variant.value(u"values"));
            if (!values.isEmpty())
                f.enumValues = values;
            const QJsonObject vp = variant.value(u"enum-pretty").toObject();
            for (auto it = vp.begin(); it != vp.end(); ++it)
                f.enumPretty.insert(it.key(), it.value().toString());
        }
        QJsonValue prettyV = xw.value(u"enum-pretty");
        if (prettyV.isObject() && prettyV.toObject().contains(u"$ref")) {
            prettyV = xschema(prettyV, model);
            if (prettyV.toObject().contains(u"enum-pretty"))
                prettyV = prettyV.toObject().value(u"enum-pretty");
        }
        const QJsonObject pretty = prettyV.toObject();
        for (auto it = pretty.begin(); it != pretty.end(); ++it)
            if (it.value().isString())
                f.enumPretty.insert(it.key(), it.value().toString());

        f.inputType = xw.value(u"input-type").toString();
        if (f.format == QLatin1String("binary"))
            f.inputType = QStringLiteral("file");
        if (f.inputType.isEmpty()) {
            if (f.type == QLatin1String("boolean") || f.format == QLatin1String("is_bool"))
                f.inputType = QStringLiteral("switch");
            else if (!f.enumValues.isEmpty())
                f.inputType = f.isArray ? QStringLiteral("multiselect") : QStringLiteral("select");
            else
                f.inputType = QStringLiteral("input");
        }
        if (f.inputType == QLatin1String("multiselect"))
            f.isArray = true;

        for (const QJsonValue &d : xw.value(u"depends").toArray())
            if (d.isObject())
                f.depends << d.toObject();
        for (const QJsonValue &d : xw.value(u"require-depends").toArray())
            if (d.isObject())
                f.requireDepends << d.toObject();

        f.secret = f.type == QLatin1String("string") && f.inputType == QLatin1String("input")
                   && secretRe.match(key).hasMatch();
        out << f;
    }
    return out;
}

QJsonObject ApiSpec::operation(const QString &path, const QString &method) const
{
    return m_paths.value(path).toObject().value(method.toLower()).toObject();
}

QJsonObject ApiSpec::requestSchemaRaw(const QString &path, const QString &method, QString *bodyType) const
{
    const QJsonObject body = resolve(operation(path, method).value(u"requestBody"));
    const QJsonObject content = body.value(u"content").toObject();
    if (content.contains(u"multipart/form-data")) {
        if (bodyType)
            *bodyType = QStringLiteral("multipart");
        return resolve(content.value(u"multipart/form-data").toObject().value(u"schema"));
    }
    if (content.contains(u"application/json")) {
        if (bodyType)
            *bodyType = QStringLiteral("json");
        return resolve(content.value(u"application/json").toObject().value(u"schema"));
    }
    if (bodyType)
        bodyType->clear();
    return {};
}

QJsonObject ApiSpec::bodySchema(const QString &path, const QString &method) const
{
    QString type;
    const QJsonObject schema = requestSchemaRaw(path, method, &type);
    if (type == QLatin1String("multipart"))
        return schema;
    QJsonObject data = resolve(schema.value(u"properties").toObject().value(u"data"));
    if (data.value(u"type").toString() == QLatin1String("array"))
        data = resolve(data.value(u"items"));
    return data;
}

QJsonObject ApiSpec::responseDataSchema(const QString &path, const QString &method) const
{
    const QJsonObject responses = operation(path, method).value(u"responses").toObject();
    const QJsonObject resp = resolve(responses.contains(u"200") ? responses.value(u"200") : responses.value(u"201"));
    const QJsonObject schema = resolve(resp.value(u"content").toObject().value(u"application/json").toObject().value(u"schema"));
    return resolve(schema.value(u"properties").toObject().value(u"data"));
}

QJsonValue ApiSpec::responseExample(const QString &path, const QString &method) const
{
    const QJsonObject responses = operation(path, method).value(u"responses").toObject();
    const QJsonObject resp = resolve(responses.contains(u"200") ? responses.value(u"200") : responses.value(u"201"));
    const QJsonObject json = resp.value(u"content").toObject().value(u"application/json").toObject();
    const QJsonObject examples = json.value(u"examples").toObject();
    for (auto it = examples.begin(); it != examples.end(); ++it) {
        const QJsonObject ex = resolve(it.value());
        if (ex.contains(u"value"))
            return ex.value(u"value");
    }
    if (json.contains(u"example"))
        return json.value(u"example");
    const QJsonObject schema = resolve(json.value(u"schema"));
    const QJsonObject xex = schema.value(u"x-examples").toObject();
    if (!xex.isEmpty())
        return xex.begin().value();
    return QJsonValue::Undefined;
}

QStringList ApiSpec::responseContentTypes(const QString &path, const QString &method) const
{
    const QJsonObject responses = operation(path, method).value(u"responses").toObject();
    const QJsonObject resp = resolve(responses.contains(u"200") ? responses.value(u"200") : responses.value(u"201"));
    return resp.value(u"content").toObject().keys();
}

QJsonObject ApiSpec::itemSchema(const SpecEndpoint &ep) const
{
    auto nonEmpty = [](const QJsonObject &o) { return !o.value(u"properties").toObject().isEmpty(); };
    QList<QJsonObject> candidates;
    if (ep.kind == SpecEndpoint::Collection) {
        if (!ep.itemPath.isEmpty() && ep.itemMethods.contains(QLatin1String("PUT")))
            candidates << bodySchema(ep.itemPath, QStringLiteral("PUT"));
        if (ep.methods.contains(QLatin1String("POST")))
            candidates << bodySchema(ep.path, QStringLiteral("POST"));
        if (ep.methods.contains(QLatin1String("PUT")))
            candidates << bodySchema(ep.path, QStringLiteral("PUT"));
        QJsonObject data = responseDataSchema(ep.path, QStringLiteral("GET"));
        if (data.value(u"type").toString() == QLatin1String("array"))
            data = resolve(data.value(u"items"));
        candidates << data;
    } else {
        if (ep.methods.contains(QLatin1String("PUT")))
            candidates << bodySchema(ep.path, QStringLiteral("PUT"));
        candidates << responseDataSchema(ep.path, QStringLiteral("GET"));
    }
    for (const QJsonObject &c : std::as_const(candidates))
        if (nonEmpty(c))
            return c;
    return {};
}

bool ApiSpec::supports(const SpecEndpoint &ep, const QString &model) const
{
    if (ep.devices.isEmpty() || model.isEmpty())
        return true;
    for (const QString &d : ep.devices)
        if (model.startsWith(d, Qt::CaseInsensitive) || d.compare(model, Qt::CaseInsensitive) == 0)
            return true;
    return false;
}

void ApiSpec::build()
{
    m_apiVersion = m_root.value(u"info").toObject().value(u"version").toString();
    m_firmware = m_root.value(u"x-web").toObject().value(u"firmware_version").toString();

    static const QRegularExpression paramRe(QStringLiteral(R"(\{([^}]+)\})"));
    struct ItemInfo {
        QString path;
        QStringList methods;
    };
    QHash<QString, ItemInfo> items; // collection path -> item path

    for (auto it = m_paths.begin(); it != m_paths.end(); ++it) {
        const QString path = it.key();
        const QJsonObject item = it.value().toObject();
        QString norm = path;
        if (norm.size() > 1 && norm.endsWith(u'/'))
            norm.chop(1);

        SpecEndpoint ep;
        ep.path = path;
        ep.methods = methodsOf(item);
        const QJsonObject xw = item.value(u"x-web").toObject();
        ep.menu = toStringList(xw.value(u"menu"));
        ep.devices = toStringList(xw.value(u"devices"));
        ep.hidden = xw.value(u"hidden").toBool();
        for (const char *m : {"get", "post", "put", "delete"}) {
            const QJsonObject op = item.value(QLatin1String(m)).toObject();
            if (!op.isEmpty() && ep.summary.isEmpty())
                ep.summary = op.value(u"summary").toString();
        }
        for (const QJsonValue &p : item.value(u"get").toObject().value(u"parameters").toArray())
            if (p.toObject().value(u"$ref").toString().endsWith(QLatin1String("/all_options")))
                ep.allOptions = true;
        auto m = paramRe.globalMatch(norm);
        while (m.hasNext())
            ep.pathParams << m.next().captured(1);

        // ".../config/{x}" next to ".../config" is the item endpoint of a collection
        // (also for nested collections: ".../{id}/requests/config/{request_id}").
        if (!ep.pathParams.isEmpty() && norm.endsWith(QStringLiteral("/{%1}").arg(ep.pathParams.last()))) {
            const QString parent = norm.left(norm.lastIndexOf(u'/'));
            if (parent.endsWith(QLatin1String("/config"))) {
                items.insert(parent, {path, ep.methods});
                continue;
            }
        }

        // Path parameters: usable when every one says where its values come from.
        ep.params = paramsOf(item, ep.pathParams);
        bool paramsResolvable = true;
        for (const SpecParam &p : std::as_const(ep.params))
            paramsResolvable &= !p.source.isEmpty();

        const bool get = ep.methods.contains(QLatin1String("GET"));
        if (!ep.pathParams.isEmpty() && !paramsResolvable) {
            ep.kind = SpecEndpoint::Other;
        } else if (norm.contains(QLatin1String("/actions/")) && ep.methods.contains(QLatin1String("POST"))) {
            ep.kind = SpecEndpoint::Action;
        } else if (get && (norm.endsWith(QLatin1String("/config")) || norm.contains(QLatin1String("/config/"))
                           || norm.endsWith(QLatin1String("/global")))) {
            const QJsonObject data = responseDataSchema(path, QStringLiteral("GET"));
            ep.kind = data.value(u"type").toString() == QLatin1String("array") ? SpecEndpoint::Collection
                                                                              : SpecEndpoint::Single;
        } else if (get && (norm.contains(QLatin1String("/status")) || norm.endsWith(QLatin1String("/info")))) {
            ep.kind = SpecEndpoint::Status;
        } else if (get && !norm.endsWith(QLatin1String("/options"))) {
            ep.kind = SpecEndpoint::Status;
        }
        // A per-entry status ("/x/status/{name}") duplicates the list status next to it.
        if (ep.kind == SpecEndpoint::Status && !ep.params.isEmpty() && norm.endsWith(u'}'))
            ep.kind = SpecEndpoint::Other;
        const QString bodyMethod = ep.methods.contains(QLatin1String("POST")) ? QStringLiteral("POST")
                                   : ep.methods.contains(QLatin1String("PUT")) ? QStringLiteral("PUT")
                                                                               : QString();
        if (!bodyMethod.isEmpty())
            requestSchemaRaw(path, bodyMethod, &ep.bodyType);

        m_byPath.insert(norm, int(m_endpoints.size()));
        m_endpoints << ep;
    }

    // Attach item endpoints.
    for (auto it = items.begin(); it != items.end(); ++it) {
        const int idx = m_byPath.value(it.key(), -1);
        if (idx < 0)
            continue;
        SpecEndpoint &ep = m_endpoints[idx];
        ep.itemPath = it->path;
        ep.itemMethods = it->methods;
        // A nested collection whose own GET is missing from the spec still works through its items.
        if (ep.kind == SpecEndpoint::Other && !ep.params.isEmpty()) {
            bool ok = true;
            for (const SpecParam &p : std::as_const(ep.params))
                ok &= !p.source.isEmpty();
            if (ok)
                ep.kind = SpecEndpoint::Collection;
        }
        if (ep.kind == SpecEndpoint::Single)
            ep.kind = SpecEndpoint::Collection;
    }

    // Menu tree (WebUI navigation).
    m_menu = SpecMenuNode{};
    m_menu.title = QStringLiteral("Router");
    for (int i = 0; i < m_endpoints.size(); ++i) {
        QStringList menu = m_endpoints[i].menu;
        if (menu.isEmpty()) {
            const QString first = m_endpoints[i].path.section(u'/', 1, 1);
            menu = {QStringLiteral("Other"), humanize(first)};
        }
        SpecMenuNode *node = &m_menu;
        QStringList pathSoFar;
        for (const QString &title : std::as_const(menu)) {
            pathSoFar << title;
            auto child = std::find_if(node->children.begin(), node->children.end(),
                                      [&](const SpecMenuNode &c) { return c.title == title; });
            if (child == node->children.end()) {
                node->children.push_back(SpecMenuNode{title, pathSoFar, {}, {}});
                node = &node->children.back();
            } else {
                node = &*child;
            }
        }
        node->endpoints << i;
    }
}
