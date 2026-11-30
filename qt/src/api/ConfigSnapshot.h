#pragma once

#include "ApiSpec.h"

#include <QDateTime>
#include <QHash>
#include <QJsonObject>
#include <QJsonValue>
#include <QList>
#include <QObject>
#include <QSharedPointer>
#include <QStringList>

class RutosClient;

// Configuration snapshots: every settings page of a router (from its API spec) saved as JSON,
// and the differences between two snapshots (or a snapshot and the router now).
namespace ConfigSnapshot {

struct Section {
    QString path;       // spec path, "/firewall/port_forwards/config"
    QStringList menu;   // "Network", "Firewall", "Port Forwards"
    QString title;      // tab title within the page
    QJsonValue data;    // what GET returned
};

struct Snapshot {
    QString name;       // router name (or address)
    QString address;
    QString model;
    QString firmware;
    QString spec;       // spec file it was taken with
    QDateTime taken;
    QList<Section> sections;
    QStringList missing;            // pages the router doesn't have (122 / 404 / 501)
    QHash<QString, QString> errors; // path -> error, other failures
    QString file;                   // where it was loaded from / saved to
    bool isValid() const { return taken.isValid(); }
    const Section *section(const QString &path) const;
};

QJsonObject toJson(const Snapshot &s);
Snapshot fromJson(const QJsonObject &o, QString *error = nullptr);
bool save(Snapshot &s, const QString &path, QString *error = nullptr); // sets s.file
Snapshot load(const QString &path, QString *error = nullptr);
// %APPDATA%/TeltoBox/TeltoBox/snapshots/<key> (key: router address, file-name safe)
QString folderFor(const QString &deviceKey);
// Newest first.
QList<Snapshot> list(const QString &deviceKey);
QString fileNameFor(const Snapshot &s);

struct Change {
    enum Kind { Added, Removed, Changed };
    Kind kind = Changed;
    QStringList menu;   // page
    QString path;       // spec path
    QString item;       // entry of a list ("cfg0592bd" / its name), empty for single settings
    QString field;      // "dest_port", "wan.mtu"; empty = the whole entry / page
    QString before;
    QString after;
    bool secret = false; // value hidden (passwords, keys): only "changed" is shown
    // For putting things back (Restore): the raw values and the entry itself.
    QString itemId;          // "cfg0592bd" ("" = single settings, "#3" = list without ids)
    QJsonValue beforeJson;   // undefined when the field / entry didn't exist
    QJsonValue afterJson;
    QJsonObject entry;       // whole entry, for added / removed entries
};
// What changed from `a` to `b`. Pages present in one snapshot only count as added / removed.
QList<Change> diff(const Snapshot &a, const Snapshot &b);
bool isSecretKey(const QString &key);

// Restore: make the router (= `b` of the diff, "now") look like the snapshot (`a`) again for
// the chosen changes. One step = one API request.
struct RestoreStep {
    QString title;          // "Network › Firewall › Port Forwards: ssh (cfg02): dest_port"
    QByteArray method;
    QString url;            // "/api/..."
    QJsonValue body;
    QList<int> changes;     // indexes into the change list
};
// Why a change can't be put back, or "" when it can.
QString restoreBlocker(const ApiSpec &spec, const Change &c);
QList<RestoreStep> planRestore(const ApiSpec &spec, const QList<Change> &changes, const QList<int> &chosen,
                               QStringList *skipped = nullptr);

class Restorer : public QObject
{
    Q_OBJECT
public:
    Restorer(RutosClient *client, const QList<RestoreStep> &steps, QObject *parent = nullptr);
    void start();
    QStringList failures() const { return m_failures; }

signals:
    void stepDone(int index, bool ok, const QString &error);
    void finished(int ok, int failed);

private:
    void next();
    RutosClient *m_client;
    QList<RestoreStep> m_steps;
    QStringList m_failures;
    int m_index = 0;
    int m_ok = 0;
};

// Reads every settings page of a router into a Snapshot, a few requests at a time.
class Collector : public QObject
{
    Q_OBJECT
public:
    Collector(RutosClient *client, QSharedPointer<ApiSpec> spec, const QString &model, QObject *parent = nullptr);
    void start();
    void cancel();
    bool isRunning() const { return m_running; }
    Snapshot result() const { return m_snap; }
    // Endpoints a snapshot reads for this spec + model (public for tests).
    static QList<SpecEndpoint> endpoints(const ApiSpec &spec, const QString &model);

signals:
    void progress(int done, int total);
    void finished(bool ok, const QString &error);

private:
    void next();

    RutosClient *m_client;
    QSharedPointer<ApiSpec> m_spec;
    QList<SpecEndpoint> m_todo;
    Snapshot m_snap;
    int m_index = 0;
    int m_active = 0;
    int m_done = 0;
    bool m_running = false;
    bool m_cancelled = false;
};

} // namespace ConfigSnapshot
