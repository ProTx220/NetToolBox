#pragma once

#include "core/DeviceStore.h"

#include <QList>
#include <QObject>
#include <QPointer>

class RutosClient;

// One action on several routers (from the Fleet tab), two at a time:
//   Firmware: the router downloads the newer firmware from Teltonika's server (FOTA), checks it and
//             flashes it (keeping settings); then we wait until it answers with the new version.
//   Reboot:   reboot.
//   Snapshot: a configuration snapshot into the router's snapshot folder.
class BulkJob : public QObject
{
    Q_OBJECT
public:
    enum Action { Firmware, Reboot, Snapshot };
    Q_ENUM(Action)
    enum State { Waiting, Working, Done, Skipped, Failed };
    Q_ENUM(State)

    BulkJob(const QList<DeviceEntry> &devices, Action action, QObject *parent = nullptr);

    void setKeepSettings(bool on) { m_keepSettings = on; }
    void setWaitForReturn(bool on) { m_waitReturn = on; }
    // Seconds; shorter in tests.
    void setTimeouts(int downloadSec, int returnSec, int pollMs = 2000)
    {
        m_downloadSec = downloadSec;
        m_returnSec = returnSec;
        m_pollMs = pollMs;
    }
    void start();
    void cancel();
    bool isRunning() const { return m_running; }
    State state(int index) const { return m_states.value(index, Waiting); }
    static QString actionName(Action a);

signals:
    void stateChanged(int index, BulkJob::State state, const QString &text);
    void finished(int done, int skipped, int failed);

private:
    struct Worker;
    void next();
    void finishOne(int index, State state, const QString &text);
    void runFirmware(Worker *w);
    void runReboot(Worker *w);
    void runSnapshot(Worker *w);

    QList<DeviceEntry> m_devices;
    Action m_action;
    QList<State> m_states;
    bool m_keepSettings = true;
    bool m_waitReturn = true;
    int m_downloadSec = 30 * 60;
    int m_returnSec = 15 * 60;
    int m_pollMs = 2000;
    int m_next = 0;
    int m_active = 0;
    bool m_running = false;
    bool m_cancelled = false;
};
