#include "JsonUtil.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QRegularExpression>

namespace JsonUtil {

QString text(const QJsonValue &v)
{
    switch (v.type()) {
    case QJsonValue::Null:
    case QJsonValue::Undefined:
        return {};
    case QJsonValue::Bool:
        return v.toBool() ? QStringLiteral("yes") : QStringLiteral("no");
    case QJsonValue::Double: {
        const double d = v.toDouble();
        if (d == static_cast<qint64>(d))
            return QString::number(static_cast<qint64>(d));
        return QString::number(d, 'g', 10);
    }
    case QJsonValue::String:
        return v.toString();
    case QJsonValue::Array:
        return QString::fromUtf8(QJsonDocument(v.toArray()).toJson(QJsonDocument::Compact));
    case QJsonValue::Object:
        return QString::fromUtf8(QJsonDocument(v.toObject()).toJson(QJsonDocument::Compact));
    }
    return {};
}

QString pretty(const QJsonValue &v)
{
    if (v.isObject())
        return QString::fromUtf8(QJsonDocument(v.toObject()).toJson(QJsonDocument::Indented));
    if (v.isArray())
        return QString::fromUtf8(QJsonDocument(v.toArray()).toJson(QJsonDocument::Indented));
    return text(v);
}

void flatten(const QJsonValue &v, const QString &prefix, QList<QPair<QString, QJsonValue>> &out,
             int maxDepth)
{
    if (v.isObject() && maxDepth > 0) {
        const QJsonObject o = v.toObject();
        if (o.isEmpty()) {
            out.append({prefix, QJsonValue(QJsonValue::Null)});
            return;
        }
        for (auto it = o.begin(); it != o.end(); ++it) {
            const QString key = prefix.isEmpty() ? it.key() : prefix + u'.' + it.key();
            flatten(it.value(), key, out, maxDepth - 1);
        }
        return;
    }
    if (v.isArray()) {
        const QJsonArray a = v.toArray();
        bool scalars = true;
        for (const QJsonValue &e : a)
            if (e.isObject() || e.isArray())
                scalars = false;
        if (scalars) {
            QStringList parts;
            for (const QJsonValue &e : a)
                parts << text(e);
            out.append({prefix, QJsonValue(parts.join(QStringLiteral(", ")))});
            return;
        }
    }
    out.append({prefix, v});
}

QJsonValue findObject(const QJsonValue &v, const QStringList &names, int maxDepth)
{
    if (maxDepth < 0)
        return QJsonValue::Undefined;
    if (v.isObject()) {
        const QJsonObject o = v.toObject();
        for (const QString &n : names)
            for (auto it = o.begin(); it != o.end(); ++it)
                if (it.key().compare(n, Qt::CaseInsensitive) == 0 && it.value().isObject())
                    return it.value();
        for (auto it = o.begin(); it != o.end(); ++it) {
            const QJsonValue r = findObject(it.value(), names, maxDepth - 1);
            if (!r.isUndefined())
                return r;
        }
    } else if (v.isArray()) {
        for (const QJsonValue &e : v.toArray()) {
            const QJsonValue r = findObject(e, names, maxDepth - 1);
            if (!r.isUndefined())
                return r;
        }
    }
    return QJsonValue::Undefined;
}

QJsonValue findKey(const QJsonValue &v, const QStringList &names, int maxDepth)
{
    if (maxDepth < 0)
        return QJsonValue::Undefined;
    if (v.isObject()) {
        const QJsonObject o = v.toObject();
        for (const QString &n : names)
            for (auto it = o.begin(); it != o.end(); ++it)
                if (it.key().compare(n, Qt::CaseInsensitive) == 0 && !it.value().isObject()
                    && !it.value().isArray())
                    return it.value();
        for (auto it = o.begin(); it != o.end(); ++it) {
            const QJsonValue r = findKey(it.value(), names, maxDepth - 1);
            if (!r.isUndefined())
                return r;
        }
    } else if (v.isArray()) {
        for (const QJsonValue &e : v.toArray()) {
            const QJsonValue r = findKey(e, names, maxDepth - 1);
            if (!r.isUndefined())
                return r;
        }
    }
    return QJsonValue::Undefined;
}

QJsonValue at(const QJsonValue &v, const QString &dottedPath)
{
    QJsonValue cur = v;
    for (const QString &part : dottedPath.split(u'.', Qt::SkipEmptyParts)) {
        bool isIndex = false;
        const int idx = part.toInt(&isIndex);
        if (isIndex && cur.isArray())
            cur = cur.toArray().at(idx);
        else if (cur.isObject())
            cur = cur.toObject().value(part);
        else
            return QJsonValue::Undefined;
    }
    return cur;
}

QJsonValue firstOf(const QJsonValue &v, const QStringList &dottedPaths)
{
    for (const QString &p : dottedPaths) {
        const QJsonValue r = at(v, p);
        if (!r.isUndefined() && !r.isNull() && !(r.isString() && r.toString().isEmpty()))
            return r;
    }
    return QJsonValue::Undefined;
}

QString productModel(const QJsonValue &status)
{
    // device_name is the product ("RUT260", "RUTX11"); model may be "Teltonika RUT2M".
    static const QRegularExpression product(QStringLiteral(R"(^[A-Z]{2,}[A-Z0-9-]*\d[A-Z0-9-]*$)"),
                                            QRegularExpression::CaseInsensitiveOption);
    const QString name = text(at(status, QStringLiteral("static.device_name"))).trimmed();
    if (product.match(name).hasMatch())
        return name;
    QString model = text(firstOf(status, {QStringLiteral("static.model"), QStringLiteral("board.model.name")})).trimmed();
    if (model.startsWith(QLatin1String("Teltonika "), Qt::CaseInsensitive))
        model = model.mid(10).trimmed();
    if (model.isEmpty())
        model = text(findKey(status, {QStringLiteral("model"), QStringLiteral("device_name"), QStringLiteral("mnf_code"),
                                      QStringLiteral("product_code")}));
    return model;
}

QString meaningful(const QString &s)
{
    const QString t = s.trimmed();
    static const QStringList none{QStringLiteral("n/a"), QStringLiteral("na"), QStringLiteral("-"), QStringLiteral("--"),
                                  QStringLiteral("none"), QStringLiteral("null"), QStringLiteral("unknown"),
                                  QStringLiteral("no service")};
    return none.contains(t.toLower()) ? QString() : t;
}

double number(const QJsonValue &v, bool *ok)
{
    if (v.isDouble()) {
        if (ok)
            *ok = true;
        return v.toDouble();
    }
    if (v.isString()) {
        static const QRegularExpression re(QStringLiteral(R"(-?\d+(?:\.\d+)?)"));
        const auto m = re.match(v.toString());
        if (m.hasMatch())
            return m.captured().toDouble(ok);
    }
    if (ok)
        *ok = false;
    return 0.0;
}

} // namespace JsonUtil
