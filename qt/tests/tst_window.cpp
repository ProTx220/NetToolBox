// One window, like WinBox: the router list and connected routers share the main window.
// Needs rutos-mock on 127.0.0.1:8080 (skipped otherwise).
#include "core/DeviceStore.h"
#include "ui/DeviceWindow.h"
#include "ui/LauncherWindow.h"
#include "ui/Theme.h"

#include <QApplication>
#include <QMenu>
#include <QSettings>
#include <QStackedWidget>
#include <QStandardPaths>
#include <QTabBar>
#include <QTcpSocket>
#include <QTemporaryDir>
#include <QToolButton>
#include <QtTest>

class WindowTest : public QObject
{
    Q_OBJECT
    QTemporaryDir m_dir;

    static bool mockRunning()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        const bool up = probe.waitForConnected(500);
        probe.abort();
        return up;
    }

    static int visibleWindows()
    {
        int n = 0;
        for (QWidget *w : QApplication::topLevelWidgets())
            if (w->isVisible() && w->isWindow() && !qobject_cast<QMenu *>(w) && w->width() > 100)
                ++n;
        return n;
    }

    static QToolButton *button(QWidget *root, const QString &text)
    {
        for (QToolButton *b : root->findChildren<QToolButton *>())
            if (b->isVisible() && b->text().contains(text))
                return b;
        return nullptr;
    }

private slots:
    void initTestCase()
    {
        // Own address book and settings: never touch the user's.
        QStandardPaths::setTestModeEnabled(true);
        QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, m_dir.path());
        QCoreApplication::setOrganizationName(QStringLiteral("TeltoBoxTest"));
        QCoreApplication::setApplicationName(QStringLiteral("TeltoBoxTest"));
        Theme::apply(*qApp, Theme::Mode::Dark);
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
    }

    void connectOpensInSameWindow()
    {
        LauncherWindow w;
        w.show();
        QVERIFY(QTest::qWaitForWindowExposed(&w));
        QCOMPARE(w.currentSession(), nullptr);

        w.quickConnect(QStringLiteral("127.0.0.1:8080"), QStringLiteral("admin"), QStringLiteral("admin01"), false);
        QTRY_VERIFY_WITH_TIMEOUT(w.currentSession(), 10000);
        DeviceWindow *s = w.currentSession();
        QVERIFY(!s->isWindow());
        QCOMPARE(s->window(), &w);
        QCOMPARE(visibleWindows(), 1);
        // The window title follows the router on screen.
        QTRY_VERIFY_WITH_TIMEOUT(w.windowTitle() != QLatin1String("TeltoBox"), 5000);
        QCOMPARE(w.windowTitle(), s->windowTitle());
        w.close();
    }

    void routersButtonKeepsSessionOpen()
    {
        LauncherWindow w;
        w.show();
        QVERIFY(QTest::qWaitForWindowExposed(&w));
        w.quickConnect(QStringLiteral("127.0.0.1:8080"), QStringLiteral("admin"), QStringLiteral("admin01"), false);
        QTRY_VERIFY_WITH_TIMEOUT(w.currentSession(), 10000);
        DeviceWindow *s = w.currentSession();

        QToolButton *routers = button(s, QStringLiteral("Routers"));
        QVERIFY(routers);
        routers->click();
        QCOMPARE(w.currentSession(), nullptr);
        QCOMPARE(w.windowTitle(), QStringLiteral("TeltoBox"));
        QCOMPARE(w.sessions().size(), 1);

        // The home screen lists it under "Connected"; that button goes back without a new login.
        // (new buttons in a visible layout are shown on the next event loop pass)
        QToolButton *back = nullptr;
        QTRY_VERIFY((back = button(&w, QStringLiteral("127.0.0.1:8080"))));
        if (const QString dir = qEnvironmentVariable("TELTOBOX_TEST_GRAB"); !dir.isEmpty())
            w.grab().save(dir + QStringLiteral("/window-home-connected.png"));
        back->click();
        QCOMPARE(w.currentSession(), s);

        // Connecting to the same router again reuses the open session.
        emit s->homeRequested();
        w.quickConnect(QStringLiteral("127.0.0.1:8080"), QStringLiteral("admin"), QStringLiteral("admin01"), false);
        QCOMPARE(w.currentSession(), s);
        QCOMPARE(w.sessions().size(), 1);
        w.close();
    }

    void disconnectReturnsHome()
    {
        LauncherWindow w;
        w.show();
        QVERIFY(QTest::qWaitForWindowExposed(&w));
        w.quickConnect(QStringLiteral("127.0.0.1:8080"), QStringLiteral("admin"), QStringLiteral("admin01"), false);
        QTRY_VERIFY_WITH_TIMEOUT(w.currentSession(), 10000);
        QPointer<DeviceWindow> s = w.currentSession();

        QToolButton *disc = button(s, QStringLiteral("Disconnect"));
        QVERIFY(disc);
        disc->click();
        QTRY_VERIFY(!s);
        QCOMPARE(w.currentSession(), nullptr);
        QVERIFY(w.sessions().isEmpty());
        QVERIFY(w.isVisible());
        QCOMPARE(w.windowTitle(), QStringLiteral("TeltoBox"));
        QVERIFY(!button(&w, QStringLiteral("127.0.0.1:8080")));
        w.close();
    }

    // Screenshots for the README, in this test's own profile (never the user's address book).
    // TELTOBOX_README_SHOTS=<dir>, with QT_QPA_PLATFORM=windows for real fonts. The mock answers on
    // every 127.x address, so three demo routers are online; 192.0.2.10 (TEST-NET) stays offline.
    void readmeScreenshots()
    {
        const QString dir = qEnvironmentVariable("TELTOBOX_README_SHOTS");
        if (dir.isEmpty())
            QSKIP("set TELTOBOX_README_SHOTS=<dir> to make the README screenshots");
        auto demo = [](const QString &name, const QString &address, const QString &group) {
            DeviceEntry e;
            e.name = name;
            e.address = address;
            e.group = group;
            e.https = false;
            e.password = QStringLiteral("admin01");
            return e;
        };
        {
            DeviceStore store;
            for (const DeviceEntry &d : store.devices())
                store.remove(d.id);
            store.upsert(demo(QStringLiteral("Head office"), QStringLiteral("127.0.0.1:8080"), QStringLiteral("Office")));
            store.upsert(demo(QStringLiteral("Warehouse"), QStringLiteral("127.0.0.2:8080"), QStringLiteral("Logistics")));
            store.upsert(demo(QStringLiteral("Van 12"), QStringLiteral("127.0.0.3:8080"), QStringLiteral("Vans")));
            store.upsert(demo(QStringLiteral("Pump station"), QStringLiteral("192.0.2.10"), QStringLiteral("Field")));
            QVERIFY(store.save());
        }
        auto shot = [&](QWidget *w, const QString &name) { QVERIFY(w->grab().save(dir + u'/' + name)); };

        LauncherWindow w;
        w.resize(1240, 780);
        w.show();
        QVERIFY(QTest::qWaitForWindowExposed(&w));
        QTest::qWait(4000); // reachability dots and latency
        shot(&w, QStringLiteral("home.png"));

        if (auto *tabs = w.findChild<QTabBar *>(); tabs && tabs->count() > 2) {
            tabs->setCurrentIndex(2); // Fleet
            QTest::qWait(8000);
            shot(&w, QStringLiteral("fleet.png"));
            tabs->setCurrentIndex(0);
        }

        w.quickConnect(QStringLiteral("127.0.0.1:8080"), QStringLiteral("admin"), QStringLiteral("admin01"), false);
        QTRY_VERIFY_WITH_TIMEOUT(w.currentSession(), 10000);
        DeviceWindow *s = w.currentSession();
        s->openPage(QStringLiteral("mobile"));
        QTest::qWait(45000); // some signal history on the graph
        shot(&w, QStringLiteral("mobile.png"));
        s->openPage(QStringLiteral("overview"));
        QTest::qWait(2000);
        shot(&w, QStringLiteral("overview.png"));
        s->openPage(QStringLiteral("settings:Network/Firewall/Port Forwards"));
        QTest::qWait(8000); // first time: the API spec is downloaded from Teltonika
        shot(&w, QStringLiteral("settings.png"));
        if (QToolButton *floating = button(s, QStringLiteral("Floating windows"))) {
            floating->click();
            QTest::qWait(2000);
            shot(&w, QStringLiteral("floating.png"));
            floating->click(); // back to tabs: the mode is remembered
        }
        w.close();

        DeviceStore store;
        for (const DeviceEntry &d : store.devices())
            store.remove(d.id);
        store.save();
    }
};

QTEST_MAIN(WindowTest)
#include "tst_window.moc"
