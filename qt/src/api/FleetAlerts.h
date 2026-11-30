#pragma once

#include "Fleet.h"

#include <QDateTime>
#include <QHash>
#include <QList>
#include <QMetaType>
#include <QObject>
#include <QSet>
#include <functional>

// Rules over the Fleet's polled router states: each problem is reported once when it starts and
// once when it is over (not on every poll).
struct AlertRules {
    bool offline = true;
    int offlineMinutes = 2;     // not answering for this long
    bool signal = true;
    double rsrpBelow = -110;    // dBm
    bool load = false;
    double loadAbove = 3.0;     // 1-min load average
    bool ram = false;
    double ramAbove = 90;       // %
    bool reboot = true;         // uptime started again
    bool firmware = true;       // the server offers a newer firmware
    bool background = true;     // keep polling the fleet while the Fleet tab is closed

    static AlertRules fromSettings(); // QSettings "alerts/*"
    void save() const;
};

struct Alert {
    enum Kind { Offline, Online, WeakSignal, SignalOk, HighLoad, LoadOk, HighRam, RamOk, Rebooted, FirmwareAvailable,
                ConfigChanged, JobDone, JobFailed };
    Kind kind;
    QDateTime when;
    QString routerId;
    QString router;      // name shown
    QString text;
    bool problem() const
    {
        return kind == Offline || kind == WeakSignal || kind == HighLoad || kind == HighRam || kind == Rebooted
               || kind == ConfigChanged || kind == JobFailed;
    }
};

Q_DECLARE_METATYPE(Alert)

class AlertEngine : public QObject
{
    Q_OBJECT
public:
    explicit AlertEngine(QObject *parent = nullptr);

    void setRules(const AlertRules &rules) { m_rules = rules; }
    AlertRules rules() const { return m_rules; }
    // Tests drive the clock.
    void setClock(std::function<QDateTime()> now) { m_now = std::move(now); }

    // Feed every new state of a router (from FleetMonitor::updated).
    void update(const QString &id, const QString &name, const FleetInfo &info);
    void forget(const QString &id);
    // Events from elsewhere (scheduled jobs, configuration changes).
    void report(Alert::Kind kind, const QString &id, const QString &name, const QString &text) { raise(kind, id, name, text); }

    QList<Alert> history() const { return m_history; } // newest first, at most 300
    int unseen() const { return m_unseen; }
    void markSeen();
    void clear();
    // Routers with a problem going on right now.
    QSet<QString> troubled() const;

signals:
    void alert(const Alert &a);
    void changed();

private:
    struct State {
        bool seen = false;          // got at least one answer once
        QDateTime offlineSince;     // invalid = answering
        bool offlineReported = false;
        bool weak = false, highLoad = false, highRam = false;
        qint64 uptime = -1;
        QString firmwareReported;   // version already reported
    };
    void raise(Alert::Kind kind, const QString &id, const QString &name, const QString &text);

    AlertRules m_rules;
    QHash<QString, State> m_states;
    QList<Alert> m_history;
    int m_unseen = 0;
    std::function<QDateTime()> m_now;
};
