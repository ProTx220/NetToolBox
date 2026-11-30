#pragma once

#include <QDateTime>
#include <QHash>
#include <QPair>
#include <QList>
#include <QString>
#include <QUrl>

struct DeviceEntry {
    QString id;
    QString name;
    QString address;          // "192.168.1.1" or "host:port"
    bool https = true;
    bool ignoreSsl = true;
    QString username = QStringLiteral("admin");
    QString password;         // plain in memory only
    bool keepPassword = true;
    QString sshUser = QStringLiteral("root");
    QString group;
    QString note;
    QString model;
    QDateTime lastSeen;

    QUrl baseUrl() const;
    QString host() const;     // address without port
};

// Address book persisted as JSON in the per-user app data folder.
class DeviceStore
{
public:
    DeviceStore();

    void load();
    bool save() const;
    QString filePath() const { return m_path; }

    const QList<DeviceEntry> &devices() const { return m_devices; }
    const DeviceEntry *findByAddress(const QString &address) const;
    // Insert or update, matched by address. Returns the stored entry id.
    QString upsert(DeviceEntry entry);
    void remove(const QString &id);

private:
    QString m_path;
    QList<DeviceEntry> m_devices;
    // Passwords kept in the desktop keyring (Linux): id -> (stored marker, password).
    mutable QHash<QString, QPair<QString, QString>> m_inKeyring;
};
