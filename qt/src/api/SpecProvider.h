#pragma once

#include "ApiSpec.h"

#include <QJsonArray>
#include <QNetworkAccessManager>
#include <QObject>
#include <QSharedPointer>

// Finds the RutOS API specification that matches a router (model + firmware):
//  1. Teltonika's index https://developers.teltonika-networks.com/docs/available-docs.json
//     (family -> device -> firmware version -> spec file),
//  2. downloads that spec once and caches it in %APPDATA%/TeltoBox/TeltoBox/specs,
//  3. parses it off the UI thread and shares it between windows.
class SpecProvider : public QObject
{
    Q_OBJECT
public:
    explicit SpecProvider(QObject *parent = nullptr);

    void load(const QString &model, const QString &firmware);
    void loadFile(const QString &path);
    QSharedPointer<ApiSpec> spec() const { return m_spec; }

    static QString cacheDir();
    static QString firmwareVersion(const QString &firmware); // "RUTX_R_00.07.12.3" -> "7.12.3"

signals:
    void progress(const QString &text);
    void ready(QSharedPointer<ApiSpec> spec);
    void failed(const QString &error);

private:
    void fetchIndex();
    void chooseFrom(const QJsonArray &index);
    void fetchSpec(const QString &file);
    void parseFile(const QString &path);

    QNetworkAccessManager m_nam;
    QString m_model;
    QString m_fw;
    QSharedPointer<ApiSpec> m_spec;
};
