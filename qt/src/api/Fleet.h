#pragma once

#include "core/DeviceStore.h"

#include <QDateTime>
#include <QHash>
#include <QJsonValue>
#include <QObject>
#include <QPointer>
#include <QStringList>

#include <limits>

class QTimer;
class RutosClient;

// What the launcher's Fleet tab shows per saved router.
struct FleetInfo {
    enum State { Unknown, Checking, Online, NoPassword, AuthFailed, Offline, Error };
    State state = Unknown;
    QString error;
    int latencyMs = -1;
    QString model;
    QString firmware;
    QString hostname;
    qint64 uptime = -1;     // seconds
    double load = -1;       // 1-min load average
    double ramPercent = -1;
    double rsrp = std::numeric_limits<double>::quiet_NaN();
    double rssi = std::numeric_limits<double>::quiet_NaN();
    QString operatorName;
    QString network;        // LTE / 5G-NSA / ...
    QString update;         // "" = unknown, "newest" = up to date, else the version on the server
    // Inventory
    QString serial;
    QString mac;
    QString imei;
    QString iccid;
    QDateTime checked;

    bool updateAvailable() const
    {
        return !update.isEmpty() && update.compare(QLatin1String("newest"), Qt::CaseInsensitive) != 0
               && update != QLatin1String("-") && update != firmware;
    }
};

// Polls every saved router with its stored credentials (a few at a time) and keeps
// one logged-in client per router, so later rounds are cheap.
class FleetMonitor : public QObject
{
    Q_OBJECT
public:
    explicit FleetMonitor(QObject *parent = nullptr);

    void setDevices(const QList<DeviceEntry> &devices);
    QList<DeviceEntry> devices() const { return m_devices; }
    FleetInfo info(const QString &id) const { return m_info.value(id); }

    void refresh();                 // every router (skipped when a round is still running)
    void refreshOne(const QString &id);
    bool isBusy() const { return !m_queue.isEmpty() || m_active > 0; }
    void setAutoRefresh(int seconds); // 0 = off
    // Firmware update checks ask Teltonika's server through the router: not every round.
    void setUpdateCheckInterval(int seconds) { m_updateEvery = seconds; }

    // Fills the parts of `info` found in the answers (shared with tests).
    static void applyDevice(FleetInfo &info, const QJsonValue &deviceStatus);
    static void applyUsage(FleetInfo &info, const QJsonValue &usage);
    static void applyModems(FleetInfo &info, const QJsonValue &modems);
    static void applyUpdates(FleetInfo &info, const QJsonValue &updates);

signals:
    void updated(const QString &id);
    void roundFinished(int online, int total);

private:
    void pump();
    void poll(const DeviceEntry &e);
    void finishOne(const QString &id);
    RutosClient *clientFor(const DeviceEntry &e);

    QList<DeviceEntry> m_devices;
    QHash<QString, FleetInfo> m_info;
    QHash<QString, QPointer<RutosClient>> m_clients;
    QHash<QString, QString> m_clientKey;   // id -> url + user + password the client was made for
    QHash<QString, QDateTime> m_lastUpdateCheck;
    QStringList m_queue;
    int m_active = 0;
    int m_maxParallel = 4;
    int m_updateEvery = 30 * 60;
    bool m_inRound = false;
    QTimer *m_timer = nullptr;
};
