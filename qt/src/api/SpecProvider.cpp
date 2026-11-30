#include "SpecProvider.h"

#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QFutureWatcher>
#include <QHash>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMutex>
#include <QNetworkReply>
#include <QRegularExpression>
#include <QSaveFile>
#include <QStandardPaths>
#include <QVersionNumber>
#include <QWeakPointer>
#include <QtConcurrent/QtConcurrentRun>

namespace {
const QString kBase = QStringLiteral("https://developers.teltonika-networks.com/docs/");
constexpr qint64 kIndexMaxAgeSec = 7 * 24 * 3600;

// Parsed specs shared by all windows (a spec is a few MB of JSON).
QHash<QString, QWeakPointer<ApiSpec>> &sharedSpecs()
{
    static QHash<QString, QWeakPointer<ApiSpec>> cache;
    return cache;
}

QVersionNumber ver(const QString &s)
{
    return QVersionNumber::fromString(s);
}
} // namespace

SpecProvider::SpecProvider(QObject *parent)
    : QObject(parent)
{
    m_nam.setTransferTimeout(60000);
}

QString SpecProvider::cacheDir()
{
    const QString dir = QStandardPaths::writableLocation(QStandardPaths::AppDataLocation) + QStringLiteral("/specs");
    QDir().mkpath(dir);
    return dir;
}

QString SpecProvider::firmwareVersion(const QString &firmware)
{
    // "RUTX_R_00.07.12.3" -> last '_' chunk "00.07.12.3" -> 7.12.3 ; "7.12" stays "7.12".
    const QString tail = firmware.section(u'_', -1);
    static const QRegularExpression num(QStringLiteral(R"(\d+)"));
    QStringList parts;
    auto it = num.globalMatch(tail);
    while (it.hasNext())
        parts << QString::number(it.next().captured().toInt());
    if (parts.size() > 2 && parts.first() == QLatin1String("0"))
        parts.removeFirst();
    return parts.join(u'.');
}

void SpecProvider::load(const QString &model, const QString &firmware)
{
    m_model = model;
    m_fw = firmwareVersion(firmware);
    emit progress(tr("Looking up the API specification for %1 %2…").arg(model, m_fw));

    const QString indexPath = cacheDir() + QStringLiteral("/available-docs.json");
    const QFileInfo fi(indexPath);
    if (fi.exists() && fi.lastModified().secsTo(QDateTime::currentDateTime()) < kIndexMaxAgeSec) {
        QFile f(indexPath);
        if (f.open(QIODevice::ReadOnly)) {
            chooseFrom(QJsonDocument::fromJson(f.readAll()).array());
            return;
        }
    }
    fetchIndex();
}

void SpecProvider::fetchIndex()
{
    QNetworkReply *reply = m_nam.get(QNetworkRequest(QUrl(kBase + QStringLiteral("available-docs.json"))));
    connect(reply, &QNetworkReply::finished, this, [this, reply] {
        reply->deleteLater();
        const QString indexPath = cacheDir() + QStringLiteral("/available-docs.json");
        QByteArray body = reply->readAll();
        if (reply->error() != QNetworkReply::NoError || !QJsonDocument::fromJson(body).isArray()) {
            // Offline: fall back to an older cached index, if any.
            QFile old(indexPath);
            if (old.open(QIODevice::ReadOnly)) {
                body = old.readAll();
            } else {
                emit failed(tr("Could not download the API index: %1").arg(reply->errorString()));
                return;
            }
        } else {
            QSaveFile f(indexPath);
            if (f.open(QIODevice::WriteOnly)) {
                f.write(body);
                f.commit();
            }
        }
        chooseFrom(QJsonDocument::fromJson(body).array());
    });
}

void SpecProvider::chooseFrom(const QJsonArray &index)
{
    // version -> spec files, for this model (or for every model if the model is unknown).
    QMap<QVersionNumber, QStringList> versions;
    QMap<QVersionNumber, QStringList> anyDevice;
    for (const QJsonValue &fam : index) {
        for (const QJsonValue &dv : fam.toObject().value(u"devices").toArray()) {
            const QJsonObject dev = dv.toObject();
            const bool mine = !m_model.isEmpty()
                              && m_model.startsWith(dev.value(u"deviceName").toString(), Qt::CaseInsensitive);
            const QJsonObject vers = dev.value(u"versions").toObject();
            for (auto it = vers.begin(); it != vers.end(); ++it) {
                QStringList files;
                for (const QJsonValue &f : it.value().toArray())
                    files << f.toObject().value(u"name").toString();
                (mine ? versions : anyDevice)[ver(it.key())] << files;
            }
        }
    }
    if (versions.isEmpty())
        versions = anyDevice;
    if (versions.isEmpty()) {
        emit failed(tr("The API index lists no specifications"));
        return;
    }

    // Exact firmware, else the newest one not newer than the router, else the oldest.
    const QVersionNumber fw = ver(m_fw);
    QVersionNumber pick = versions.firstKey();
    if (versions.contains(fw)) {
        pick = fw;
    } else {
        for (auto it = versions.begin(); it != versions.end(); ++it)
            if (QVersionNumber::compare(it.key(), fw) <= 0)
                pick = it.key();
    }
    QStringList files = versions.value(pick);
    files.removeDuplicates();
    std::sort(files.begin(), files.end(), std::greater<>()); // highest API revision first
    fetchSpec(files.value(0));
}

void SpecProvider::fetchSpec(const QString &file)
{
    if (file.isEmpty()) {
        emit failed(tr("No specification file for this firmware"));
        return;
    }
    const QString path = cacheDir() + u'/' + file;
    if (QFile::exists(path)) {
        parseFile(path);
        return;
    }
    emit progress(tr("Downloading %1…").arg(file));
    QNetworkReply *reply = m_nam.get(QNetworkRequest(QUrl(kBase + file)));
    connect(reply, &QNetworkReply::finished, this, [this, reply, path, file] {
        reply->deleteLater();
        if (reply->error() != QNetworkReply::NoError) {
            emit failed(tr("Could not download %1: %2").arg(file, reply->errorString()));
            return;
        }
        QSaveFile f(path);
        if (!f.open(QIODevice::WriteOnly)) {
            emit failed(tr("Cannot write %1").arg(path));
            return;
        }
        f.write(reply->readAll());
        f.commit();
        parseFile(path);
    });
}

void SpecProvider::loadFile(const QString &path)
{
    parseFile(path);
}

void SpecProvider::parseFile(const QString &path)
{
    const QString key = QFileInfo(path).canonicalFilePath();
    if (QSharedPointer<ApiSpec> cached = sharedSpecs().value(key).toStrongRef()) {
        m_spec = cached;
        emit ready(m_spec);
        return;
    }
    emit progress(tr("Reading %1…").arg(QFileInfo(path).fileName()));
    auto *watcher = new QFutureWatcher<QSharedPointer<ApiSpec>>(this);
    auto error = QSharedPointer<QString>::create();
    connect(watcher, &QFutureWatcher<QSharedPointer<ApiSpec>>::finished, this, [this, watcher, key, error, path] {
        watcher->deleteLater();
        QSharedPointer<ApiSpec> spec = watcher->result();
        if (!spec) {
            emit failed(tr("Invalid specification %1: %2").arg(QFileInfo(path).fileName(), *error));
            return;
        }
        spec->sourceName = QFileInfo(path).fileName();
        sharedSpecs().insert(key, spec);
        m_spec = spec;
        emit ready(spec);
    });
    watcher->setFuture(QtConcurrent::run([path, error]() -> QSharedPointer<ApiSpec> {
        QFile f(path);
        if (!f.open(QIODevice::ReadOnly)) {
            *error = f.errorString();
            return {};
        }
        return ApiSpec::fromJson(f.readAll(), error.data());
    }));
}
