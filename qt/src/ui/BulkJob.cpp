#include "BulkJob.h"
#include "MaintenanceView.h"

#include "api/ConfigSnapshot.h"
#include "api/Endpoints.h"
#include "api/RutosClient.h"
#include "api/SpecProvider.h"
#include "core/JsonUtil.h"

#include <QDateTime>
#include <QDir>
#include <QElapsedTimer>
#include <QJsonObject>
#include <QTimer>

namespace {
const QString kFwStatus = QStringLiteral("/api/firmware/device/status");
const QString kFwUpdates = QStringLiteral("/api/firmware/device/updates/status");
const QString kFwProgress = QStringLiteral("/api/firmware/device/progress/status");
const QString kFotaDownload = QStringLiteral("/api/firmware/actions/fota_download");
const QString kFwVerify = QStringLiteral("/api/firmware/actions/verify");
const QString kFwUpgrade = QStringLiteral("/api/firmware/actions/upgrade");
constexpr int kParallel = 2;
} // namespace

// Per-router state; lives as a child of the job (so a cancelled / destroyed job drops callbacks).
struct BulkJob::Worker : QObject {
    int index = 0;
    DeviceEntry device;
    RutosClient *client = nullptr;
    QElapsedTimer clock;
    QString target; // firmware version we're going to
};

QString BulkJob::actionName(Action a)
{
    switch (a) {
    case Firmware: return tr("Update firmware");
    case Reboot: return tr("Reboot");
    case Snapshot: return tr("Take snapshot");
    }
    return {};
}

BulkJob::BulkJob(const QList<DeviceEntry> &devices, Action action, QObject *parent)
    : QObject(parent)
    , m_devices(devices)
    , m_action(action)
{
    m_states = QList<State>(devices.size(), Waiting);
}

void BulkJob::start()
{
    if (m_running)
        return;
    m_running = true;
    m_cancelled = false;
    m_next = m_active = 0;
    for (int i = 0; i < m_devices.size(); ++i)
        emit stateChanged(i, Waiting, tr("Waiting"));
    if (m_devices.isEmpty()) {
        m_running = false;
        emit finished(0, 0, 0);
        return;
    }
    for (int i = 0; i < kParallel; ++i)
        next();
}

void BulkJob::cancel()
{
    // Routers not started yet are skipped; one that is flashing can't be stopped anyway.
    m_cancelled = true;
    for (int i = m_next; i < m_devices.size(); ++i)
        finishOne(i, Skipped, tr("Cancelled"));
    m_next = int(m_devices.size());
}

void BulkJob::next()
{
    if (m_cancelled || m_next >= m_devices.size())
        return;
    auto *w = new Worker;
    w->setParent(this);
    w->index = m_next++;
    w->device = m_devices.at(w->index);
    ++m_active;
    if (w->device.password.isEmpty()) {
        --m_active;
        finishOne(w->index, Skipped, tr("No saved password"));
        w->deleteLater();
        next();
        return;
    }
    w->client = new RutosClient(w);
    w->client->setBaseUrl(w->device.baseUrl());
    w->client->setIgnoreSslErrors(w->device.ignoreSsl);
    w->client->setCredentials(w->device.username, w->device.password);
    m_states[w->index] = Working;
    emit stateChanged(w->index, Working, tr("Connecting…"));
    w->client->login(w, [this, w](const ApiResult &r) {
        if (!r.ok) {
            --m_active;
            finishOne(w->index, Failed, tr("Login failed: %1").arg(r.error));
            w->deleteLater();
            next();
            return;
        }
        switch (m_action) {
        case Firmware: runFirmware(w); break;
        case Reboot: runReboot(w); break;
        case Snapshot: runSnapshot(w); break;
        }
    });
}

void BulkJob::finishOne(int index, State state, const QString &text)
{
    if (index < 0 || index >= m_states.size())
        return;
    m_states[index] = state;
    emit stateChanged(index, state, text);
    // All done?
    bool busy = m_active > 0 || (!m_cancelled && m_next < m_devices.size());
    for (State s : std::as_const(m_states))
        busy |= s == Working;
    if (m_running && !busy) {
        m_running = false;
        int done = 0, skipped = 0, failed = 0;
        for (State s : std::as_const(m_states)) {
            done += s == Done;
            skipped += s == Skipped || s == Waiting;
            failed += s == Failed;
        }
        emit finished(done, skipped, failed);
    }
}

// --- Reboot -----------------------------------------------------------------------------------

void BulkJob::runReboot(Worker *w)
{
    emit stateChanged(w->index, Working, tr("Sending reboot…"));
    w->client->post(QLatin1String(Endpoints::Reboot), QJsonObject{}, w, [this, w](const ApiResult &r) {
        --m_active;
        finishOne(w->index, r.ok ? Done : Failed, r.ok ? tr("Rebooting") : tr("Reboot failed: %1").arg(r.error));
        w->deleteLater();
        next();
    });
}

// --- Firmware ---------------------------------------------------------------------------------

void BulkJob::runFirmware(Worker *w)
{
    auto fail = [this, w](const QString &text) {
        --m_active;
        finishOne(w->index, Failed, text);
        w->deleteLater();
        next();
    };
    emit stateChanged(w->index, Working, tr("Checking for an update…"));
    w->client->get(kFwStatus, w, [this, w, fail](const ApiResult &cur) {
        const QString installed = cur.data.toObject().value(u"version").toString();
        w->client->get(kFwUpdates, w, [this, w, fail, installed](const ApiResult &up) {
            if (!up.ok) {
                fail(tr("Can't check for updates: %1").arg(up.error));
                return;
            }
            const QString version = JsonUtil::text(JsonUtil::firstOf(up.data, {QStringLiteral("device.version")})).trimmed();
            if (version.isEmpty() || version == QLatin1String("-")) {
                fail(tr("Teltonika's server didn't answer (does the router have internet?)"));
                return;
            }
            if (version.compare(QLatin1String("newest"), Qt::CaseInsensitive) == 0 || version == installed) {
                --m_active;
                finishOne(w->index, Skipped, tr("Up to date (%1)").arg(installed));
                w->deleteLater();
                next();
                return;
            }
            w->target = version;
            emit stateChanged(w->index, Working, tr("Downloading %1…").arg(version));
            w->client->post(kFotaDownload, QJsonValue::Undefined, w, [this, w, fail](const ApiResult &d) {
                if (!d.ok) {
                    fail(tr("Download failed: %1").arg(d.error));
                    return;
                }
                w->clock.start();
                // Poll the download, then verify and flash.
                auto *poll = new QTimer(w);
                poll->setInterval(m_pollMs);
                connect(poll, &QTimer::timeout, w, [this, w, poll, fail] {
                    if (w->clock.elapsed() > qint64(m_downloadSec) * 1000) {
                        poll->stop();
                        fail(tr("The download took too long"));
                        return;
                    }
                    w->client->get(kFwProgress, w, [this, w, poll, fail](const ApiResult &p) {
                        if (!poll->isActive() || !p.ok)
                            return;
                        QString text;
                        const int pct = MaintenanceView::fotaProgress(p.data.toObject(), &text);
                        if (pct < 0) {
                            poll->stop();
                            fail(tr("Download failed: %1").arg(text));
                            return;
                        }
                        if (pct <= 100) {
                            emit stateChanged(w->index, Working, tr("Downloading %1… %2 %").arg(w->target).arg(pct));
                            return;
                        }
                        poll->stop();
                        emit stateChanged(w->index, Working, tr("Checking the image…"));
                        w->client->post(kFwVerify, QJsonValue::Undefined, w, [this, w, fail](const ApiResult &v) {
                            const auto check = MaintenanceView::parseCheck(v.data.toObject());
                            if (!v.ok || !check.installable()) {
                                fail(tr("Image rejected: %1").arg(v.ok ? check.message : v.error));
                                return;
                            }
                            const QJsonObject data{{"keep_settings", m_keepSettings ? "1" : "0"}};
                            emit stateChanged(w->index, Working, tr("Flashing %1…").arg(w->target));
                            w->client->post(kFwUpgrade, QJsonObject{{"data", data}}, w, [this, w, fail](const ApiResult &u) {
                                if (!u.ok) {
                                    fail(tr("Upgrade failed: %1").arg(u.error));
                                    return;
                                }
                                if (!m_waitReturn) {
                                    --m_active;
                                    finishOne(w->index, Done, tr("Flashing %1, the router restarts").arg(w->target));
                                    w->deleteLater();
                                    next();
                                    return;
                                }
                                // Wait until it answers with the new version (it restarts meanwhile).
                                emit stateChanged(w->index, Working, tr("Flashing %1, waiting for the router…").arg(w->target));
                                w->clock.restart();
                                auto *back = new QTimer(w);
                                back->setInterval(qMax(m_pollMs * 2, 1000));
                                connect(back, &QTimer::timeout, w, [this, w, back, fail] {
                                    if (w->clock.elapsed() > qint64(m_returnSec) * 1000) {
                                        back->stop();
                                        fail(tr("Flashed, but the router didn't come back with %1 in time").arg(w->target));
                                        return;
                                    }
                                    w->client->get(kFwStatus, w, [this, w, back](const ApiResult &s) {
                                        if (!back->isActive() || !s.ok)
                                            return;
                                        if (s.data.toObject().value(u"version").toString() != w->target)
                                            return;
                                        back->stop();
                                        --m_active;
                                        finishOne(w->index, Done, tr("Updated to %1").arg(w->target));
                                        w->deleteLater();
                                        next();
                                    });
                                });
                                back->start();
                            });
                        });
                    });
                });
                poll->start();
            });
        });
    });
}

// --- Snapshot ---------------------------------------------------------------------------------

void BulkJob::runSnapshot(Worker *w)
{
    auto fail = [this, w](const QString &text) {
        --m_active;
        finishOne(w->index, Failed, text);
        w->deleteLater();
        next();
    };
    emit stateChanged(w->index, Working, tr("Identifying…"));
    w->client->get(QLatin1String(Endpoints::DeviceStatus), w, [this, w, fail](const ApiResult &r) {
        if (!r.ok) {
            fail(r.error);
            return;
        }
        const QString model = JsonUtil::productModel(r.data);
        const QString firmware = JsonUtil::text(JsonUtil::at(r.data, QStringLiteral("static.fw_version")));
        emit stateChanged(w->index, Working, tr("Loading the API specification…"));
        auto *specs = new SpecProvider(w);
        connect(specs, &SpecProvider::failed, w, [fail](const QString &e) { fail(e); });
        connect(specs, &SpecProvider::ready, w, [this, w, fail, model, firmware](QSharedPointer<ApiSpec> spec) {
            auto *col = new ConfigSnapshot::Collector(w->client, spec, model, w);
            connect(col, &ConfigSnapshot::Collector::progress, w, [this, w](int done, int total) {
                emit stateChanged(w->index, Working, tr("Reading settings… %1 / %2").arg(done).arg(total));
            });
            connect(col, &ConfigSnapshot::Collector::finished, w, [this, w, col, fail, firmware](bool ok, const QString &e) {
                if (!ok) {
                    fail(e);
                    return;
                }
                ConfigSnapshot::Snapshot s = col->result();
                s.name = w->device.name;
                s.address = w->device.address;
                s.firmware = firmware;
                QString error;
                if (!ConfigSnapshot::save(s, QDir(ConfigSnapshot::folderFor(w->device.address)).filePath(ConfigSnapshot::fileNameFor(s)),
                                          &error)) {
                    fail(error);
                    return;
                }
                --m_active;
                finishOne(w->index, Done, tr("Snapshot: %n page(s)", nullptr, int(s.sections.size())));
                w->deleteLater();
                next();
            });
            col->start();
        });
        specs->load(model, firmware);
    });
}
