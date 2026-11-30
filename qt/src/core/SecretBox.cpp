// libsecret (GLib) first: GLib uses "signals" as a name, Qt defines it as a macro.
#ifdef TELTOBOX_HAVE_LIBSECRET
#include <libsecret/secret.h>
#endif

#include "SecretBox.h"

#include <QByteArray>

#ifdef Q_OS_WIN
#include <windows.h>
#include <dpapi.h>
#endif

namespace SecretBox {

#ifdef TELTOBOX_HAVE_LIBSECRET
namespace {
const SecretSchema *schema()
{
    static const SecretSchema s = {"org.teltobox.RouterPassword",
                                   SECRET_SCHEMA_NONE,
                                   {{"device", SECRET_SCHEMA_ATTRIBUTE_STRING}, {nullptr, SecretSchemaAttributeType(0)}},
                                   0, nullptr, nullptr, nullptr, nullptr, nullptr, nullptr, nullptr};
    return &s;
}

// Tests (and a broken keyring) can turn it off.
bool keyringWanted()
{
    return qEnvironmentVariableIsEmpty("TELTOBOX_NO_KEYRING");
}

bool keyringStore(const QString &key, const QString &plain, const QString &label)
{
    if (!keyringWanted() || key.isEmpty())
        return false;
    GError *error = nullptr;
    const QByteArray k = key.toUtf8(), p = plain.toUtf8();
    const QByteArray l = (label.isEmpty() ? QStringLiteral("TeltoBox router password") : QStringLiteral("TeltoBox: ") + label).toUtf8();
    const gboolean ok = secret_password_store_sync(schema(), SECRET_COLLECTION_DEFAULT, l.constData(), p.constData(),
                                                   nullptr, &error, "device", k.constData(), nullptr);
    if (error)
        g_error_free(error);
    return ok;
}

bool keyringLookup(const QString &key, QString *out)
{
    if (!keyringWanted())
        return false;
    GError *error = nullptr;
    const QByteArray k = key.toUtf8();
    gchar *pw = secret_password_lookup_sync(schema(), nullptr, &error, "device", k.constData(), nullptr);
    if (error)
        g_error_free(error);
    if (!pw)
        return false;
    *out = QString::fromUtf8(pw);
    secret_password_free(pw);
    return true;
}
} // namespace
#endif

QString protect(const QString &key, const QString &plain, const QString &label)
{
    if (plain.isEmpty())
        return {};
    QByteArray in = plain.toUtf8();
#ifdef Q_OS_WIN
    Q_UNUSED(key);
    Q_UNUSED(label);
    DATA_BLOB inBlob{static_cast<DWORD>(in.size()), reinterpret_cast<BYTE *>(in.data())};
    DATA_BLOB outBlob{};
    if (CryptProtectData(&inBlob, L"TeltoBox", nullptr, nullptr, nullptr,
                         CRYPTPROTECT_UI_FORBIDDEN, &outBlob)) {
        const QByteArray enc(reinterpret_cast<const char *>(outBlob.pbData),
                             static_cast<qsizetype>(outBlob.cbData));
        LocalFree(outBlob.pbData);
        return QStringLiteral("dpapi:") + QString::fromLatin1(enc.toBase64());
    }
#elif defined(TELTOBOX_HAVE_LIBSECRET)
    if (keyringStore(key, plain, label))
        return QStringLiteral("secret:") + key;
#else
    Q_UNUSED(key);
    Q_UNUSED(label);
#endif
    return QStringLiteral("b64:") + QString::fromLatin1(in.toBase64());
}

QString unprotect(const QString &stored)
{
    if (stored.startsWith(QLatin1String("b64:")))
        return QString::fromUtf8(QByteArray::fromBase64(stored.mid(4).toLatin1()));
#ifdef TELTOBOX_HAVE_LIBSECRET
    if (stored.startsWith(QLatin1String("secret:"))) {
        QString pw;
        return keyringLookup(stored.mid(7), &pw) ? pw : QString();
    }
#endif
#ifdef Q_OS_WIN
    if (stored.startsWith(QLatin1String("dpapi:"))) {
        QByteArray enc = QByteArray::fromBase64(stored.mid(6).toLatin1());
        DATA_BLOB inBlob{static_cast<DWORD>(enc.size()), reinterpret_cast<BYTE *>(enc.data())};
        DATA_BLOB outBlob{};
        if (CryptUnprotectData(&inBlob, nullptr, nullptr, nullptr, nullptr,
                               CRYPTPROTECT_UI_FORBIDDEN, &outBlob)) {
            const QString s = QString::fromUtf8(reinterpret_cast<const char *>(outBlob.pbData),
                                                static_cast<qsizetype>(outBlob.cbData));
            SecureZeroMemory(outBlob.pbData, outBlob.cbData);
            LocalFree(outBlob.pbData);
            return s;
        }
    }
#endif
    return {};
}

void forget(const QString &key)
{
#ifdef TELTOBOX_HAVE_LIBSECRET
    if (!keyringWanted() || key.isEmpty())
        return;
    GError *error = nullptr;
    const QByteArray k = key.toUtf8();
    secret_password_clear_sync(schema(), nullptr, &error, "device", k.constData(), nullptr);
    if (error)
        g_error_free(error);
#else
    Q_UNUSED(key);
#endif
}

QString backend()
{
#ifdef Q_OS_WIN
    return QStringLiteral("DPAPI");
#elif defined(TELTOBOX_HAVE_LIBSECRET)
    if (!keyringWanted())
        return QStringLiteral("none");
    // A probe entry tells whether a keyring answers (and is unlocked).
    const QString probe = QStringLiteral("__probe__");
    const bool ok = keyringStore(probe, QStringLiteral("x"), QStringLiteral("probe"));
    if (ok)
        forget(probe);
    return ok ? QStringLiteral("Secret Service") : QStringLiteral("none");
#else
    return QStringLiteral("none");
#endif
}

} // namespace SecretBox
