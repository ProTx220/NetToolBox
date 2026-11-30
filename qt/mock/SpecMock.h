#pragma once

#include "api/ApiSpec.h"

#include <QHash>
#include <QHttpServerResponse>
#include <QJsonArray>
#include <QJsonObject>
#include <QRegularExpression>
#include <QSharedPointer>

// Answers every path of a RutOS API specification from an in-memory store:
// collections (.../config) support GET/POST/PUT/DELETE, single settings GET/PUT,
// status endpoints return the spec examples, actions succeed (downloads return a file).
class SpecMock
{
public:
    explicit SpecMock(QSharedPointer<ApiSpec> spec);

    // path without the "/api" prefix; returns false when no spec path matches
    bool handle(const QByteArray &method, const QString &path, const QByteArray &body, QHttpServerResponse *out);
    int pathCount() const { return int(m_routes.size()); }

private:
    struct Route {
        QRegularExpression re;
        int endpoint;   // index in spec endpoints
        bool item;      // matched the {id} item path of a collection
    };

    QJsonArray &collection(const SpecEndpoint &ep, const QString &key);
    QJsonObject &single(const SpecEndpoint &ep, const QString &key);
    QJsonObject sampleObject(const QJsonObject &schema, int n) const;
    QJsonValue sampleValue(const SpecField &f, int n) const;
    QJsonArray validate(const SpecEndpoint &ep, const QJsonObject &data) const;

    QSharedPointer<ApiSpec> m_spec;
    QList<Route> m_routes;
    QHash<QString, QJsonArray> m_collections;
    QHash<QString, QJsonObject> m_singles;
    int m_nextId = 100;
};
