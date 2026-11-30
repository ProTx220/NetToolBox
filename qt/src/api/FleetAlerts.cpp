#include "FleetAlerts.h"

#include "core/Format.h"

#include <QSettings>

#include <cmath>

AlertRules AlertRules::fromSettings()
{
    QSettings s;
    s.beginGroup(QStringLiteral("alerts"));
    AlertRules r;
    r.offline = s.value(QStringLiteral("offline"), r.offline).toBool();
    r.offlineMinutes = s.value(QStringLiteral("offlineMinutes"), r.offlineMinutes).toInt();
    r.signal = s.value(QStringLiteral("signal"), r.signal).toBool();
    r.rsrpBelow = s.value(QStringLiteral("rsrpBelow"), r.rsrpBelow).toDouble();
    r.load = s.value(QStringLiteral("load"), r.load).toBool();
    r.loadAbove = s.value(QStringLiteral("loadAbove"), r.loadAbove).toDouble();
    r.ram = s.value(QStringLiteral("ram"), r.ram).toBool();
    r.ramAbove = s.value(QStringLiteral("ramAbove"), r.ramAbove).toDouble();
    r.reboot = s.value(QStringLiteral("reboot"), r.reboot).toBool();
    r.firmware = s.value(QStringLiteral("firmware"), r.firmware).toBool();
    r.background = s.value(QStringLiteral("background"), r.background).toBool();
    return r;
}

void AlertRules::save() const
{
    QSettings s;
    s.beginGroup(QStringLiteral("alerts"));
    s.setValue(QStringLiteral("offline"), offline);
    s.setValue(QStringLiteral("offlineMinutes"), offlineMinutes);
    s.setValue(QStringLiteral("signal"), signal);
    s.setValue(QStringLiteral("rsrpBelow"), rsrpBelow);
    s.setValue(QStringLiteral("load"), load);
    s.setValue(QStringLiteral("loadAbove"), loadAbove);
    s.setValue(QStringLiteral("ram"), ram);
    s.setValue(QStringLiteral("ramAbove"), ramAbove);
    s.setValue(QStringLiteral("reboot"), reboot);
    s.setValue(QStringLiteral("firmware"), firmware);
    s.setValue(QStringLiteral("background"), background);
}

AlertEngine::AlertEngine(QObject *parent)
    : QObject(parent)
    , m_rules(AlertRules::fromSettings())
    , m_now([] { return QDateTime::currentDateTime(); })
{
}

void AlertEngine::raise(Alert::Kind kind, const QString &id, const QString &name, const QString &text)
{
    Alert a{kind, m_now(), id, name, text};
    m_history.prepend(a);
    while (m_history.size() > 300)
        m_history.removeLast();
    ++m_unseen;
    emit alert(a);
    emit changed();
}

void AlertEngine::update(const QString &id, const QString &name, const FleetInfo &info)
{
    if (info.state == FleetInfo::Checking || info.state == FleetInfo::Unknown || info.state == FleetInfo::NoPassword)
        return;
    State &st = m_states[id];
    const QDateTime now = m_now();

    // Offline: only after it stayed away for a while (one lost poll isn't news).
    const bool answering = info.state == FleetInfo::Online;
    if (!answering) {
        if (!st.offlineSince.isValid())
            st.offlineSince = now;
        const qint64 away = st.offlineSince.secsTo(now);
        if (m_rules.offline && !st.offlineReported && away >= qint64(m_rules.offlineMinutes) * 60) {
            st.offlineReported = true;
            const QString why = info.state == FleetInfo::AuthFailed ? tr("login fails") : tr("not answering");
            raise(Alert::Offline, id, name,
                  tr("%1 since %2").arg(why, st.offlineSince.toString(QStringLiteral("HH:mm"))));
        }
        return; // the other checks need an answer
    }
    if (st.offlineReported)
        raise(Alert::Online, id, name, tr("back after %1").arg(Format::duration(st.offlineSince.secsTo(now))));
    st.offlineSince = QDateTime();
    st.offlineReported = false;

    // Rebooted: uptime went down (the first answer only sets the baseline).
    if (st.seen && m_rules.reboot && info.uptime >= 0 && st.uptime >= 0 && info.uptime + 60 < st.uptime)
        raise(Alert::Rebooted, id, name, tr("restarted (up %1)").arg(Format::duration(info.uptime)));
    if (info.uptime >= 0)
        st.uptime = info.uptime;

    // Signal, with 3 dB of hysteresis so a value around the limit doesn't flap.
    const double rsrp = info.rsrp;
    if (m_rules.signal && !std::isnan(rsrp)) {
        if (!st.weak && rsrp < m_rules.rsrpBelow) {
            st.weak = true;
            raise(Alert::WeakSignal, id, name, tr("weak signal: RSRP %1 dBm").arg(qRound(rsrp)));
        } else if (st.weak && rsrp >= m_rules.rsrpBelow + 3) {
            st.weak = false;
            raise(Alert::SignalOk, id, name, tr("signal back to RSRP %1 dBm").arg(qRound(rsrp)));
        }
    }
    if (m_rules.load && info.load >= 0) {
        if (!st.highLoad && info.load > m_rules.loadAbove) {
            st.highLoad = true;
            raise(Alert::HighLoad, id, name, tr("high load: %1").arg(info.load, 0, 'f', 2));
        } else if (st.highLoad && info.load < m_rules.loadAbove * 0.8) {
            st.highLoad = false;
            raise(Alert::LoadOk, id, name, tr("load back to %1").arg(info.load, 0, 'f', 2));
        }
    }
    if (m_rules.ram && info.ramPercent >= 0) {
        if (!st.highRam && info.ramPercent > m_rules.ramAbove) {
            st.highRam = true;
            raise(Alert::HighRam, id, name, tr("memory %1 % used").arg(qRound(info.ramPercent)));
        } else if (st.highRam && info.ramPercent < m_rules.ramAbove - 5) {
            st.highRam = false;
            raise(Alert::RamOk, id, name, tr("memory back to %1 %").arg(qRound(info.ramPercent)));
        }
    }
    if (m_rules.firmware && info.updateAvailable() && st.firmwareReported != info.update) {
        st.firmwareReported = info.update;
        raise(Alert::FirmwareAvailable, id, name, tr("firmware %1 is available").arg(info.update));
    }
    st.seen = true;
}

void AlertEngine::forget(const QString &id)
{
    m_states.remove(id);
}

void AlertEngine::markSeen()
{
    if (m_unseen == 0)
        return;
    m_unseen = 0;
    emit changed();
}

void AlertEngine::clear()
{
    m_history.clear();
    m_unseen = 0;
    emit changed();
}

QSet<QString> AlertEngine::troubled() const
{
    QSet<QString> out;
    for (auto it = m_states.begin(); it != m_states.end(); ++it)
        if (it->offlineReported || it->weak || it->highLoad || it->highRam)
            out.insert(it.key());
    return out;
}
