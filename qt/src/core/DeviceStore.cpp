#include "DeviceStore.h"
#include "SecretBox.h"

#include <QDir>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSaveFile>
#include <QStandardPaths>
#include <QUuid>

#include <algorithm>

QUrl DeviceEntry::baseUrl() const
{
    return QUrl(QStringLiteral("%1://%2").arg(https ? QStringLiteral("https") : QStringLiteral("http"),
                                              address.trimmed()));
}

QString DeviceEntry::host() const
{
    const QUrl u = baseUrl();
    return u.host().isEmpty() ? address : u.host();
}

DeviceStore::DeviceStore()
{
    const QString dir = QStandardPaths::writableLocation(QStandardPaths::AppDataLocation);
    QDir().mkpath(dir);
    m_path = dir + QStringLiteral("/devices.json");
}

void DeviceStore::load()
{
    m_devices.clear();
    QFile f(m_path);
    if (!f.open(QIODevice::ReadOnly))
        return;
    const QJsonArray arr = QJsonDocument::fromJson(f.readAll()).object().value(u"devices").toArray();
    for (const QJsonValue &v : arr) {
        const QJsonObject o = v.toObject();
        DeviceEntry e;
        e.id = o.value(u"id").toString();
        e.name = o.value(u"name").toString();
        e.address = o.value(u"address").toString();
        e.https = o.value(u"https").toBool(true);
        e.ignoreSsl = o.value(u"ignoreSsl").toBool(true);
        e.username = o.value(u"username").toString(QStringLiteral("admin"));
        e.keepPassword = o.contains(u"password");
        const QString stored = o.value(u"password").toString();
        e.password = SecretBox::unprotect(stored);
        e.sshUser = o.value(u"sshUser").toString(QStringLiteral("root"));
        e.group = o.value(u"group").toString();
        e.note = o.value(u"note").toString();
        e.model = o.value(u"model").toString();
        e.lastSeen = QDateTime::fromString(o.value(u"lastSeen").toString(), Qt::ISODate);
        if (e.id.isEmpty())
            e.id = QUuid::createUuid().toString(QUuid::WithoutBraces);
        if (stored.startsWith(QLatin1String("secret:")) && !e.password.isEmpty())
            m_inKeyring.insert(e.id, {stored, e.password});
        m_devices.append(e);
    }
}

bool DeviceStore::save() const
{
    QJsonArray arr;
    for (const DeviceEntry &e : m_devices) {
        QJsonObject o{
            {"id", e.id},           {"name", e.name},       {"address", e.address},
            {"https", e.https},     {"ignoreSsl", e.ignoreSsl},
            {"username", e.username}, {"sshUser", e.sshUser}, {"group", e.group},
            {"note", e.note},       {"model", e.model},
        };
        if (e.keepPassword && !e.password.isEmpty()) {
            // The keyring is a D-Bus round trip: write only when the password changed.
            const auto known = m_inKeyring.constFind(e.id);
            QString stored;
            if (known != m_inKeyring.constEnd() && known->second == e.password) {
                stored = known->first;
            } else {
                stored = SecretBox::protect(e.id, e.password, e.name.isEmpty() ? e.address : e.name);
                if (stored.startsWith(QLatin1String("secret:")))
                    m_inKeyring.insert(e.id, {stored, e.password});
                else if (m_inKeyring.remove(e.id))
                    SecretBox::forget(e.id);
            }
            o.insert("password", stored);
        } else if (m_inKeyring.remove(e.id)) {
            SecretBox::forget(e.id); // password no longer kept
        }
        if (e.lastSeen.isValid())
            o.insert("lastSeen", e.lastSeen.toString(Qt::ISODate));
        arr.append(o);
    }
    // Routers that were removed: drop their keyring entries too.
    for (auto it = m_inKeyring.begin(); it != m_inKeyring.end();) {
        const QString id = it.key();
        const bool exists = std::any_of(m_devices.cbegin(), m_devices.cend(), [&id](const DeviceEntry &e) { return e.id == id; });
        if (exists) {
            ++it;
        } else {
            SecretBox::forget(id);
            it = m_inKeyring.erase(it);
        }
    }
    QSaveFile f(m_path);
    if (!f.open(QIODevice::WriteOnly))
        return false;
    f.write(QJsonDocument(QJsonObject{{"version", 1}, {"devices", arr}}).toJson());
    return f.commit();
}

const DeviceEntry *DeviceStore::findByAddress(const QString &address) const
{
    for (const DeviceEntry &e : m_devices)
        if (e.address.compare(address.trimmed(), Qt::CaseInsensitive) == 0)
            return &e;
    return nullptr;
}

QString DeviceStore::upsert(DeviceEntry entry)
{
    entry.address = entry.address.trimmed();
    for (DeviceEntry &e : m_devices) {
        if (e.address.compare(entry.address, Qt::CaseInsensitive) == 0) {
            entry.id = e.id;
            if (entry.name.isEmpty())
                entry.name = e.name;
            if (entry.group.isEmpty())
                entry.group = e.group;
            if (entry.note.isEmpty())
                entry.note = e.note;
            if (entry.model.isEmpty())
                entry.model = e.model;
            if (!entry.lastSeen.isValid())
                entry.lastSeen = e.lastSeen;
            e = entry;
            return e.id;
        }
    }
    if (entry.id.isEmpty())
        entry.id = QUuid::createUuid().toString(QUuid::WithoutBraces);
    m_devices.append(entry);
    return entry.id;
}

void DeviceStore::remove(const QString &id)
{
    m_devices.removeIf([&](const DeviceEntry &e) { return e.id == id; });
}
