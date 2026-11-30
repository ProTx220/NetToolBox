#pragma once

#include "core/DeviceStore.h"

#include <QByteArray>
#include <QDateTime>
#include <QList>
#include <QObject>
#include <QString>

#include <functional>

class RutosClient;

// Configuration backups: /api/backup/actions/generate + download.
namespace Backup {

struct Archive {
    bool ok = false;
    QString error;
    QByteArray data;     // the archive itself
    QString serverName;  // file name the router suggested, if any
    QString sha256;
    QString md5;
};

// Asks the router to build a backup (encrypted when `password` is not empty) and downloads it.
void fetch(RutosClient *client, const QString &password, QObject *context,
           std::function<void(const Archive &)> cb);

// ".tar.gz", ".zip", ".7z" from the file's magic bytes, else from the router's name, else ".tar.gz".
QString extensionFor(const QByteArray &data, const QString &serverName = {});
// "RUTX11_Office_2026-11-23_1405.tar.gz": model, router name (both optional), time.
QString fileName(const QString &deviceName, const QString &model, const QDateTime &when,
                 const QString &extension = QStringLiteral(".tar.gz"));
// `dir/name`, or `dir/name (2).ext` ... when that file exists already.
QString uniquePath(const QString &dir, const QString &name);

// Backs up several routers one after another (two at a time) into one folder.
class Runner : public QObject
{
    Q_OBJECT
public:
    enum State { Waiting, Connecting, Downloading, Saved, Failed };
    Q_ENUM(State)

    Runner(const QList<DeviceEntry> &devices, const QString &folder, const QString &password,
           QObject *parent = nullptr);
    void start();
    void cancel();
    bool isRunning() const { return m_running; }
    QString filePath(int index) const { return m_files.value(index); }

signals:
    void stateChanged(int index, Backup::Runner::State state, const QString &text);
    void finished(int saved, int failed);

private:
    void next();
    void done(int index, bool ok, const QString &text);

    QList<DeviceEntry> m_devices;
    QString m_folder;
    QString m_password;
    QHash<int, QString> m_files;
    int m_next = 0;
    int m_active = 0;
    int m_saved = 0;
    int m_failed = 0;
    bool m_running = false;
    bool m_cancelled = false;
};

} // namespace Backup
