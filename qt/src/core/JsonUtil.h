#pragma once

#include <QJsonValue>
#include <QList>
#include <QPair>
#include <QString>
#include <QStringList>

namespace JsonUtil {

// Scalar as text; nested objects/arrays as compact JSON.
QString text(const QJsonValue &v);

// Pretty-printed JSON for any value.
QString pretty(const QJsonValue &v);

// Flatten nested objects to dotted keys ("mnfinfo.serial"). Arrays of scalars become one
// comma-joined string value.
void flatten(const QJsonValue &v, const QString &prefix, QList<QPair<QString, QJsonValue>> &out,
             int maxDepth = 4);

// Depth-first, case-insensitive search for the first scalar under one of `names`.
QJsonValue findKey(const QJsonValue &v, const QStringList &names, int maxDepth = 5);

// Same, but for an object member (e.g. "memory": {...}).
QJsonValue findObject(const QJsonValue &v, const QStringList &names, int maxDepth = 5);

// Value at a dotted path ("static.fw_version", "ipv4-address.0.address").
QJsonValue at(const QJsonValue &v, const QString &dottedPath);
// First non-empty value among several dotted paths.
QJsonValue firstOf(const QJsonValue &v, const QStringList &dottedPaths);

// Number from a JSON number or a numeric string ("-87", "-87 dBm").
double number(const QJsonValue &v, bool *ok = nullptr);

// Product name of the router from GET /system/device/status, as Teltonika's API spec lists
// models ("RUT260"). static.model can be the internal board name ("Teltonika RUT2M").
QString productModel(const QJsonValue &deviceStatus);

// Placeholder values the API uses for "nothing" ("N/A", "-", "None", "Unknown") -> empty.
QString meaningful(const QString &s);

} // namespace JsonUtil
