#include "Backup.h"
#include "RutosClient.h"

#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QDir>
#include <QFileInfo>
#include <QJsonObject>
#include <QRegularExpression>
#include <QSaveFile>

namespace Backup {

namespace {
const QString kGenerate = QStringLiteral("/api/backup/actions/generate");
const QString kDownload = QStringLiteral("/api/backup/actions/download");

QString cleanPart(QString s)
{
    static const QRegularExpression bad(QStringLiteral(R"([^\w\-.]+)"));
    s.replace(bad, QStringLiteral("-"));
    while (s.contains(QLatin1String("--")))
        s.replace(QLatin1String("--"), QLatin1String("-"));
    s.remove(QRegularExpression(QStringLiteral("^[-.]+|[-.]+$")));
    return s.left(40);
}
} // namespace

void fetch(RutosClient *client, const QString &password, QObject *context,
           std::function<void(const Archive &)> cb)
{
    QJsonObject req{{QStringLiteral("encrypt"), password.isEmpty() ? QStringLiteral("0") : QStringLiteral("1")}};
    if (!password.isEmpty())
        req.insert(QStringLiteral("password"), password);
    client->post(kGenerate, QJsonObject{{QStringLiteral("data"), req}}, context,
                 [client, context, cb](const ApiResult &g) {
        if (!g.ok) {
            Archive a;
            a.error = g.error;
            cb(a);
            return;
        }
        const QJsonObject info = g.data.toObject();
        const QString sha = info.value(u"sha256").toString();
        const QString md5 = info.value(u"md5").toString();
        client->post(kDownload, QJsonValue::Undefined, context, [cb, sha, md5](const ApiResult &d) {
            Archive a;
            a.sha256 = sha;
            a.md5 = md5;
            a.serverName = d.fileName;
            if (!d.ok) {
                a.error = d.error;
            } else if (d.raw.isEmpty() || d.contentType.contains(QLatin1String("json"))) {
                a.error = QObject::tr("The router answered without a file.");
            } else {
                a.ok = true;
                a.data = d.raw;
            }
            cb(a);
        });
    });
}

QString extensionFor(const QByteArray &data, const QString &serverName)
{
    if (data.startsWith("\x1f\x8b"))
        return QStringLiteral(".tar.gz");
    if (data.startsWith("PK\x03\x04"))
        return QStringLiteral(".zip");
    if (data.startsWith("7z\xbc\xaf"))
        return QStringLiteral(".7z");
    for (const char *ext : {".tar.gz", ".tgz", ".zip", ".7z", ".tar"})
        if (serverName.endsWith(QLatin1String(ext), Qt::CaseInsensitive))
            return QLatin1String(ext);
    return QStringLiteral(".tar.gz");
}

QString fileName(const QString &deviceName, const QString &model, const QDateTime &when, const QString &extension)
{
    QStringList parts;
    const QString m = cleanPart(model);
    const QString n = cleanPart(deviceName);
    if (!m.isEmpty())
        parts << m;
    if (!n.isEmpty() && n.compare(m, Qt::CaseInsensitive) != 0)
        parts << n;
    if (parts.isEmpty())
        parts << QStringLiteral("backup");
    parts << when.toString(QStringLiteral("yyyy-MM-dd_HHmm"));
    return parts.join(u'_') + extension;
}

QString uniquePath(const QString &dir, const QString &name)
{
    const QDir d(dir);
    QString path = d.filePath(name);
    if (!QFileInfo::exists(path))
        return path;
    // Keep double extensions (.tar.gz) together.
    qsizetype dot = name.indexOf(u'.');
    if (dot <= 0)
        dot = name.size();
    const QString stem = name.left(dot);
    const QString ext = name.mid(dot);
    for (int i = 2;; ++i) {
        path = d.filePath(QStringLiteral("%1 (%2)%3").arg(stem).arg(i).arg(ext));
        if (!QFileInfo::exists(path))
            return path;
    }
}

// --- Runner ---------------------------------------------------------------------------------

Runner::Runner(const QList<DeviceEntry> &devices, const QString &folder, const QString &password, QObject *parent)
    : QObject(parent)
    , m_devices(devices)
    , m_folder(folder)
    , m_password(password)
{
}

void Runner::start()
{
    if (m_running)
        return;
    m_running = true;
    m_cancelled = false;
    m_next = m_active = m_saved = m_failed = 0;
    QDir().mkpath(m_folder);
    for (int i = 0; i < m_devices.size(); ++i)
        emit stateChanged(i, Waiting, tr("Waiting"));
    if (m_devices.isEmpty()) {
        m_running = false;
        emit finished(0, 0);
        return;
    }
    next();
    next();
}

void Runner::cancel()
{
    m_cancelled = true;
    for (int i = m_next; i < m_devices.size(); ++i)
        done(i, false, tr("Cancelled"));
    m_next = int(m_devices.size());
}

void Runner::next()
{
    if (m_cancelled || m_next >= m_devices.size())
        return;
    const int index = m_next++;
    ++m_active;
    const DeviceEntry e = m_devices.at(index);
    if (e.password.isEmpty()) {
        --m_active;
        done(index, false, tr("No saved password"));
        next();
        return;
    }
    auto *client = new RutosClient(this);
    client->setBaseUrl(e.baseUrl());
    client->setIgnoreSslErrors(e.ignoreSsl);
    client->setCredentials(e.username, e.password);
    emit stateChanged(index, Connecting, tr("Connecting…"));

    auto finish = [this, index, client](bool ok, const QString &text) {
        client->deleteLater();
        --m_active;
        done(index, ok, text);
        next();
    };
    client->login(this, [this, index, client, e, finish](const ApiResult &r) {
        if (!r.ok) {
            finish(false, tr("Login failed: %1").arg(r.error));
            return;
        }
        emit stateChanged(index, Downloading, tr("Downloading backup…"));
        fetch(client, m_password, this, [this, index, e, finish](const Archive &a) {
            if (!a.ok) {
                finish(false, a.error);
                return;
            }
            const QString name = fileName(e.name.isEmpty() ? e.host() : e.name, e.model,
                                          QDateTime::currentDateTime(), extensionFor(a.data, a.serverName));
            const QString path = uniquePath(m_folder, name);
            QSaveFile f(path);
            if (!f.open(QIODevice::WriteOnly) || f.write(a.data) != a.data.size() || !f.commit()) {
                finish(false, tr("Could not write %1: %2").arg(QDir::toNativeSeparators(path), f.errorString()));
                return;
            }
            m_files.insert(index, path);
            finish(true, tr("Saved %1 (%2)").arg(QFileInfo(path).fileName(), Format::bytes(a.data.size())));
        });
    });
}

void Runner::done(int index, bool ok, const QString &text)
{
    ok ? ++m_saved : ++m_failed;
    emit stateChanged(index, ok ? Saved : Failed, text);
    if (m_running && m_active == 0 && m_saved + m_failed >= m_devices.size()) {
        m_running = false;
        emit finished(m_saved, m_failed);
    }
}

} // namespace Backup
