// Saved router passwords: DPAPI (Windows), Secret Service keyring (Linux), base64 fallback.
#include "core/DeviceStore.h"
#include "core/SecretBox.h"

#include <QCoreApplication>
#include <QFile>
#include <QStandardPaths>
#include <QTest>

class SecretsTest : public QObject
{
    Q_OBJECT
private slots:
    void initTestCase()
    {
        QStandardPaths::setTestModeEnabled(true); // own address book, not the user's
        QCoreApplication::setOrganizationName(QStringLiteral("TeltoBoxTest"));
        QCoreApplication::setApplicationName(QStringLiteral("TeltoBoxTest"));
        QFile::remove(DeviceStore().filePath());
        qInfo("password backend: %s", qPrintable(SecretBox::backend()));
    }

    void roundTrip()
    {
        const QString key = QStringLiteral("test-%1").arg(QCoreApplication::applicationPid());
        const QString stored = SecretBox::protect(key, QStringLiteral("pa$$ word ї"), QStringLiteral("test router"));
        QVERIFY(!stored.contains(QLatin1String("pa$$")));
        QCOMPARE(SecretBox::unprotect(stored), QStringLiteral("pa$$ word ї"));
        if (SecretBox::backend() == QLatin1String("Secret Service")) {
            QCOMPARE(stored, QStringLiteral("secret:") + key);
            SecretBox::forget(key);
            QCOMPARE(SecretBox::unprotect(stored), QString());
        } else if (SecretBox::backend() == QLatin1String("DPAPI")) {
            QVERIFY(stored.startsWith(QLatin1String("dpapi:")));
        } else {
            QVERIFY(stored.startsWith(QLatin1String("b64:")));
        }
        QCOMPARE(SecretBox::unprotect(QStringLiteral("b64:") + QString::fromLatin1(QByteArray("old").toBase64())),
                 QStringLiteral("old"));
        QCOMPARE(SecretBox::protect(key, QString()), QString());
    }

    void addressBook()
    {
        DeviceStore store;
        DeviceEntry a;
        a.address = QStringLiteral("192.0.2.1");
        a.name = QStringLiteral("Office");
        a.password = QStringLiteral("s3cret");
        const QString id = store.upsert(a);
        DeviceEntry b;
        b.address = QStringLiteral("192.0.2.2");
        b.password = QStringLiteral("other");
        b.keepPassword = false;
        store.upsert(b);
        QVERIFY(store.save());

        QFile f(store.filePath());
        QVERIFY(f.open(QIODevice::ReadOnly));
        const QByteArray json = f.readAll();
        f.close();
        QVERIFY2(!json.contains("s3cret") && !json.contains("other"), json.constData());

        DeviceStore again;
        again.load();
        QCOMPARE(again.devices().size(), 2);
        QCOMPARE(again.findByAddress(QStringLiteral("192.0.2.1"))->password, QStringLiteral("s3cret"));
        QVERIFY(again.findByAddress(QStringLiteral("192.0.2.2"))->password.isEmpty());

        // Removing the router removes its keyring entry as well.
        again.remove(id);
        QVERIFY(again.save());
        if (SecretBox::backend() == QLatin1String("Secret Service"))
            QCOMPARE(SecretBox::unprotect(QStringLiteral("secret:") + id), QString());
    }

    void noKeyringFallsBack()
    {
#ifdef Q_OS_WIN
        QSKIP("DPAPI is always there on Windows");
#else
        qputenv("TELTOBOX_NO_KEYRING", "1");
        const QString stored = SecretBox::protect(QStringLiteral("k"), QStringLiteral("pw"));
        qunsetenv("TELTOBOX_NO_KEYRING");
        QVERIFY(stored.startsWith(QLatin1String("b64:")));
        QCOMPARE(SecretBox::unprotect(stored), QStringLiteral("pw"));
#endif
    }

    void cleanupTestCase()
    {
        QFile::remove(DeviceStore().filePath());
    }
};

QTEST_GUILESS_MAIN(SecretsTest)
#include "tst_secrets.moc"
