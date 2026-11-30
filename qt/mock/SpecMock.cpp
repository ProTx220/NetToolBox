#include "SpecMock.h"

#include <QDate>
#include <QHttpHeaders>
#include <QJsonDocument>

using Status = QHttpServerResponse::StatusCode;

namespace {
QJsonObject ok(const QJsonValue &data)
{
    return {{"success", true}, {"data", data}};
}

QJsonObject fail(int code, const QString &msg, const QString &source = {})
{
    return {{"success", false},
            {"errors", QJsonArray{QJsonObject{{"code", code}, {"error", msg}, {"source", source}, {"section", ""}}}}};
}

QRegularExpression templateRe(const QString &path)
{
    QString p = path;
    if (p.size() > 1 && p.endsWith(u'/'))
        p.chop(1);
    QString re = QRegularExpression::escape(p);
    re.replace(QRegularExpression(QStringLiteral(R"(\\\{[^}]+\\\})")), QStringLiteral("([^/]+)"));
    return QRegularExpression(u'^' + re + QStringLiteral("/?$"));
}
} // namespace

SpecMock::SpecMock(QSharedPointer<ApiSpec> spec)
    : m_spec(spec)
{
    const auto &eps = spec->endpoints();
    for (int i = 0; i < eps.size(); ++i) {
        m_routes.append({templateRe(eps[i].path), i, false});
        if (!eps[i].itemPath.isEmpty())
            m_routes.append({templateRe(eps[i].itemPath), i, true});
    }
}

QJsonValue SpecMock::sampleValue(const SpecField &f, int n) const
{
    if (!f.defaultValue.isUndefined() && !f.defaultValue.isNull())
        return f.defaultValue;
    const QString k = f.key.toLower();
    if (f.inputType == QLatin1String("switch"))
        return f.type == QLatin1String("boolean") ? QJsonValue(n % 2 == 1) : QJsonValue(n % 2 == 1 ? "1" : "0");
    if (!f.enumValues.isEmpty())
        return f.isArray ? QJsonValue(QJsonArray{f.enumValues.first()}) : QJsonValue(f.enumValues.value(qBound(0, n - 1, int(f.enumValues.size()) - 1)));
    if (f.isArray)
        return QJsonArray{};
    if (f.type == QLatin1String("integer") || f.type == QLatin1String("number"))
        return n;
    if (f.secret)
        return QString();
    if (k == QLatin1String("name") || k.endsWith(QLatin1String("_name")))
        return QStringLiteral("%1_%2").arg(f.label.section(u' ', 0, 0).toLower()).arg(n);
    if (k.contains(QLatin1String("mac")))
        return QStringLiteral("00:1E:42:00:00:%1").arg(n, 2, 10, QChar(u'0'));
    if (k.contains(QLatin1String("port")))
        return QString::number(8000 + n);
    if (k.contains(QLatin1String("ip")) || k.contains(QLatin1String("addr")) || k.contains(QLatin1String("host")))
        return QStringLiteral("192.168.1.%1").arg(10 + n);
    if (k.contains(QLatin1String("mask")))
        return QStringLiteral("255.255.255.0");
    return QString();
}

QJsonObject SpecMock::sampleObject(const QJsonObject &schema, int n) const
{
    QJsonObject o;
    for (const SpecField &f : m_spec->fields(schema))
        if (f.inputType != QLatin1String("file"))
            o.insert(f.key, sampleValue(f, n));
    return o;
}

QJsonArray &SpecMock::collection(const SpecEndpoint &ep, const QString &key)
{
    // Keyed by the concrete path, so every parent of a nested section has its own list.
    auto it = m_collections.find(key);
    if (it != m_collections.end())
        return *it;
    QJsonArray items;
    // Prefer the documented example response; fall back to two generated sections.
    const QJsonValue ex = m_spec->responseExample(ep.path, QStringLiteral("GET"));
    const QJsonArray exData = ex.toObject().value(u"data").toArray();
    if (!exData.isEmpty() && exData.first().isObject()) {
        items = exData;
    } else {
        const QJsonObject schema = m_spec->itemSchema(ep);
        for (int n = 1; n <= 2; ++n) {
            QJsonObject o = sampleObject(schema, n);
            o.insert(QStringLiteral("id"), QStringLiteral("cfg%1").arg(m_nextId++, 4, 16, QChar(u'0')));
            items.append(o);
        }
    }
    return m_collections[key] = items;
}

QJsonObject &SpecMock::single(const SpecEndpoint &ep, const QString &key)
{
    auto it = m_singles.find(key);
    if (it != m_singles.end())
        return *it;
    const QJsonValue ex = m_spec->responseExample(ep.path, QStringLiteral("GET")).toObject().value(u"data");
    QJsonObject o = ex.isObject() ? ex.toObject()
                    : ex.isArray()  ? ex.toArray().at(0).toObject()
                                    : sampleObject(m_spec->itemSchema(ep), 1);
    return m_singles[key] = o;
}

// A little validation so the UI can show field errors: ports must be numbers or ranges.
QJsonArray SpecMock::validate(const SpecEndpoint &, const QJsonObject &data) const
{
    static const QRegularExpression portRe(QStringLiteral(R"(^\d{1,5}(-\d{1,5})?$)"));
    QJsonArray errors;
    for (auto it = data.begin(); it != data.end(); ++it) {
        if (!it.key().contains(QLatin1String("port")) || !it.value().isString())
            continue;
        const QString v = it.value().toString();
        if (!v.isEmpty() && !portRe.match(v).hasMatch())
            errors.append(QJsonObject{{"code", 202}, {"error", QStringLiteral("Must be a port number or range, e.g. 80 or 8000-8080")},
                                      {"source", it.key()}, {"section", ""}});
    }
    return errors;
}

bool SpecMock::handle(const QByteArray &method, const QString &rawPath, const QByteArray &body, QHttpServerResponse *out)
{
    QString path = rawPath;
    const qsizetype q = path.indexOf(u'?');
    if (q >= 0)
        path.truncate(q);

    for (const Route &r : std::as_const(m_routes)) {
        const auto m = r.re.match(path);
        if (!m.hasMatch())
            continue;
        const SpecEndpoint &ep = m_spec->endpoints()[r.endpoint];
        const QJsonValue data = QJsonDocument::fromJson(body).object().value(u"data");

        if (ep.kind == SpecEndpoint::Collection) {
            QString key = path;
            if (key.endsWith(u'/'))
                key.chop(1);
            if (r.item)
                key = key.left(key.lastIndexOf(u'/'));
            QJsonArray &items = collection(ep, key);
            if (r.item) {
                const QString id = m.captured(m.lastCapturedIndex());
                for (int i = 0; i < items.size(); ++i) {
                    QJsonObject o = items.at(i).toObject();
                    if (o.value(u"id").toString() != id)
                        continue;
                    if (method == "GET") {
                        *out = QHttpServerResponse(ok(o));
                    } else if (method == "PUT") {
                        const QJsonArray errors = validate(ep, data.toObject());
                        if (!errors.isEmpty()) {
                            *out = QHttpServerResponse(QJsonObject{{"success", false}, {"errors", errors}}, Status::UnprocessableEntity);
                            return true;
                        }
                        const QJsonObject changes = data.toObject();
                        for (auto c = changes.begin(); c != changes.end(); ++c)
                            o.insert(c.key(), c.value());
                        items[i] = o;
                        *out = QHttpServerResponse(ok(o));
                    } else if (method == "DELETE") {
                        items.removeAt(i);
                        *out = QHttpServerResponse(ok(QJsonArray{id}));
                    } else {
                        *out = QHttpServerResponse(fail(105, QStringLiteral("Method not allowed")), Status::MethodNotAllowed);
                    }
                    return true;
                }
                *out = QHttpServerResponse(fail(104, QStringLiteral("Section not found"), id), Status::NotFound);
                return true;
            }
            if (method == "GET") {
                *out = QHttpServerResponse(ok(items));
            } else if (method == "POST") {
                const QJsonArray errors = validate(ep, data.toObject());
                if (!errors.isEmpty()) {
                    *out = QHttpServerResponse(QJsonObject{{"success", false}, {"errors", errors}}, Status::UnprocessableEntity);
                    return true;
                }
                QJsonObject o = sampleObject(m_spec->itemSchema(ep), 0);
                const QJsonObject in = data.toObject();
                for (auto c = in.begin(); c != in.end(); ++c)
                    o.insert(c.key(), c.value());
                o.insert(QStringLiteral("id"), QStringLiteral("cfg%1").arg(m_nextId++, 4, 16, QChar(u'0')));
                items.append(o);
                *out = QHttpServerResponse(ok(o), Status::Created);
            } else if (method == "PUT") {
                for (const QJsonValue &v : data.toArray()) {
                    const QJsonObject changes = v.toObject();
                    for (int i = 0; i < items.size(); ++i) {
                        QJsonObject o = items.at(i).toObject();
                        if (o.value(u"id") != changes.value(u"id"))
                            continue;
                        for (auto c = changes.begin(); c != changes.end(); ++c)
                            o.insert(c.key(), c.value());
                        items[i] = o;
                    }
                }
                *out = QHttpServerResponse(ok(items));
            } else if (method == "DELETE") {
                QJsonArray removed;
                for (const QJsonValue &id : data.toArray())
                    for (int i = int(items.size()) - 1; i >= 0; --i)
                        if (items.at(i).toObject().value(u"id") == id) {
                            items.removeAt(i);
                            removed.append(id);
                        }
                *out = QHttpServerResponse(ok(removed));
            }
            return true;
        }

        if (ep.kind == SpecEndpoint::Single) {
            QJsonObject &o = single(ep, path);
            if (method == "PUT") {
                const QJsonArray errors = validate(ep, data.toObject());
                if (!errors.isEmpty()) {
                    *out = QHttpServerResponse(QJsonObject{{"success", false}, {"errors", errors}}, Status::UnprocessableEntity);
                    return true;
                }
                const QJsonObject changes = data.toObject();
                for (auto c = changes.begin(); c != changes.end(); ++c)
                    o.insert(c.key(), c.value());
            }
            *out = QHttpServerResponse(ok(o));
            return true;
        }

        if (ep.kind == SpecEndpoint::Action || method == "POST") {
            const QStringList types = m_spec->responseContentTypes(ep.path, QStringLiteral("POST"));
            for (const QString &t : types) {
                if (t.contains(QLatin1String("json")))
                    continue;
                // File download (backup, troubleshoot pack...).
                const QString ext = t.contains(QLatin1String("zip")) ? QStringLiteral("zip") : QStringLiteral("tar.gz");
                QHttpServerResponse resp(t.toLatin1(), QByteArray("TeltoBox mock file for ") + path.toUtf8() + '\n');
                QHttpHeaders h = resp.headers();
                h.append(QHttpHeaders::WellKnownHeader::ContentDisposition,
                         QStringLiteral("attachment; filename=\"%1-%2.%3\"")
                             .arg(path.section(u'/', 1, 1), QDate::currentDate().toString(Qt::ISODate), ext)
                             .toUtf8());
                resp.setHeaders(h);
                *out = std::move(resp);
                return true;
            }
            const QJsonValue ex = m_spec->responseExample(ep.path, QStringLiteral("POST"));
            *out = QHttpServerResponse(ex.isObject() ? ex.toObject() : ok(QJsonObject{}));
            return true;
        }

        // Status / other GET: documented example, else a generated object.
        const QJsonValue ex = m_spec->responseExample(ep.path, QStringLiteral("GET"));
        if (ex.isObject()) {
            *out = QHttpServerResponse(ex.toObject());
        } else {
            const QJsonObject schema = m_spec->responseDataSchema(ep.path, QStringLiteral("GET"));
            const bool array = schema.value(u"type").toString() == QLatin1String("array");
            const QJsonObject item = sampleObject(array ? m_spec->resolve(schema.value(u"items")) : schema, 1);
            *out = QHttpServerResponse(ok(array ? QJsonValue(QJsonArray{item}) : QJsonValue(item)));
        }
        return true;
    }
    return false;
}
