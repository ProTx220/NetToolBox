#include "Fleet.h"
#include "Endpoints.h"
#include "RutosClient.h"

#include "core/JsonUtil.h"

#include <QJsonArray>
#include <QSet>
#include <QJsonObject>
#include <QTimer>

#include <cmath>
#include <memory>

namespace {
const QString kFwUpdates = QStringLiteral("/api/firmware/device/updates/status");

double num(const QJsonValue &v, const QStringList &paths)
{
    bool ok = false;
    const double d = JsonUtil::number(JsonUtil::firstOf(v, paths), &ok);
    return ok ? d : std::numeric_limits<double>::quiet_NaN();
}
} // namespace

FleetMonitor::FleetMonitor(QObject *parent)
    : QObject(parent)
{
    m_timer = new QTimer(this);
    connect(m_timer, &QTimer::timeout, this, &FleetMonitor::refresh);
}

void FleetMonitor::setDevices(const QList<DeviceEntry> &devices)
{
    m_devices = devices;
    QSet<QString> ids;
    for (const DeviceEntry &e : devices)
        ids.insert(e.id);
    // Forget routers that were removed; their clients go with them.
    for (auto it = m_clients.begin(); it != m_clients.end();) {
        if (!ids.contains(it.key())) {
            if (it.value())
                it.value()->deleteLater();
            m_clientKey.remove(it.key());
            it = m_clients.erase(it);
        } else {
            ++it;
        }
    }
    for (auto it = m_info.begin(); it != m_info.end();)
        it = ids.contains(it.key()) ? std::next(it) : m_info.erase(it);
    m_queue.removeIf([&ids](const QString &id) { return !ids.contains(id); });
}

void FleetMonitor::setAutoRefresh(int seconds)
{
    if (seconds <= 0) {
        m_timer->stop();
        return;
    }
    m_timer->start(seconds * 1000);
}

void FleetMonitor::refresh()
{
    if (m_inRound)
        return;
    m_inRound = true;
    for (const DeviceEntry &e : m_devices)
        if (!m_queue.contains(e.id))
            m_queue << e.id;
    if (m_queue.isEmpty()) {
        m_inRound = false;
        emit roundFinished(0, 0);
        return;
    }
    pump();
}

void FleetMonitor::refreshOne(const QString &id)
{
    if (!m_queue.contains(id))
        m_queue.prepend(id);
    pump();
}

void FleetMonitor::pump()
{
    while (m_active < m_maxParallel && !m_queue.isEmpty()) {
        const QString id = m_queue.takeFirst();
        for (const DeviceEntry &e : std::as_const(m_devices))
            if (e.id == id) {
                ++m_active;
                poll(e);
                break;
            }
    }
}

RutosClient *FleetMonitor::clientFor(const DeviceEntry &e)
{
    const QString key = e.baseUrl().toString() + u'|' + e.username + u'|' + e.password;
    QPointer<RutosClient> &c = m_clients[e.id];
    if (c && m_clientKey.value(e.id) == key)
        return c;
    if (c)
        c->deleteLater();
    c = new RutosClient(this);
    c->setBaseUrl(e.baseUrl());
    c->setIgnoreSslErrors(e.ignoreSsl);
    c->setCredentials(e.username, e.password);
    m_clientKey.insert(e.id, key);
    return c;
}

void FleetMonitor::poll(const DeviceEntry &e)
{
    const QString id = e.id;
    FleetInfo &info = m_info[id];
    if (info.model.isEmpty())
        info.model = e.model;
    if (e.password.isEmpty()) {
        info.state = FleetInfo::NoPassword;
        info.error = tr("No saved password");
        info.checked = QDateTime::currentDateTime();
        finishOne(id);
        return;
    }
    info.state = FleetInfo::Checking;
    emit updated(id);

    RutosClient *c = clientFor(e);
    const bool checkUpdates = !m_lastUpdateCheck.contains(id)
                              || m_lastUpdateCheck.value(id).secsTo(QDateTime::currentDateTime()) >= m_updateEvery;

    auto afterLogin = [this, id, c, checkUpdates] {
        // device status first: it tells whether the router answers at all.
        c->get(QLatin1String(Endpoints::DeviceStatus), this, [this, id, c, checkUpdates](const ApiResult &r) {
            FleetInfo &info = m_info[id];
            info.checked = QDateTime::currentDateTime();
            if (!r.ok) {
                info.state = r.httpStatus == 0 ? FleetInfo::Offline
                             : (r.httpStatus == 401 || r.errorCode == 120 || r.errorCode == 121) ? FleetInfo::AuthFailed
                                                                                                 : FleetInfo::Error;
                info.error = r.error;
                info.latencyMs = -1;
                finishOne(id);
                return;
            }
            info.state = FleetInfo::Online;
            info.error.clear();
            info.latencyMs = int(r.elapsedMs);
            applyDevice(info, r.data);

            auto pending = std::make_shared<int>(checkUpdates ? 3 : 2);
            auto step = [this, id, pending] {
                if (--*pending == 0)
                    finishOne(id);
            };
            c->get(QLatin1String(Endpoints::DeviceUsage), this, [this, id, step](const ApiResult &u) {
                if (u.ok)
                    applyUsage(m_info[id], u.data);
                step();
            });
            c->get(QLatin1String(Endpoints::Modems), this, [this, id, step](const ApiResult &m) {
                if (m.ok)
                    applyModems(m_info[id], m.data);
                step();
            });
            if (checkUpdates)
                c->get(kFwUpdates, this, [this, id, step](const ApiResult &f) {
                    if (f.ok) {
                        applyUpdates(m_info[id], f.data);
                        m_lastUpdateCheck.insert(id, QDateTime::currentDateTime());
                    }
                    step();
                });
        });
    };

    if (c->hasSession()) {
        afterLogin();
        return;
    }
    c->login(this, [this, id, afterLogin](const ApiResult &r) {
        if (!r.ok) {
            FleetInfo &info = m_info[id];
            info.checked = QDateTime::currentDateTime();
            info.state = r.httpStatus == 0 ? FleetInfo::Offline : FleetInfo::AuthFailed;
            info.error = r.error;
            info.latencyMs = -1;
            finishOne(id);
            return;
        }
        afterLogin();
    });
}

void FleetMonitor::finishOne(const QString &id)
{
    --m_active;
    emit updated(id);
    if (!m_queue.isEmpty()) {
        pump();
        return;
    }
    if (m_active == 0 && m_inRound) {
        m_inRound = false;
        int online = 0;
        for (const DeviceEntry &e : std::as_const(m_devices))
            online += m_info.value(e.id).state == FleetInfo::Online;
        emit roundFinished(online, int(m_devices.size()));
    }
}

void FleetMonitor::applyDevice(FleetInfo &info, const QJsonValue &d)
{
    const QString model = JsonUtil::productModel(d);
    if (!model.isEmpty())
        info.model = model;
    info.firmware = JsonUtil::text(JsonUtil::firstOf(d, {"static.fw_version", "fw_version", "firmware"}));
    info.hostname = JsonUtil::text(JsonUtil::firstOf(d, {"static.hostname", "hostname"}));
    info.serial = JsonUtil::text(JsonUtil::firstOf(d, {"mnfinfo.serial", "serial"}));
    info.mac = JsonUtil::text(JsonUtil::firstOf(d, {"mnfinfo.mac", "mnfinfo.macEth", "mac"}));
}

void FleetMonitor::applyUsage(FleetInfo &info, const QJsonValue &u)
{
    const double up = num(u, {"uptime_seconds"});
    if (!std::isnan(up))
        info.uptime = qint64(up);
    const double load = num(u, {"load.min1", "loadavg"});
    if (!std::isnan(load))
        info.load = load;
    const double pct = num(u, {"memory.ram_percentage"});
    if (!std::isnan(pct)) {
        info.ramPercent = pct;
    } else {
        const double total = num(u, {"memory.ram_total"});
        const double used = num(u, {"memory.ram_used"});
        if (!std::isnan(total) && !std::isnan(used) && total > 0)
            info.ramPercent = used * 100.0 / total;
    }
}

void FleetMonitor::applyModems(FleetInfo &info, const QJsonValue &m)
{
    // First connected modem, else the first one.
    QJsonObject pick;
    const QJsonArray list = m.isArray() ? m.toArray() : QJsonArray{m};
    for (const QJsonValue &v : list) {
        const QJsonObject o = v.toObject();
        if (pick.isEmpty())
            pick = o;
        const QString state = JsonUtil::text(o.value(u"state")).toLower();
        if (state.contains(QLatin1String("connected")) && !state.contains(QLatin1String("disconnected"))) {
            pick = o;
            break;
        }
    }
    if (pick.isEmpty())
        return;
    info.rsrp = num(pick, {"rsrp"});
    info.rssi = num(pick, {"rssi", "signal"});
    info.operatorName = JsonUtil::meaningful(JsonUtil::text(JsonUtil::firstOf(pick, {"operator", "oper", "provider"})));
    info.network = JsonUtil::meaningful(JsonUtil::text(JsonUtil::firstOf(pick, {"conntype", "ntype", "net_mode", "network_type"})));
    info.imei = JsonUtil::meaningful(JsonUtil::text(JsonUtil::firstOf(pick, {"imei"})));
    info.iccid = JsonUtil::meaningful(JsonUtil::text(JsonUtil::firstOf(pick, {"iccid"})));
    const QString sim = JsonUtil::text(JsonUtil::firstOf(pick, {"simstate", "pinstate"}));
    if (sim.contains(QLatin1String("not inserted"), Qt::CaseInsensitive))
        info.network = QObject::tr("no SIM");
}

void FleetMonitor::applyUpdates(FleetInfo &info, const QJsonValue &u)
{
    info.update = JsonUtil::text(JsonUtil::firstOf(u, {"device.version", "version"})).trimmed();
}
