#pragma once

#include "core/DeviceStore.h"

#include <QDateTime>
#include <QObject>
#include <QPointer>
#include <QTime>

#include <functional>

class QTimer;

// Daily jobs over the saved routers while TeltoBox runs:
//   backups   -> <backup folder>/<router>/..., the newest N kept per router;
//   snapshots -> the router's Snapshots folder, the newest N kept, and compared with the previous
//                one: a difference raises "configuration changed".
struct ScheduleSettings {
    bool backup = false;
    QTime backupAt = QTime(3, 0);
    int keepBackups = 14;
    QString backupDir;          // empty = Documents/TeltoBox backups
    bool snapshot = false;
    QTime snapshotAt = QTime(3, 30);
    int keepSnapshots = 30;

    static ScheduleSettings fromSettings(); // QSettings "schedule/*"
    void save() const;
    QString backupFolder() const;
};

class FleetScheduler : public QObject
{
    Q_OBJECT
public:
    enum Job { Backups, Snapshots };
    Q_ENUM(Job)

    explicit FleetScheduler(QObject *parent = nullptr);

    void setDevices(const QList<DeviceEntry> &devices) { m_devices = devices; }
    void setSettings(const ScheduleSettings &s) { m_settings = s; }
    ScheduleSettings settings() const { return m_settings; }
    void setClock(std::function<QDateTime()> now) { m_now = std::move(now); } // tests
    void start();                 // checks every minute

    // Runs a job now (also what the schedule calls). Ignored while one is running.
    void run(Job job);
    bool isRunning() const { return m_running; }
    QDateTime lastRun(Job job) const;

    // Keeps the newest `keep` files matching `filters` in `dir`; returns how many were removed.
    static int prune(const QString &dir, const QStringList &filters, int keep);

    // Checks the schedule once (the minute timer calls it; public for tests).
    void tick();

signals:
    void jobStarted(FleetScheduler::Job job);
    void jobFinished(FleetScheduler::Job job, int ok, int failed, const QStringList &errors);
    // The newest snapshot of a router differs from the one before it.
    void configChanged(const QString &id, const QString &name, int changes, int pages);

private:
    void runBackups();
    void runSnapshots();
    void finish(Job job, int ok, int failed, const QStringList &errors);

    QList<DeviceEntry> m_devices;
    ScheduleSettings m_settings;
    std::function<QDateTime()> m_now;
    QTimer *m_timer = nullptr;
    bool m_running = false;
};
