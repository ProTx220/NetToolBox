#include "FleetScheduler.h"
#include "BulkJob.h"

#include "api/Backup.h"
#include "api/ConfigSnapshot.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QRegularExpression>
#include <QSet>
#include <QSettings>
#include <QStandardPaths>
#include <QTimer>

#include <memory>

namespace {
QString safe(QString s)
{
    static const QRegularExpression bad(QStringLiteral(R"([^\w\-.]+)"));
    s.replace(bad, QStringLiteral("_"));
    return s.isEmpty() ? QStringLiteral("router") : s;
}
} // namespace

ScheduleSettings ScheduleSettings::fromSettings()
{
    QSettings s;
    s.beginGroup(QStringLiteral("schedule"));
    ScheduleSettings r;
    r.backup = s.value(QStringLiteral("backup"), r.backup).toBool();
    r.backupAt = QTime::fromString(s.value(QStringLiteral("backupAt"), r.backupAt.toString(QStringLiteral("HH:mm"))).toString(),
                                   QStringLiteral("HH:mm"));
    r.keepBackups = s.value(QStringLiteral("keepBackups"), r.keepBackups).toInt();
    r.backupDir = s.value(QStringLiteral("backupDir")).toString();
    r.snapshot = s.value(QStringLiteral("snapshot"), r.snapshot).toBool();
    r.snapshotAt = QTime::fromString(
        s.value(QStringLiteral("snapshotAt"), r.snapshotAt.toString(QStringLiteral("HH:mm"))).toString(), QStringLiteral("HH:mm"));
    r.keepSnapshots = s.value(QStringLiteral("keepSnapshots"), r.keepSnapshots).toInt();
    if (!r.backupAt.isValid())
        r.backupAt = QTime(3, 0);
    if (!r.snapshotAt.isValid())
        r.snapshotAt = QTime(3, 30);
    return r;
}

void ScheduleSettings::save() const
{
    QSettings s;
    s.beginGroup(QStringLiteral("schedule"));
    s.setValue(QStringLiteral("backup"), backup);
    s.setValue(QStringLiteral("backupAt"), backupAt.toString(QStringLiteral("HH:mm")));
    s.setValue(QStringLiteral("keepBackups"), keepBackups);
    s.setValue(QStringLiteral("backupDir"), backupDir);
    s.setValue(QStringLiteral("snapshot"), snapshot);
    s.setValue(QStringLiteral("snapshotAt"), snapshotAt.toString(QStringLiteral("HH:mm")));
    s.setValue(QStringLiteral("keepSnapshots"), keepSnapshots);
}

QString ScheduleSettings::backupFolder() const
{
    if (!backupDir.isEmpty())
        return backupDir;
    return QDir(QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation)).filePath(QStringLiteral("TeltoBox backups"));
}

FleetScheduler::FleetScheduler(QObject *parent)
    : QObject(parent)
    , m_settings(ScheduleSettings::fromSettings())
    , m_now([] { return QDateTime::currentDateTime(); })
{
}

void FleetScheduler::start()
{
    if (m_timer)
        return;
    m_timer = new QTimer(this);
    m_timer->setInterval(60 * 1000);
    connect(m_timer, &QTimer::timeout, this, &FleetScheduler::tick);
    m_timer->start();
    QTimer::singleShot(5000, this, &FleetScheduler::tick); // catch up soon after start
}

QDateTime FleetScheduler::lastRun(Job job) const
{
    return QSettings().value(job == Backups ? QStringLiteral("schedule/lastBackup") : QStringLiteral("schedule/lastSnapshot"))
        .toDateTime();
}

void FleetScheduler::tick()
{
    if (m_running || m_devices.isEmpty())
        return;
    const QDateTime now = m_now();
    // Due = enabled, the time of day has come, and it didn't run today yet. A PC that was off
    // at 03:00 catches up when TeltoBox starts later that day.
    auto due = [&](bool on, const QTime &at, Job job) {
        if (!on || now.time() < at)
            return false;
        const QDateTime last = lastRun(job);
        return !last.isValid() || last.date() < now.date();
    };
    if (due(m_settings.backup, m_settings.backupAt, Backups))
        run(Backups);
    else if (due(m_settings.snapshot, m_settings.snapshotAt, Snapshots))
        run(Snapshots);
}

void FleetScheduler::run(Job job)
{
    if (m_running || m_devices.isEmpty())
        return;
    m_running = true;
    QSettings().setValue(job == Backups ? QStringLiteral("schedule/lastBackup") : QStringLiteral("schedule/lastSnapshot"), m_now());
    emit jobStarted(job);
    if (job == Backups)
        runBackups();
    else
        runSnapshots();
}

void FleetScheduler::finish(Job job, int ok, int failed, const QStringList &errors)
{
    m_running = false;
    emit jobFinished(job, ok, failed, errors);
    // The other job may be due as well.
    QTimer::singleShot(0, this, &FleetScheduler::tick);
}

int FleetScheduler::prune(const QString &dir, const QStringList &filters, int keep)
{
    const QFileInfoList files = QDir(dir).entryInfoList(filters, QDir::Files, QDir::Time); // newest first
    int removed = 0;
    for (qsizetype i = qMax(0, keep); i < files.size(); ++i)
        removed += QFile::remove(files.at(i).absoluteFilePath()) ? 1 : 0;
    return removed;
}

void FleetScheduler::runBackups()
{
    // One folder per router, one router after the other.
    auto state = std::make_shared<std::tuple<int, int, int, QStringList>>(0, 0, 0, QStringList()); // index, ok, failed, errors
    auto step = std::make_shared<std::function<void()>>();
    *step = [this, state, step] {
        int &index = std::get<0>(*state);
        if (index >= m_devices.size()) {
            finish(Backups, std::get<1>(*state), std::get<2>(*state), std::get<3>(*state));
            // Break the step <-> lambda cycle, but not from inside the running lambda.
            QTimer::singleShot(0, this, [step] { *step = nullptr; });
            return;
        }
        const DeviceEntry e = m_devices.at(index++);
        if (e.password.isEmpty()) {
            (*step)();
            return;
        }
        const QString folder = QDir(m_settings.backupFolder()).filePath(safe(e.name.isEmpty() ? e.host() : e.name));
        auto *runner = new Backup::Runner({e}, folder, QString(), this);
        connect(runner, &Backup::Runner::stateChanged, this,
                [state, e](int, Backup::Runner::State st, const QString &text) {
                    if (st == Backup::Runner::Failed)
                        std::get<3>(*state) << QStringLiteral("%1: %2").arg(e.name.isEmpty() ? e.address : e.name, text);
                });
        connect(runner, &Backup::Runner::finished, this, [this, runner, state, step, folder](int saved, int failed) {
            std::get<1>(*state) += saved;
            std::get<2>(*state) += failed;
            if (saved > 0)
                prune(folder, {QStringLiteral("*.tar.gz"), QStringLiteral("*.tgz"), QStringLiteral("*.7z"), QStringLiteral("*.zip")},
                      m_settings.keepBackups);
            runner->deleteLater();
            if (*step)
                (*step)();
        });
        runner->start();
    };
    (*step)();
}

void FleetScheduler::runSnapshots()
{
    QList<DeviceEntry> withPassword;
    for (const DeviceEntry &e : std::as_const(m_devices))
        if (!e.password.isEmpty())
            withPassword << e;
    if (withPassword.isEmpty()) {
        finish(Snapshots, 0, 0, {});
        return;
    }
    auto *job = new BulkJob(withPassword, BulkJob::Snapshot, this);
    auto errors = std::make_shared<QStringList>();
    connect(job, &BulkJob::stateChanged, this, [this, withPassword, errors](int i, BulkJob::State st, const QString &text) {
        const DeviceEntry &e = withPassword.at(i);
        const QString name = e.name.isEmpty() ? e.address : e.name;
        if (st == BulkJob::Failed)
            *errors << QStringLiteral("%1: %2").arg(name, text);
        if (st != BulkJob::Done)
            return;
        // Compare with the snapshot before this one; keep only the newest N.
        const QList<ConfigSnapshot::Snapshot> snaps = ConfigSnapshot::list(e.address);
        if (snaps.size() >= 2) {
            const QList<ConfigSnapshot::Change> changes = ConfigSnapshot::diff(snaps.at(1), snaps.at(0));
            if (!changes.isEmpty()) {
                QSet<QString> pages;
                for (const auto &c : changes)
                    pages.insert(c.path);
                emit configChanged(e.id, name, int(changes.size()), int(pages.size()));
            }
        }
        prune(ConfigSnapshot::folderFor(e.address), {QStringLiteral("*.json")}, m_settings.keepSnapshots);
    });
    connect(job, &BulkJob::finished, this, [this, job, errors](int done, int, int failed) {
        job->deleteLater();
        finish(Snapshots, done, failed, *errors);
    });
    job->start();
}
