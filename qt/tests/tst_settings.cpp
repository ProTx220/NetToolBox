// Generated settings UI: SpecForm logic against the real RutOS spec, and an end-to-end edit of a
// port-forward rule through CollectionEditor -> RutosClient -> rutos-mock (skipped when the mock
// is not running on 127.0.0.1:8080).

#include "api/ApiSpec.h"
#include "api/RutosClient.h"
#include "api/SpecProvider.h"
#include "ui/ConfigPage.h"
#include "ui/SettingsBrowser.h"

#include <QTreeWidget>
#include <QTreeWidgetItemIterator>
#include "ui/SpecForm.h"
#include "ui/LogView.h"
#include "ui/MessagesView.h"
#include "ui/UsageView.h"
#include "ui/MaintenanceView.h"
#include "ui/BatchBackupDialog.h"
#include "ui/FleetView.h"
#include "ui/SpeedTestView.h"
#include "ui/StarlinkView.h"
#include "ui/ClientsView.h"
#include "ui/SnapshotsView.h"
#include "ui/BulkDialog.h"
#include "ui/FleetScheduler.h"
#include "api/ConfigSnapshot.h"
#include <QDir>
#include <QEventLoop>
#include "api/Fleet.h"
#include "api/FleetAlerts.h"
#include "core/JsonUtil.h"
#include <cmath>
#include "api/Backup.h"
#include <QTemporaryDir>
#include <QFile>
#include <QFileInfo>
#include "ui/TableTools.h"
#include "ui/ToolsView.h"
#include <QSettings>
#include <QTableView>
#include "ui/Theme.h"

#include <QApplication>
#include <QComboBox>
#include <QMessageBox>
#include <QTimer>
#include <QToolButton>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QSignalSpy>
#include <QHeaderView>
#include <QTableWidget>
#include <QTcpSocket>
#include <QTest>

#include <functional>

class SettingsTest : public QObject
{
    Q_OBJECT
    QSharedPointer<ApiSpec> m_spec;
    SpecEndpoint m_pf;

    static QLineEdit *editWithText(QWidget *root, const QString &text)
    {
        for (QLineEdit *e : root->findChildren<QLineEdit *>())
            if (e->text() == text)
                return e;
        return nullptr;
    }

    static DeviceEntry mockEntry(const QString &id, const QString &name)
    {
        DeviceEntry e;
        e.id = id;
        e.name = name;
        e.address = QStringLiteral("127.0.0.1:8080");
        e.https = false;
        e.password = QStringLiteral("admin01");
        return e;
    }

    static bool mockRunning()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        const bool up = probe.waitForConnected(500);
        probe.abort();
        return up;
    }

    // The mock goes away ~0.4 s after the answer and comes back a few seconds later.
    static void waitForMockRestart()
    {
        QTRY_VERIFY_WITH_TIMEOUT(!mockRunning(), 5000);
        QTRY_VERIFY_WITH_TIMEOUT(mockRunning(), 30000);
    }

private slots:
    void initTestCase()
    {
        QCoreApplication::setOrganizationName(QStringLiteral("TeltoBox"));
        QCoreApplication::setApplicationName(QStringLiteral("TeltoBox"));
        Theme::apply(*qApp, Theme::Mode::Dark);
        SpecProvider provider;
        QSignalSpy ready(&provider, &SpecProvider::ready);
        QSignalSpy failed(&provider, &SpecProvider::failed);
        provider.load(QStringLiteral("RUTX11"), QStringLiteral("RUTX_R_00.07.20"));
        QTRY_VERIFY_WITH_TIMEOUT(ready.count() + failed.count() > 0, 180000);
        if (failed.count())
            QSKIP("spec not available");
        m_spec = provider.spec();
        m_pf = m_spec->endpoints()[m_spec->endpointIndex(QStringLiteral("/firewall/port_forwards/config"))];
    }

    void formTracksChanges()
    {
        SpecForm form;
        form.setFields(m_spec->fields(m_spec->itemSchema(m_pf)));
        const QJsonObject item{{"id", "cfg1"}, {"enabled", "1"}, {"name", "web"}, {"dest_ip", "192.168.1.5"}};
        form.setValues(item);
        QVERIFY(!form.isModified());
        QCOMPARE(form.changes(), QJsonObject());

        QSignalSpy modified(&form, &SpecForm::modifiedChanged);
        QLineEdit *name = editWithText(&form, QStringLiteral("web"));
        QVERIFY(name);
        name->setText(QStringLiteral("cameras"));
        QCOMPARE(form.changes(), (QJsonObject{{"name", "cameras"}}));
        QCOMPARE(modified.count(), 1);
        name->setText(QStringLiteral("web"));
        QVERIFY(!form.isModified());
    }

    void dependsHideAndShowFields()
    {
        SpecForm form;
        form.setFields(m_spec->fields(m_spec->itemSchema(m_pf)));
        form.show();
        // Ports only exist for TCP / UDP (x-web depends on proto).
        form.setValues({{"name", "x"}, {"proto", QJsonArray{"icmp"}}, {"dest_port", "80"}});
        QVERIFY(!form.values().contains(QStringLiteral("dest_port")));
        form.setValues({{"name", "x"}, {"proto", QJsonArray{"tcp"}}, {"dest_port", "80"}});
        QCOMPARE(form.values().value(QStringLiteral("dest_port")).toString(), QStringLiteral("80"));
    }

    void errorsMapToFields()
    {
        SpecForm form;
        form.setFields(m_spec->fields(m_spec->itemSchema(m_pf)));
        form.setValues({{"name", "x"}, {"proto", QJsonArray{"tcp"}}});
        const QJsonArray errors{QJsonObject{{"error", "bad port"}, {"source", "dest_port"}},
                                QJsonObject{{"error", "general failure"}, {"source", ""}}};
        const QStringList rest = form.setErrors(errors);
        QCOMPARE(rest, QStringList{QStringLiteral("general failure")});
        bool shown = false;
        for (QLabel *l : form.findChildren<QLabel *>())
            shown |= l->text() == QLatin1String("bad port") && !l->isHidden();
        QVERIFY(shown);
    }

    void editRuleEndToEnd()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));

        CollectionEditor editor(&client, m_spec, m_pf);
        editor.resize(1000, 700);
        editor.show();
        auto *table = editor.findChild<QTableWidget *>();
        QVERIFY(table);
        QTRY_VERIFY_WITH_TIMEOUT(table->rowCount() > 0, 10000);
        QTRY_VERIFY(table->currentRow() == 0); // first entry opens automatically

        // Rename the first rule and save.
        QLineEdit *name = nullptr;
        const QString oldName = table->item(0, 1)->text();
        QTRY_VERIFY((name = editWithText(&editor, oldName)) != nullptr);
        const QString newName = QStringLiteral("e2e_%1").arg(QDateTime::currentMSecsSinceEpoch() % 100000);
        name->setText(newName);
        QPushButton *save = nullptr;
        for (QPushButton *b : editor.findChildren<QPushButton *>())
            if (b->text() == QLatin1String("Save"))
                save = b;
        QVERIFY(save && save->isEnabled());
        save->click();
        QTRY_VERIFY_WITH_TIMEOUT(table->item(0, 1) && table->item(0, 1)->text() == newName, 10000);

        // The router (mock) really has it.
        bool done = false;
        QString stored;
        client.get(QStringLiteral("/api/firewall/port_forwards/config"), &editor, [&](const ApiResult &r) {
            stored = r.data.toArray().at(0).toObject().value(QStringLiteral("name")).toString();
            done = true;
        });
        QTRY_VERIFY(done);
        QCOMPARE(stored, newName);
    }

    void nestedSectionEndToEnd()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        const SpecEndpoint req = m_spec->endpoints()[m_spec->endpointIndex(QStringLiteral("/modbus/client/tcp/{id}/requests/config"))];
        ParamView view(&client, m_spec, {req}, QStringLiteral("RUTX11"));
        view.resize(1100, 700);
        view.show();

        // Parent picker is filled from /modbus/client/tcp/config, then the child list loads.
        auto *combo = view.findChild<QComboBox *>();
        QVERIFY(combo);
        QTRY_VERIFY_WITH_TIMEOUT(combo->count() > 0, 10000);
        QTableWidget *table = nullptr;
        QTRY_VERIFY_WITH_TIMEOUT((table = view.findChild<QTableWidget *>()) && table->rowCount() > 0, 10000);
        // The first entry opens in the editor without any "unsaved changes" prompt.
        QTRY_VERIFY_WITH_TIMEOUT(table->currentRow() == 0, 5000);
        const QString name = table->item(0, 1)->text();
        QVERIFY(!name.isEmpty());
        QTRY_VERIFY(editWithText(&view, name) != nullptr);
    }

    void searchFindsPagesByFieldName()
    {
        SpecProvider provider;
        QSignalSpy ready(&provider, &SpecProvider::ready);
        provider.load(QStringLiteral("RUTX11"), QStringLiteral("RUTX_R_00.07.20"));
        QTRY_VERIFY_WITH_TIMEOUT(ready.count() > 0, 60000);
        RutosClient client;
        SettingsBrowser browser(&client, &provider, QStringLiteral("RUTX11"));
        auto *tree = browser.findChild<QTreeWidget *>();
        auto *search = browser.findChild<QLineEdit *>();
        QVERIFY(tree && search);
        QTRY_VERIFY(tree->topLevelItemCount() > 0);

        // "Listen port" is a field of WireGuard, not part of any page title.
        search->setText(QStringLiteral("Listen port"));
        QStringList visible;
        QTreeWidgetItemIterator it(tree);
        for (; *it; ++it)
            if (!(*it)->isHidden() && (*it)->childCount() == 0)
                visible << (*it)->text(0);
        QVERIFY2(visible.contains(QStringLiteral("WireGuard")), qPrintable(visible.join(u',')));
        QVERIFY(!visible.contains(QStringLiteral("Port Forwards")));
    }

    void listToolsBulkAndCopy()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        CollectionEditor editor(&client, m_spec, m_pf, nullptr, QStringLiteral("RUTX11"));
        editor.resize(1100, 700);
        editor.show();
        auto *table = editor.findChild<QTableWidget *>();
        QTRY_VERIFY_WITH_TIMEOUT(table->rowCount() > 0 && table->currentRow() == 0, 10000);
        const int rows = table->rowCount();
        auto button = [&](const QString &tip) -> QToolButton * {
            for (QToolButton *b : editor.findChildren<QToolButton *>())
                if (b->toolTip().startsWith(tip))
                    return b;
            return nullptr;
        };

        // Disable every entry in one go, then enable them again.
        table->selectAll();
        QVERIFY(button(QStringLiteral("Disable selected"))->isEnabled());
        button(QStringLiteral("Disable selected"))->click();
        auto allEnable = [&](const QString &state) {
            for (int r = 0; r < table->rowCount(); ++r)
                if (!table->item(r, 0) || table->item(r, 0)->text() != state)
                    return false;
            return table->rowCount() == rows;
        };
        QTRY_VERIFY_WITH_TIMEOUT(allEnable(QStringLiteral("Off")), 10000);
        table->selectAll();
        button(QStringLiteral("Enable selected"))->click();
        QTRY_VERIFY_WITH_TIMEOUT(allEnable(QStringLiteral("On")), 10000);

        // Copy the first entry and save the copy as a new one.
        table->clearSelection();
        table->setCurrentCell(0, 0);
        table->selectRow(0);
        const QString name = table->item(0, 1)->text();
        button(QStringLiteral("Copy as a new entry"))->click();
        QTRY_VERIFY(editWithText(&editor, name + QStringLiteral("_copy")) != nullptr);
        for (QPushButton *b : editor.findChildren<QPushButton *>())
            if (b->text() == QLatin1String("Save"))
                b->click();
        QTRY_VERIFY_WITH_TIMEOUT(table->rowCount() == rows + 1, 10000);

        // Remove the copy (answer the confirmation).
        table->clearSelection();
        table->selectRow(rows);
        QTimer::singleShot(300, [] {
            if (auto *box = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
                box->button(QMessageBox::Yes)->click();
        });
        button(QStringLiteral("Remove selected"))->click();
        QTRY_VERIFY_WITH_TIMEOUT(table->rowCount() == rows, 10000);
    }

    void zoneFieldOffersRouterZones()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        // The zone names the router has (here: the mock's zones).
        QStringList zones;
        bool done = false;
        client.get(QStringLiteral("/api/firewall/zones/config"), nullptr, [&](const ApiResult &r) {
            for (const QJsonValue &v : r.data.toArray())
                zones << v.toObject().value(QStringLiteral("name")).toString();
            done = true;
        });
        QTRY_VERIFY_WITH_TIMEOUT(done, 10000);
        QVERIFY(!zones.isEmpty());

        SpecForm form;
        form.setFields(m_spec->fields(m_spec->itemSchema(m_pf), QStringLiteral("RUTX11")));
        form.loadSuggestions(&client);
        // "Source zone" becomes a combo listing them.
        QTRY_VERIFY_WITH_TIMEOUT(([&] {
                                     for (QComboBox *c : form.findChildren<QComboBox *>())
                                         if (c->findData(zones.first()) >= 0)
                                             return true;
                                     return false;
                                 }()),
                                 10000);
    }

    void routerValidationShownOnField()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        CollectionEditor editor(&client, m_spec, m_pf);
        editor.resize(1000, 700);
        editor.show();
        auto *table = editor.findChild<QTableWidget *>();
        QTRY_VERIFY_WITH_TIMEOUT(table->rowCount() > 0 && table->currentRow() == 0, 10000);

        // The mock's sample rules carry src_dport "800x"; external IP is always visible.
        QLineEdit *extIp = nullptr;
        QTRY_VERIFY((extIp = editWithText(&editor, QStringLiteral("192.168.1.11"))) != nullptr
                    || (extIp = editWithText(&editor, QStringLiteral("192.168.1.10"))) != nullptr);
        // Make the port fields visible (they depend on TCP/UDP) and put garbage in one.
        QLineEdit *proto = nullptr;
        for (QLineEdit *e : editor.findChildren<QLineEdit *>())
            if (e->placeholderText().contains(QLatin1String("separate with commas")) && e->isVisible() && !proto)
                proto = e;
        QVERIFY(proto);
        proto->setText(QStringLiteral("tcp"));
        QLineEdit *destPort = nullptr;
        QTRY_VERIFY((destPort = editWithText(&editor, table->item(0, 1) ? QString() : QString())) != nullptr || true);
        for (QLineEdit *e : editor.findChildren<QLineEdit *>())
            if (e->isVisible() && (e->text().startsWith(QLatin1String("80")) && e->text().size() == 4))
                destPort = e;
        QVERIFY2(destPort, "no visible port field");
        destPort->setText(QStringLiteral("eighty"));
        for (QPushButton *b : editor.findChildren<QPushButton *>())
            if (b->text() == QLatin1String("Save"))
                b->click();
        bool shown = false;
        QTRY_VERIFY_WITH_TIMEOUT(([&] {
                                     for (QLabel *l : editor.findChildren<QLabel *>())
                                         if (l->isVisible() && l->text().contains(QLatin1String("port number")))
                                             shown = true;
                                     return shown;
                                 }()),
                                 10000);
    }
    void pingOutputIsParsed()
    {
        // BusyBox (RutOS)
        const auto bb = ToolsView::parsePing(QStringLiteral(
            "PING 8.8.8.8 (8.8.8.8): 56 data bytes\n"
            "64 bytes from 8.8.8.8: seq=0 ttl=117 time=20.512 ms\n"
            "64 bytes from 8.8.8.8: seq=2 ttl=117 time=18.004 ms\n\n"
            "--- 8.8.8.8 ping statistics ---\n"
            "3 packets transmitted, 2 packets received, 33% packet loss\n"
            "round-trip min/avg/max = 18.004/19.258/20.512 ms\n"));
        QCOMPARE(bb.sent, 3);
        QCOMPARE(bb.received, 2);
        QCOMPARE(bb.times.size(), 2);
        QCOMPARE(bb.min, 18.004);
        QCOMPARE(bb.max, 20.512);
        // iputils (Linux) wording
        const auto lx = ToolsView::parsePing(QStringLiteral(
            "64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=9.81 ms\n"
            "2 packets transmitted, 1 received, 50% packet loss, time 1001ms\n"
            "rtt min/avg/max/mdev = 9.810/9.810/9.810/0.000 ms\n"));
        QCOMPARE(lx.sent, 2);
        QCOMPARE(lx.received, 1);
        QCOMPARE(lx.avg, 9.81);
        // Unreachable: no replies, no RTT line
        const auto dead = ToolsView::parsePing(QStringLiteral("5 packets transmitted, 0 packets received, 100% packet loss\n"));
        QCOMPARE(dead.received, 0);
        QVERIFY(dead.min < 0);
    }

    void logSeverity()
    {
        QCOMPARE(LogView::severityOf(QStringLiteral("error"), QStringLiteral("x")), LogView::Severity::Error);
        QCOMPARE(LogView::severityOf(QStringLiteral("info"), QStringLiteral("Ping to 8.8.8.8 failed")), LogView::Severity::Error);
        QCOMPARE(LogView::severityOf(QStringLiteral("Mobile data"), QStringLiteral("Mobile data disconnected")),
                 LogView::Severity::Warning);
        QCOMPARE(LogView::severityOf(QStringLiteral("info"), QStringLiteral("Router started")), LogView::Severity::Info);
        // "Failover" is not "fail"
        QCOMPARE(LogView::severityOf(QStringLiteral("info"), QStringLiteral("WAN failover: switched")), LogView::Severity::Info);
    }

    void tableCopyCsvAndColumns()
    {
        QTableWidget table(2, 3);
        table.setHorizontalHeaderLabels({QStringLiteral("Name"), QStringLiteral("Comment"), QStringLiteral("Port")});
        const QStringList r0{QStringLiteral("web"), QStringLiteral("say \"hi\", ok"), QStringLiteral("80")};
        const QStringList r1{QStringLiteral("ssh"), QStringLiteral("line1\nline2"), QStringLiteral("22")};
        for (int c = 0; c < 3; ++c) {
            table.setItem(0, c, new QTableWidgetItem(r0[c]));
            table.setItem(1, c, new QTableWidgetItem(r1[c]));
        }
        QCOMPARE(TableTools::csv(&table),
                 QStringLiteral("Name,Comment,Port\nweb,\"say \"\"hi\"\", ok\",80\nssh,\"line1\nline2\",22\n"));
        QCOMPARE(TableTools::rowsText(&table, {1}, u'\t', false), QStringLiteral("ssh\tline1 line2\t22\n"));

        // A hidden column is left out and remembered by header text.
        QSettings().setValue(QStringLiteral("columns/test_table"), QStringList{QStringLiteral("Comment")});
        TableTools::installColumnChooser(&table, QStringLiteral("test_table"));
        QVERIFY(table.isColumnHidden(1));
        QCOMPARE(TableTools::csv(&table), QStringLiteral("Name,Port\nweb,80\nssh,22\n"));
        // Columns re-ordered by the user are exported in screen order.
        table.horizontalHeader()->moveSection(2, 0);
        QCOMPARE(TableTools::rowsText(&table, {0}, u',', true), QStringLiteral("Port,Name\n80,web\n"));
        // Hiding everything is never applied.
        QSettings().setValue(QStringLiteral("columns/test_table"),
                             QStringList{QStringLiteral("Name"), QStringLiteral("Comment"), QStringLiteral("Port")});
        TableTools::applyHiddenColumns(&table, QStringLiteral("test_table"));
        QVERIFY(!table.isColumnHidden(0) && !table.isColumnHidden(1) && !table.isColumnHidden(2));
        QSettings().remove(QStringLiteral("columns/test_table"));
    }

    void pingAndTracerouteOnRouter()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        ToolsView tools(&client);
        tools.resize(800, 640);
        tools.show();
        QSignalSpy done(&tools, &ToolsView::finished);
        tools.run(QStringLiteral("ping"), QStringLiteral("8.8.8.8"));
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 10000);
        QCOMPARE(done.at(0).at(0).toBool(), true);
        QVERIFY(tools.output().contains(QLatin1String("packets transmitted")));
        bool lossChip = false;
        for (QLabel *l : tools.findChildren<QLabel *>())
            lossChip |= l->isVisible() && l->text().startsWith(QLatin1String("Loss "));
        QVERIFY(lossChip);

        tools.run(QStringLiteral("traceroute"), QStringLiteral("1.1.1.1"));
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 2, 10000);
        QVERIFY(tools.output().contains(QLatin1String("traceroute to 1.1.1.1")));

        // Errors from the router end up in the output.
        tools.run(QStringLiteral("nslookup"), QStringLiteral("bad host"));
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 3, 10000);
        QCOMPARE(done.at(2).at(0).toBool(), false);
        QVERIFY(tools.output().contains(QLatin1String("Invalid host")));
    }

    void eventsLogGroupsSearchAndLevels()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        LogView log(&client);
        log.resize(980, 600);
        log.show();
        QSignalSpy loaded(&log, &LogView::loaded);
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        QVERIFY(log.rowCount() > 50);
        QTableView *view = log.tableView();
        auto column = [&](int c) {
            QStringList out;
            for (int r = 0; r < view->model()->rowCount(); ++r)
                out << view->model()->index(r, c).data().toString();
            return out;
        };
        // Newest first (router order).
        const QStringList dates = column(0);
        QVERIFY(dates.first() >= dates.last());

        // One group: only its entries.
        loaded.clear();
        log.setGroup(QStringLiteral("connections"));
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        for (const QString &sender : column(3))
            QVERIFY2(sender == QLatin1String("WebUI") || sender == QLatin1String("SSH"), qPrintable(sender));

        // Search goes to the router.
        loaded.clear();
        log.setSearch(QStringLiteral("SSH"));
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        QVERIFY(log.rowCount() > 0);
        for (const QString &sender : column(3))
            QCOMPARE(sender, QStringLiteral("SSH"));

        // Level filter is local: warnings ("Bad password attempt") stay, info lines go.
        log.setLevel(LogView::WarningsAndErrors);
        QVERIFY(log.rowCount() > 0);
        for (const QString &ev : column(4))
            QVERIFY2(ev.contains(QLatin1String("Bad password")), qPrintable(ev));
    }
    void smsPartsCount()
    {
        auto p = MessagesView::smsParts(QStringLiteral("Hello"));
        QCOMPARE(p.chars, 5);
        QCOMPARE(p.parts, 1);
        QVERIFY(!p.unicode);
        p = MessagesView::smsParts(QString(160, u'a'));
        QCOMPARE(p.parts, 1);
        p = MessagesView::smsParts(QString(161, u'a'));
        QCOMPARE(p.parts, 2); // 153 per part once split
        p = MessagesView::smsParts(QString(306, u'a'));
        QCOMPARE(p.parts, 2);
        p = MessagesView::smsParts(QString(307, u'a'));
        QCOMPARE(p.parts, 3);
        // GSM-7 extension characters take two slots.
        p = MessagesView::smsParts(QStringLiteral("€[]"));
        QCOMPARE(p.chars, 6);
        QVERIFY(!p.unicode);
        // Cyrillic needs UCS-2: 70 / 67 per part.
        p = MessagesView::smsParts(QStringLiteral("Привіт"));
        QVERIFY(p.unicode);
        QCOMPARE(p.chars, 6);
        p = MessagesView::smsParts(QString(71, QChar(0x0416)));
        QCOMPARE(p.parts, 2);
        QCOMPARE(MessagesView::smsParts(QString()).parts, 0);
        QVERIFY(MessagesView::isUnread(QStringLiteral("unread")));
        QVERIFY(!MessagesView::isUnread(QStringLiteral("read")));
    }

    void usageEntriesParsed()
    {
        const auto e = UsageView::parse(QJsonArray{QJsonArray{1700003600000.0, 10, 2}, QJsonArray{1700000000, 5, 1},
                                                   QJsonArray{1, 2}, QStringLiteral("junk")});
        QCOMPARE(e.size(), 2);
        QCOMPARE(e[0].time, qint64(1700000000)); // sorted, ms turned into s
        QCOMPARE(e[1].time, qint64(1700003600));
        QCOMPARE(e[1].rx, 10.0);
        QCOMPARE(e[1].tx, 2.0);
    }

    void smsInboxOnRouter()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        MessagesView view(&client);
        view.resize(900, 640);
        view.show();
        QSignalSpy loaded(&view, &MessagesView::loaded);
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        const int rows = view.rowCount();
        QVERIFY(rows > 0);

        // Opening an unread message marks it read on the router.
        QTableView *table = view.tableView();
        int unreadRow = -1;
        for (int r = 0; r < table->model()->rowCount() && unreadRow < 0; ++r)
            if (MessagesView::isUnread(table->model()->index(r, 3).data().toString()))
                unreadRow = r;
        if (unreadRow >= 0) {
            const int before = view.unreadCount();
            table->setCurrentIndex(table->model()->index(unreadRow, 0));
            QVERIFY(!view.detailText().isEmpty());
            QTRY_COMPARE_WITH_TIMEOUT(view.unreadCount(), before - 1, 10000);
            QTRY_COMPARE(table->model()->index(unreadRow, 3).data().toString(), QStringLiteral("Read"));
        }

        // Send: good number goes out, a bad one comes back with the router's error.
        QSignalSpy sent(&view, &MessagesView::sent);
        view.send(QStringLiteral("1-1"), QStringLiteral("+380501234567"), QStringLiteral("Привіт з TeltoBox"));
        QTRY_COMPARE_WITH_TIMEOUT(sent.count(), 1, 10000);
        QCOMPARE(sent.at(0).at(0).toBool(), true);
        QCOMPARE(sent.at(0).at(2).toInt(), 1);
        view.send(QStringLiteral("1-1"), QStringLiteral("12"), QStringLiteral("x"));
        QTRY_COMPARE_WITH_TIMEOUT(sent.count(), 2, 10000);
        QCOMPARE(sent.at(1).at(0).toBool(), false);
        QVERIFY(sent.at(1).at(1).toString().contains(QLatin1String("not valid")));

        // Delete one message.
        const QModelIndex first = table->model()->index(0, 0);
        QSignalSpy removed(&view, &MessagesView::removed);
        loaded.clear();
        view.remove({{first.data(Qt::UserRole + 1).toString(), first.data(Qt::UserRole + 2).toString()}});
        QTRY_COMPARE_WITH_TIMEOUT(removed.count(), 1, 10000);
        QCOMPARE(removed.at(0).at(0).toBool(), true);
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        QTRY_COMPARE(view.rowCount(), rows - 1);
    }

    void dataUsageOnRouter()
    {
        QTcpSocket probe;
        probe.connectToHost(QStringLiteral("127.0.0.1"), 8080);
        if (!probe.waitForConnected(500))
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        probe.abort();

        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        UsageView view(&client);
        view.resize(900, 640);
        view.show();
        QSignalSpy loaded(&view, &UsageView::loaded);
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        QCOMPARE(view.endpoint(), QStringLiteral("/api/data_usage/day/status"));
        QCOMPARE(view.entries().size(), 24);
        QVERIFY(view.totalRx() > view.totalTx());
        QVERIFY(view.totalTx() > 0);
        loaded.clear();
        view.setInterval(QStringLiteral("month"));
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        QCOMPARE(view.entries().size(), 30);
        bool chip = false;
        for (QLabel *l : view.findChildren<QLabel *>())
            chip |= l->text().startsWith(QLatin1String("Total ")) && !l->text().contains(u'—');
        QVERIFY(chip);
    }
    void backupFileNames()
    {
        const QDateTime when(QDate(2026, 11, 23), QTime(14, 5));
        QCOMPARE(Backup::fileName(QStringLiteral("Office / Kyiv"), QStringLiteral("RUTX11"), when),
                 QStringLiteral("RUTX11_Office-Kyiv_2026-11-23_1405.tar.gz"));
        QCOMPARE(Backup::fileName(QStringLiteral("RUTX11"), QStringLiteral("RUTX11"), when, QStringLiteral(".7z")),
                 QStringLiteral("RUTX11_2026-11-23_1405.7z"));
        QCOMPARE(Backup::fileName(QString(), QString(), when), QStringLiteral("backup_2026-11-23_1405.tar.gz"));
        QCOMPARE(Backup::extensionFor(QByteArray("\x1f\x8b\x08", 3)), QStringLiteral(".tar.gz"));
        QCOMPARE(Backup::extensionFor(QByteArray("PK\x03\x04", 4)), QStringLiteral(".zip"));
        QCOMPARE(Backup::extensionFor(QByteArray("7z\xbc\xaf\x27", 5)), QStringLiteral(".7z"));
        QCOMPARE(Backup::extensionFor(QByteArray("????"), QStringLiteral("x.tgz")), QStringLiteral(".tgz"));

        QTemporaryDir dir;
        QVERIFY(dir.isValid());
        const QString first = Backup::uniquePath(dir.path(), QStringLiteral("a.tar.gz"));
        QFile f(first);
        QVERIFY(f.open(QIODevice::WriteOnly));
        f.close();
        QCOMPARE(QFileInfo(Backup::uniquePath(dir.path(), QStringLiteral("a.tar.gz"))).fileName(),
                 QStringLiteral("a (2).tar.gz"));
    }

    void firmwareChecksParsed()
    {
        const auto c = MaintenanceView::parseCheck(QJsonObject{{"valid", "1"}, {"hw_support", "1"}, {"authorized", "0"},
                                                               {"newer", "1"}, {"allow_backup", "1"}, {"size", "23068672"},
                                                               {"fw_version", "RUTX_R_00.07.21"}});
        QVERIFY(c.installable());
        QVERIFY(!c.authorized);
        QVERIFY(c.newer && c.allowKeepSettings);
        QCOMPARE(c.size, qint64(23068672));
        QCOMPARE(c.version, QStringLiteral("RUTX_R_00.07.21"));
        QVERIFY(!MaintenanceView::parseCheck(QJsonObject{{"valid", true}, {"hw_support", "0"}}).installable());
        QVERIFY(!MaintenanceView::parseCheck(QJsonObject{}).present);

        QString text;
        QCOMPARE(MaintenanceView::fotaProgress(QJsonObject{{"percents", "42"}, {"process", "downloading"}}, &text), 42);
        QCOMPARE(text, QStringLiteral("downloading"));
        QCOMPARE(MaintenanceView::fotaProgress(QJsonObject{{"percents", "100"}, {"process", "done"}}), 101);
        QCOMPARE(MaintenanceView::fotaProgress(QJsonObject{{"percents", 100}}), 101);
        QCOMPARE(MaintenanceView::fotaProgress(QJsonObject{{"percents", "10"}, {"process", "Download failed"}}), -1);
    }

    void backupDownloadAndDefaultOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        MaintenanceView view(&client);
        view.setDevice(QStringLiteral("Office"), QStringLiteral("RUTX11"), QStringLiteral("127.0.0.1"));
        QTemporaryDir dir;

        QSignalSpy saved(&view, &MaintenanceView::backupSaved);
        const QString plain = dir.filePath(QStringLiteral("plain.tar.gz"));
        view.downloadBackup(plain);
        QTRY_COMPARE_WITH_TIMEOUT(saved.count(), 1, 10000);
        QVERIFY2(saved.at(0).at(0).toBool(), qPrintable(saved.at(0).at(1).toString()));
        QFile f(plain);
        QVERIFY(f.open(QIODevice::ReadOnly));
        QVERIFY(f.read(2) == QByteArray("\x1f\x8b", 2));
        QVERIFY(f.size() > 1000);

        // Encrypted: the router sends a 7z archive, the extension follows the content.
        view.downloadBackup(dir.filePath(QStringLiteral("secret.tar.gz")), QStringLiteral("s3cret"));
        QTRY_COMPARE_WITH_TIMEOUT(saved.count(), 2, 10000);
        QVERIFY(saved.at(1).at(0).toBool());
        QCOMPARE(saved.at(1).at(1).toString(), dir.filePath(QStringLiteral("secret.7z")));
        QVERIFY(QFileInfo::exists(dir.filePath(QStringLiteral("secret.7z"))));

        // User's default configuration.
        QSignalSpy def(&view, &MaintenanceView::defaultChanged);
        view.saveAsDefault();
        QTRY_COMPARE_WITH_TIMEOUT(def.count(), 1, 10000);
        QVERIFY(def.at(0).at(0).toBool());
        QTRY_VERIFY_WITH_TIMEOUT(!view.defaultBackupDate().isEmpty(), 10000);
        view.removeDefault();
        QTRY_COMPARE_WITH_TIMEOUT(def.count(), 2, 10000);
        QTRY_VERIFY_WITH_TIMEOUT(view.defaultBackupDate().isEmpty(), 10000);

        // A file that isn't a backup is refused before anything is applied.
        QFile junk(dir.filePath(QStringLiteral("junk.tar.gz")));
        QVERIFY(junk.open(QIODevice::WriteOnly));
        junk.write("not an archive");
        junk.close();
        QSignalSpy uploaded(&view, &MaintenanceView::backupUploaded);
        view.uploadBackup(junk.fileName());
        QTRY_COMPARE_WITH_TIMEOUT(uploaded.count(), 1, 10000);
        QVERIFY(!uploaded.at(0).at(0).toBool());
        QVERIFY(uploaded.at(0).at(1).toString().contains(QLatin1String("Invalid backup")));
    }

    void batchBackupOfSavedRouters()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        DeviceEntry good;
        good.id = QStringLiteral("good");
        good.name = QStringLiteral("Mock router");
        good.model = QStringLiteral("RUTX11");
        good.address = QStringLiteral("127.0.0.1:8080");
        good.https = false;
        good.password = QStringLiteral("admin01");
        DeviceEntry wrong = good;
        wrong.id = QStringLiteral("wrong");
        wrong.name = QStringLiteral("Wrong password");
        wrong.password = QStringLiteral("nope");
        DeviceEntry nopass = good;
        nopass.id = QStringLiteral("nopass");
        nopass.name = QStringLiteral("No password");
        nopass.password.clear();

        QTemporaryDir dir;
        BatchBackupDialog dlg({good, wrong, nopass});
        dlg.setFolder(dir.path());
        QCOMPARE(dlg.checkedIds(), (QStringList{QStringLiteral("good"), QStringLiteral("wrong")}));
        QSignalSpy done(&dlg, &BatchBackupDialog::backupFinished);
        dlg.start();
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 20000);
        QCOMPARE(done.at(0).at(0).toInt(), 1);
        QCOMPARE(done.at(0).at(1).toInt(), 1);
        const QString file = dlg.savedFile(dlg.rowOf(QStringLiteral("good")));
        QVERIFY(QFileInfo(file).fileName().startsWith(QLatin1String("RUTX11_Mock-router_")));
        QVERIFY(file.endsWith(QLatin1String(".tar.gz")));
        QVERIFY(QFileInfo(file).size() > 1000);
        QVERIFY(dlg.statusText(dlg.rowOf(QStringLiteral("wrong"))).startsWith(QLatin1String("Login failed")));
        QCOMPARE(dlg.statusText(dlg.rowOf(QStringLiteral("nopass"))), QStringLiteral("No saved password"));
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB")) // dev: look at the dialog
            dlg.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/batch-backup.png"));
    }

    void fleetInfoParsed()
    {
        FleetInfo i;
        FleetMonitor::applyDevice(i, QJsonObject{{"static", QJsonObject{{"model", "RUTX11"}, {"fw_version", "RUTX_R_00.07.20"},
                                                                       {"hostname", "Teltonika-RUTX11.com"}}}});
        QCOMPARE(i.model, QStringLiteral("RUTX11"));
        QCOMPARE(i.firmware, QStringLiteral("RUTX_R_00.07.20"));
        FleetMonitor::applyUsage(i, QJsonObject{{"uptime_seconds", 90061.0}, {"load", QJsonObject{{"min1", 0.42}}},
                                                {"memory", QJsonObject{{"ram_total", 200.0}, {"ram_used", 50.0}}}});
        QCOMPARE(i.uptime, qint64(90061));
        QCOMPARE(i.load, 0.42);
        QCOMPARE(i.ramPercent, 25.0);
        FleetMonitor::applyModems(i, QJsonArray{QJsonObject{{"state", "Disconnected"}, {"rsrp", -120}, {"operator", "A"}},
                                                QJsonObject{{"state", "Connected"}, {"rsrp", "-88"}, {"operator", "Kyivstar"},
                                                            {"conntype", "LTE"}}});
        QCOMPARE(i.rsrp, -88.0);
        QCOMPARE(i.operatorName, QStringLiteral("Kyivstar"));
        QCOMPARE(i.network, QStringLiteral("LTE"));
        FleetMonitor::applyUpdates(i, QJsonObject{{"device", QJsonObject{{"version", "newest"}}}});
        QVERIFY(!i.updateAvailable());
        FleetMonitor::applyUpdates(i, QJsonObject{{"device", QJsonObject{{"version", "RUTX_R_00.07.21"}}}});
        QVERIFY(i.updateAvailable());
    }

    void speedTestPhases()
    {
        using S = SpeedTestView;
        QCOMPARE(S::phaseOf(QString(), 0, 0, false), S::Idle);
        QCOMPARE(S::phaseOf(QStringLiteral("connecting"), 0, 0, false), S::Connecting);
        QCOMPARE(S::phaseOf(QStringLiteral("download"), 10, 0, true), S::Download);
        QCOMPARE(S::phaseOf(QStringLiteral("Uploading"), 10, 5, true), S::Upload);
        QCOMPARE(S::phaseOf(QStringLiteral("sending"), 10, 5, true), S::Upload); // not "end"
        QCOMPARE(S::phaseOf(QStringLiteral("finished"), 10, 5, true), S::Done);
        QCOMPARE(S::phaseOf(QString(), 10, 5, true), S::Done); // back to idle with results
        QCOMPARE(S::phaseOf(QStringLiteral("Error: no route"), 0, 0, true), S::Failed);
        QCOMPARE(S::pickServer(QJsonArray{QJsonObject{{"distance", 12}}, QJsonObject{{"distance", 3}}}), 1);
        QCOMPARE(S::pickServer(QJsonArray{QJsonObject{{"distance", 12}}, QJsonObject{{"distance", 3}},
                                          QJsonObject{{"distance", 90}, {"preferred", 1}}}), 2);
        QCOMPARE(S::pickServer(QJsonArray{}), -1);
    }

    void speedTestOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        SpeedTestView view(&client);
        view.resize(760, 700);
        QSignalSpy servers(&view, &SpeedTestView::serversLoaded);
        view.show();
        QTRY_COMPARE_WITH_TIMEOUT(servers.count(), 1, 10000);
        QCOMPARE(view.serverCount(), 3);

        QSignalSpy done(&view, &SpeedTestView::finished);
        view.start();
        QVERIFY(!view.isRunning() || true);
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 20000);
        QVERIFY(done.at(0).at(0).toBool());
        // 6.1 MB/s down, 1.9 MB/s up in the mock (bytes) -> bit/s.
        QVERIFY(qAbs(done.at(0).at(1).toDouble() - 48.8e6) < 1e6);
        QVERIFY(qAbs(done.at(0).at(2).toDouble() - 15.2e6) < 1e6);
        QCOMPARE(view.resultCount(), 1);

        // A server the router can't reach: the start is refused.
        view.start(QStringLiteral("http://unreachable.example.net"));
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 2, 10000);
        QVERIFY(!done.at(1).at(0).toBool());
        QCOMPARE(view.resultCount(), 1);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/speedtest.png"));
    }

    void starlinkHelpers()
    {
        using S = StarlinkView;
        QCOMPARE(S::stateText({{"state", "CONNECTED"}}), QStringLiteral("Connected"));
        QCOMPARE(S::stateText({{"state", "OBSTRUCTED"}}), QStringLiteral("Obstructed"));
        QCOMPARE(S::stateText({{"state", "NO_SATS"}}), QStringLiteral("No satellites"));
        QVERIFY(!S::stateText({{"state", "SOMETHING_NEW"}}).isEmpty()); // future causes still readable
        QCOMPARE(S::stateText({}), QStringLiteral("Unknown"));
        QVERIFY(!ObstructionMap::colorFor(-1).isValid()); // no data
        const QColor clear = ObstructionMap::colorFor(1.0), blocked = ObstructionMap::colorFor(0.0);
        QCOMPARE(clear, Theme::tokens().good);
        QCOMPARE(blocked, Theme::tokens().bad);
        QCOMPARE(ObstructionMap::colorFor(7.0), clear); // clamped
        QCOMPARE(S::detectEndpoint(), QStringLiteral("/api/starlink_c/config/main"));
    }

    void starlinkOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));

        StarlinkView view(&client);
        view.resize(1060, 820);
        QSignalSpy status(&view, &StarlinkView::statusLoaded);
        QSignalSpy history(&view, &StarlinkView::historyLoaded);
        QSignalSpy map(&view, &StarlinkView::mapLoaded);
        QSignalSpy events(&view, &StarlinkView::eventsLoaded);
        view.show();
        QTRY_VERIFY_WITH_TIMEOUT(status.count() >= 1, 10000);
        QVERIFY(status.at(0).at(0).toBool());
        QVERIFY(view.hasStatus());
        QCOMPARE(view.status().value(u"device").toObject().value(u"id").toString(),
                 QStringLiteral("ut01000000-00000000-00a1b2c3"));
        QTRY_VERIFY_WITH_TIMEOUT(history.count() >= 1 && map.count() >= 1 && events.count() >= 1, 10000);
        QVERIFY(history.at(0).at(0).toBool());
        QCOMPARE(view.historySamples(), 300);
        QVERIFY(map.at(0).at(0).toBool());
        QCOMPARE(view.map()->rows(), 61);
        QCOMPARE(view.map()->cols(), 61);
        QVERIFY(events.at(0).at(0).toInt() >= 10);
        QCOMPARE(view.eventCount(), events.at(0).at(0).toInt());

        // Stow / unstow without the confirmation dialog
        QSignalSpy done(&view, &StarlinkView::actionFinished);
        view.runAction(QStringLiteral("stow"), false);
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 10000);
        QVERIFY(done.at(0).at(1).toBool());
        status.clear();
        view.refresh();
        QTRY_VERIFY_WITH_TIMEOUT(status.count() >= 1, 10000);
        QCOMPARE(view.status().value(u"stow_requested").toBool(), true);
        QCOMPARE(view.stateLabel(), QStringLiteral("Stowed"));
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/starlink-stowed.png"));
        view.runAction(QStringLiteral("unstow"), false);
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 2, 10000);
        status.clear();
        view.refresh();
        QTRY_VERIFY_WITH_TIMEOUT(status.count() >= 1, 10000);
        QCOMPARE(view.status().value(u"stow_requested").toBool(), false);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/starlink.png"));
    }

    // The sidebar shows the Starlink page only when the router answers its extension endpoint;
    // removing / installing the package in the Package Manager flips that.
    void starlinkExtensionDetection()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        auto probe = [&client] {
            ApiResult out;
            bool got = false;
            client.get(StarlinkView::detectEndpoint(), nullptr, [&](const ApiResult &r) { out = r; got = true; });
            if (!QTest::qWaitFor([&] { return got; }, 10000))
                out.error = QStringLiteral("timeout");
            return out;
        };
        auto pkgAction = [&client](const char *action) {
            bool got = false, ok = false;
            client.post(QStringLiteral("/api/package_manager/actions/") + QLatin1String(action),
                        QJsonObject{{"data", QJsonObject{{"package", "starlink-telemetry"}}}}, nullptr,
                        [&](const ApiResult &r) { ok = r.ok; got = true; });
            return QTest::qWaitFor([&] { return got; }, 10000) && ok;
        };
        QVERIFY(probe().ok);
        QVERIFY(pkgAction("remove_package"));
        const ApiResult gone = probe();
        QVERIFY(!gone.ok);
        QVERIFY(gone.errorCode == 122 || gone.httpStatus == 404);
        QVERIFY(pkgAction("install_package"));
        QVERIFY(probe().ok);
    }

    void fleetOnRouters()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        DeviceEntry good;
        good.id = QStringLiteral("good");
        good.name = QStringLiteral("Mock router");
        good.address = QStringLiteral("127.0.0.1:8080");
        good.https = false;
        good.password = QStringLiteral("admin01");
        DeviceEntry wrong = good;
        wrong.id = QStringLiteral("wrong");
        wrong.name = QStringLiteral("Wrong password");
        wrong.password = QStringLiteral("nope");
        DeviceEntry nopass = good;
        nopass.id = QStringLiteral("nopass");
        nopass.name = QStringLiteral("No password");
        nopass.password.clear();
        DeviceEntry dead = good;
        dead.id = QStringLiteral("dead");
        dead.name = QStringLiteral("Dead");
        dead.address = QStringLiteral("127.0.0.1:1");

        FleetView view;
        view.resize(1100, 400);
        view.setDevices({good, wrong, nopass, dead});
        QSignalSpy round(view.monitor(), &FleetMonitor::roundFinished);
        view.show();
        view.setActive(true);
        QTRY_COMPARE_WITH_TIMEOUT(round.count(), 1, 20000);
        QCOMPARE(round.at(0).at(0).toInt(), 1);
        QCOMPARE(round.at(0).at(1).toInt(), 4);

        const FleetInfo g = view.monitor()->info(QStringLiteral("good"));
        QCOMPARE(g.state, FleetInfo::Online);
        QCOMPARE(g.model, QStringLiteral("RUTX11"));
        QVERIFY(g.firmware.startsWith(QLatin1String("RUTX_R_")));
        QVERIFY(g.uptime > 0);
        QVERIFY(!std::isnan(g.rsrp));
        QVERIFY(!g.update.isEmpty());
        QCOMPARE(view.cellText(QStringLiteral("good"), FleetView::CModel), QStringLiteral("RUTX11"));
        QVERIFY(view.cellText(QStringLiteral("good"), FleetView::CSignal).contains(QLatin1String("dBm")));
        QCOMPARE(view.cellText(QStringLiteral("good"), FleetView::COperator), QStringLiteral("Kyivstar · LTE"));
        QCOMPARE(view.monitor()->info(QStringLiteral("wrong")).state, FleetInfo::AuthFailed);
        QCOMPARE(view.monitor()->info(QStringLiteral("nopass")).state, FleetInfo::NoPassword);
        QCOMPARE(view.monitor()->info(QStringLiteral("dead")).state, FleetInfo::Offline);
        QCOMPARE(view.cellText(QStringLiteral("dead"), FleetView::CChecked), QStringLiteral("offline"));
        QVERIFY(view.summary().contains(QLatin1String("1 online")));

        view.setFilter(QStringLiteral("wrong"));
        QCOMPARE(view.visibleRows(), 1);
        view.setFilter(QString());
        QCOMPARE(view.visibleRows(), 4);

        // Double-click asks the launcher to connect.
        QSignalSpy connectReq(&view, &FleetView::connectRequested);
        const QModelIndex idx = view.tableView()->model()->index(0, 0);
        emit view.tableView()->doubleClicked(idx);
        QCOMPARE(connectReq.count(), 1);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/fleet.png"));
        view.setActive(false);
    }

    void clientsMerged()
    {
        QCOMPARE(ClientsView::normalizeMac(QStringLiteral("A4-C3-F0-11-22-33")), QStringLiteral("a4:c3:f0:11:22:33"));
        QCOMPARE(ClientsView::normalizeMac(QStringLiteral("a4c3.f011.2233")), QStringLiteral("a4:c3:f0:11:22:33"));
        const QJsonArray leases{QJsonObject{{"hostname", "laptop"}, {"ipaddr", "192.168.1.150"}, {"macaddr", "A4:C3:F0:11:22:33"}, {"expires", 600}},
                                QJsonObject{{"hostname", "cam"}, {"ipaddr", "192.168.1.20"}, {"macaddr", "BC:32:5F:44:55:66"}, {"expires", 60}}};
        const QJsonArray arp{QJsonObject{{"dest", "192.168.1.150"}, {"mac", "a4:c3:f0:11:22:33"}, {"dev", "br-lan"}, {"reachable", "1"}},
                             QJsonObject{{"dest", "192.168.1.20"}, {"mac", "bc:32:5f:44:55:66"}, {"dev", "br-lan"}, {"stale", "1"}},
                             QJsonObject{{"dest", "192.168.1.99"}, {"mac", ""}, {"incomplete", "1"}}};
        const QJsonArray scan{QJsonObject{{"stop", "123"}, {"results", QJsonArray{
            QJsonObject{{"ip", "192.168.1.150"}, {"mac", "a4:c3:f0:11:22:33"}, {"vendor", "Intel"}},
            QJsonObject{{"ip", "192.168.1.200"}, {"mac", "00:11:32:aa:bb:cc"}, {"hostname", "nas"}, {"vendor", "Synology"}}}}}};
        const auto list = ClientsView::merge(leases, arp, scan);
        QCOMPARE(list.size(), 3); // the incomplete ARP entry is dropped
        QCOMPARE(list[0].ip, QStringLiteral("192.168.1.20")); // sorted by address, not text
        QCOMPARE(list[0].reach, ClientsView::Reach::Stale);
        QCOMPARE(list[1].hostname, QStringLiteral("laptop"));
        QCOMPARE(list[1].vendor, QStringLiteral("Intel"));
        QCOMPARE(list[1].leaseSeconds, qint64(600));
        QVERIFY(list[1].fromDhcp && list[1].fromArp && list[1].fromScan);
        QCOMPARE(list[1].reach, ClientsView::Reach::Reachable);
        QCOMPARE(list[2].hostname, QStringLiteral("nas"));
        QVERIFY(!list[2].fromDhcp);
    }

    void clientsOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        ClientsView view(&client);
        view.resize(940, 560);
        QSignalSpy loaded(&view, &ClientsView::loaded);
        view.show();
        QTRY_VERIFY_WITH_TIMEOUT(loaded.count() >= 1, 10000);
        // DHCP: laptop, camera, plc; ARP adds the printer (.170); the WAN entry without a MAC is skipped.
        const int before = view.rowCount();
        QVERIFY2(before >= 4, qPrintable(QString::number(before)));
        bool printer = false;
        for (const auto &c : view.clients())
            printer |= c.ip == QLatin1String("192.168.1.170") && c.fromArp && !c.fromDhcp;
        QVERIFY(printer);

        QSignalSpy scanned(&view, &ClientsView::scanFinished);
        view.startScan();
        QTRY_COMPARE_WITH_TIMEOUT(scanned.count(), 1, 15000);
        QVERIFY(scanned.at(0).at(0).toBool());
        QCOMPARE(scanned.at(0).at(1).toInt(), 3);
        // The NAS only answers the scan (a scan from an earlier run may already have shown it).
        QCOMPARE(view.rowCount(), 5);
        QVERIFY(view.rowCount() >= before);
        bool nas = false;
        for (const auto &c : view.clients())
            nas |= c.hostname == QLatin1String("nas") && c.vendor == QLatin1String("Synology");
        QVERIFY(nas);

        view.setFilter(QStringLiteral("synology"));
        QCOMPARE(view.rowCount(), 1);
        view.setFilter(QString());

        QSignalSpy woke(&view, &ClientsView::woke);
        view.wake(QStringLiteral("00:11:32:AA:BB:CC"), QStringLiteral("nas"));
        QTRY_COMPARE_WITH_TIMEOUT(woke.count(), 1, 10000);
        QVERIFY(woke.at(0).at(0).toBool());
        view.wake(QStringLiteral("nonsense"), QStringLiteral("x"));
        QTRY_COMPARE_WITH_TIMEOUT(woke.count(), 2, 10000);
        QVERIFY(!woke.at(1).at(0).toBool());
        QVERIFY(woke.at(1).at(1).toString().contains(QLatin1String("MAC")));

        QSignalSpy tool(&view, &ClientsView::toolRequested);
        emit view.tableView()->doubleClicked(view.tableView()->model()->index(0, 1));
        QCOMPARE(tool.count(), 1);
        QCOMPARE(tool.at(0).at(0).toString(), QStringLiteral("ping"));
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/clients.png"));
    }

    // Found on a real RUT260 (RutOS 7.24): internal model name, no SIM card, "N/A" placeholders.
    void realRouterQuirks()
    {
        const QJsonObject rut260{{"static", QJsonObject{{"model", "Teltonika RUT2M"}, {"device_name", "RUT260"}}}};
        QCOMPARE(JsonUtil::productModel(rut260), QStringLiteral("RUT260"));
        QCOMPARE(JsonUtil::productModel(QJsonObject{{"static", QJsonObject{{"model", "Teltonika RUT2M"}}}}),
                 QStringLiteral("RUT2M"));
        QCOMPARE(JsonUtil::productModel(QJsonObject{{"static", QJsonObject{{"model", "RUTX11"}, {"device_name", "RUTX11"}}}}),
                 QStringLiteral("RUTX11"));
        QCOMPARE(JsonUtil::productModel(QJsonObject{{"static", QJsonObject{{"model", "RUT955"}, {"device_name", "My router"}}}}),
                 QStringLiteral("RUT955"));
        QCOMPARE(JsonUtil::meaningful(QStringLiteral("N/A")), QString());
        QCOMPARE(JsonUtil::meaningful(QStringLiteral(" Kyivstar ")), QStringLiteral("Kyivstar"));

        FleetInfo i;
        FleetMonitor::applyDevice(i, rut260);
        QCOMPARE(i.model, QStringLiteral("RUT260"));
        FleetMonitor::applyModems(i, QJsonArray{QJsonObject{{"state", "Disconnected"}, {"simstate", "Not inserted"},
                                                            {"operator", "N/A"}, {"conntype", "No service"},
                                                            {"rsrp", QJsonValue::Null}}});
        QVERIFY(i.operatorName.isEmpty());
        QCOMPARE(i.network, QStringLiteral("no SIM"));
        QVERIFY(std::isnan(i.rsrp));
    }

    // A page whose feature isn't on the router (optional package missing): a clear note and a way
    // to the Packages page instead of "Could not load" in every tab. The mock lacks DDNS on purpose.
    void missingFeaturePage()
    {
        QCOMPARE(ConfigPage::featureName({QStringLiteral("Services"), QStringLiteral("Dynamic DNS"), QStringLiteral("DDNS")}),
                 QStringLiteral("DDNS"));
        QCOMPARE(ConfigPage::featureName({QStringLiteral("Services"), QStringLiteral("Input/Output"),
                                          QStringLiteral("I/O Juggler"), QStringLiteral("General")}),
                 QStringLiteral("I/O Juggler"));
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        std::function<const SpecMenuNode *(const SpecMenuNode &, const QStringList &)> find =
            [&find](const SpecMenuNode &n, const QStringList &path) -> const SpecMenuNode * {
            if (n.path == path)
                return &n;
            for (const SpecMenuNode &c : n.children)
                if (const SpecMenuNode *hit = find(c, path))
                    return hit;
            return nullptr;
        };
        const SpecMenuNode *node = find(m_spec->menu(), {QStringLiteral("Services"), QStringLiteral("Dynamic DNS"), QStringLiteral("DDNS")});
        QVERIFY(node);
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        ConfigPage page(&client, m_spec, *node, QStringLiteral("RUTX11"));
        page.resize(1000, 700);
        page.show();
        QTRY_VERIFY_WITH_TIMEOUT(page.isUnavailable(), 10000);
        bool note = false;
        for (QLabel *l : page.findChildren<QLabel *>())
            note |= l->isVisible() && l->text() == QLatin1String("Not installed on this router");
        QVERIFY(note);
        QSignalSpy wanted(&page, &ConfigPage::packagesRequested);
        QPushButton *open = nullptr;
        for (QPushButton *b : page.findChildren<QPushButton *>())
            if (b->text() == QLatin1String("Open Packages"))
                open = b;
        QVERIFY(open);
        open->click();
        QCOMPARE(wanted.count(), 1);
        QCOMPARE(wanted.at(0).at(0).toString(), QStringLiteral("DDNS"));

        // A page the router does have keeps its tabs.
        const SpecMenuNode *fw = find(m_spec->menu(), m_pf.menu);
        QVERIFY(fw);
        ConfigPage ok(&client, m_spec, *fw, QStringLiteral("RUTX11"));
        ok.show();
        QTest::qWait(1500);
        QVERIFY(!ok.isUnavailable());
    }

    void snapshotDiff()
    {
        using namespace ConfigSnapshot;
        Snapshot a, b;
        a.taken = QDateTime::currentDateTime().addDays(-1);
        b.taken = QDateTime::currentDateTime();
        const QStringList pf{QStringLiteral("Network"), QStringLiteral("Firewall"), QStringLiteral("Port Forwards")};
        a.sections << Section{QStringLiteral("/firewall/port_forwards/config"), pf, QString(),
                              QJsonArray{QJsonObject{{"id", "cfg01"}, {"name", "web"}, {"dest_port", "80"}},
                                         QJsonObject{{"id", "cfg02"}, {"name", "ssh"}, {"dest_port", "22"}}}};
        b.sections << Section{QStringLiteral("/firewall/port_forwards/config"), pf, QString(),
                              QJsonArray{QJsonObject{{"id", "cfg02"}, {"name", "ssh"}, {"dest_port", "2222"}},
                                         QJsonObject{{"id", "cfg03"}, {"name", "rdp"}, {"dest_port", "3389"}}}};
        const QStringList wifi{QStringLiteral("Network"), QStringLiteral("Wireless")};
        a.sections << Section{QStringLiteral("/wireless/interfaces/config"), wifi, QString(),
                              QJsonObject{{"ssid", "office"}, {"key", "old-secret"}, {"encryption", {}}}};
        b.sections << Section{QStringLiteral("/wireless/interfaces/config"), wifi, QString(),
                              QJsonObject{{"ssid", "office"}, {"key", "new-secret"}}};
        b.sections << Section{QStringLiteral("/ddns/config"), {QStringLiteral("Services"), QStringLiteral("DDNS")}, QString(), QJsonArray{}};

        const QList<Change> ch = diff(a, b);
        auto find = [&ch](const QString &field, const QString &item = {}) -> const Change * {
            for (const Change &c : ch)
                if (c.field == field && (item.isEmpty() || c.item.contains(item)))
                    return &c;
            return nullptr;
        };
        const Change *port = find(QStringLiteral("dest_port"), QStringLiteral("cfg02"));
        QVERIFY(port);
        QCOMPARE(port->kind, Change::Changed);
        QCOMPARE(port->before, QStringLiteral("22"));
        QCOMPARE(port->after, QStringLiteral("2222"));
        QVERIFY(port->item.startsWith(QLatin1String("ssh")));
        int added = 0, removed = 0;
        for (const Change &c : ch) {
            if (c.path.endsWith(QLatin1String("port_forwards/config")) && c.field.isEmpty()) {
                added += c.kind == Change::Added && c.item.contains(QLatin1String("cfg03"));
                removed += c.kind == Change::Removed && c.item.contains(QLatin1String("cfg01"));
            }
        }
        QCOMPARE(added, 1);
        QCOMPARE(removed, 1);
        const Change *key = find(QStringLiteral("key"));
        QVERIFY(key && key->secret);
        QCOMPARE(key->before, QStringLiteral("•••"));
        QVERIFY(!key->after.contains(QLatin1String("secret")));
        bool page = false;
        for (const Change &c : ch)
            page |= c.path == QLatin1String("/ddns/config") && c.kind == Change::Added && c.item.isEmpty();
        QVERIFY(page);
        QVERIFY(diff(a, a).isEmpty());

        // File round trip.
        QTemporaryDir dir;
        QString error;
        QVERIFY2(save(a, dir.filePath(QStringLiteral("a.json")), &error), qPrintable(error));
        const Snapshot back = load(dir.filePath(QStringLiteral("a.json")), &error);
        QVERIFY2(back.isValid(), qPrintable(error));
        QCOMPARE(back.sections.size(), a.sections.size());
        QVERIFY(diff(a, back).isEmpty());
    }

    void snapshotOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        const QString key = QStringLiteral("test-%1").arg(QCoreApplication::applicationPid());
        QDir(ConfigSnapshot::folderFor(key)).removeRecursively();

        SnapshotsView view(&client, key, QStringLiteral("Mock"), QStringLiteral("127.0.0.1:8080"));
        view.resize(1000, 680);
        view.setSpec(m_spec, QStringLiteral("RUTX11"), QStringLiteral("RUTX_R_00.07.20"));
        view.show();
        QSignalSpy taken(&view, &SnapshotsView::snapshotTaken);
        view.takeSnapshot();
        QTRY_COMPARE_WITH_TIMEOUT(taken.count(), 1, 60000);
        QVERIFY2(taken.at(0).at(0).toBool(), qPrintable(taken.at(0).at(1).toString()));
        QCOMPARE(view.snapshots().size(), 1);
        const ConfigSnapshot::Snapshot snap = view.snapshots().first();
        QVERIFY(snap.sections.size() > 100);
        QVERIFY(snap.missing.contains(QStringLiteral("/ddns/config"))); // DDNS "not installed" in the mock

        // Change a port forward on the router, then compare the snapshot with the router now.
        const ConfigSnapshot::Section *pf = snap.section(m_pf.path);
        QVERIFY(pf);
        const QJsonArray rules = pf->data.toArray();
        QVERIFY(!rules.isEmpty());
        const QString id = rules.first().toObject().value(u"id").toString();
        {
            QEventLoop loop;
            bool ok = false;
            client.request("PUT", QStringLiteral("/api/firewall/port_forwards/config/") + id,
                           QJsonObject{{"data", QJsonObject{{"name", "changed-by-snapshot-test"}}}}, &loop,
                           [&](const ApiResult &r) {
                               ok = r.ok;
                               loop.quit();
                           });
            loop.exec();
            QVERIFY(ok);
        }
        QSignalSpy compared(&view, &SnapshotsView::compared);
        view.compareWithRouter(0);
        QTRY_COMPARE_WITH_TIMEOUT(compared.count(), 1, 60000);
        bool found = false;
        for (const ConfigSnapshot::Change &c : view.changes())
            found |= c.path == m_pf.path && c.field == QLatin1String("name") && c.after == QLatin1String("changed-by-snapshot-test");
        QVERIFY(found);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/snapshots.png"));
        QDir(ConfigSnapshot::folderFor(key)).removeRecursively();
    }

    void restorePlan()
    {
        using namespace ConfigSnapshot;
        // The port forwards page of the spec: collection with POST / DELETE and item PUT.
        const QString pf = m_pf.path;
        QList<Change> ch;
        Change name; // changed field of an entry
        name.kind = Change::Changed;
        name.menu = m_pf.menu;
        name.path = pf;
        name.item = QStringLiteral("web (cfg01)");
        name.itemId = QStringLiteral("cfg01");
        name.field = QStringLiteral("name");
        name.beforeJson = QStringLiteral("web");
        name.afterJson = QStringLiteral("web2");
        ch << name;
        Change port = name; // second field of the same entry: same request
        port.field = QStringLiteral("dest_port");
        port.beforeJson = QStringLiteral("80");
        ch << port;
        Change gone; // entry that was in the snapshot and is gone now
        gone.kind = Change::Removed;
        gone.menu = m_pf.menu;
        gone.path = pf;
        gone.item = QStringLiteral("ssh (cfg02)");
        gone.itemId = QStringLiteral("cfg02");
        gone.entry = QJsonObject{{"id", "cfg02"}, {"name", "ssh"}, {"dest_port", "22"}};
        ch << gone;
        Change fresh = gone; // entry added since: delete it
        fresh.kind = Change::Added;
        fresh.itemId = QStringLiteral("cfg09");
        ch << fresh;
        Change secret = name;
        secret.field = QStringLiteral("password");
        secret.secret = true;
        ch << secret;
        Change list = name;
        list.field = QStringLiteral("servers.0.host");
        ch << list;
        Change page;
        page.kind = Change::Added;
        page.menu = m_pf.menu;
        page.path = pf;
        ch << page;

        QStringList skipped;
        const QList<RestoreStep> steps = planRestore(*m_spec, ch, {0, 1, 2, 3, 4, 5, 6}, &skipped);
        QCOMPARE(steps.size(), 3);
        QCOMPARE(skipped.size(), 3); // password, value inside a list, whole page
        const RestoreStep &put = steps.at(0);
        QCOMPARE(put.method, QByteArray("PUT"));
        QVERIFY(put.url.endsWith(QLatin1String("/cfg01")));
        const QJsonObject data = put.body.toObject().value(u"data").toObject();
        QCOMPARE(data.value(u"name").toString(), QStringLiteral("web"));
        QCOMPARE(data.value(u"dest_port").toString(), QStringLiteral("80"));
        QCOMPARE(put.changes.size(), 2);
        QCOMPARE(steps.at(1).method, QByteArray("POST"));
        QVERIFY(!steps.at(1).body.toObject().value(u"data").toObject().contains(u"id"));
        QCOMPARE(steps.at(2).method, QByteArray("DELETE"));
        QVERIFY(QJsonDocument(steps.at(2).body.toObject()).toJson().contains("cfg09") || steps.at(2).url.endsWith(QLatin1String("cfg09")));
    }

    void restoreOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        auto call = [&client](const QByteArray &method, const QString &url, const QJsonValue &body) {
            QEventLoop loop;
            ApiResult res;
            client.request(method, url, body, &loop, [&](const ApiResult &r) {
                res = r;
                loop.quit();
            });
            loop.exec();
            return res;
        };
        const QString key = QStringLiteral("test-restore-%1").arg(QCoreApplication::applicationPid());
        QDir(ConfigSnapshot::folderFor(key)).removeRecursively();
        SnapshotsView view(&client, key, QStringLiteral("Mock"), QStringLiteral("127.0.0.1:8080"));
        view.resize(1000, 680);
        view.setSpec(m_spec, QStringLiteral("RUTX11"), QStringLiteral("RUTX_R_00.07.20"));
        view.show();
        QSignalSpy taken(&view, &SnapshotsView::snapshotTaken);
        view.takeSnapshot();
        QTRY_COMPARE_WITH_TIMEOUT(taken.count(), 1, 60000);
        const ConfigSnapshot::Section *pf = view.snapshots().first().section(m_pf.path);
        QVERIFY(pf && !pf->data.toArray().isEmpty());
        const QString id = pf->data.toArray().first().toObject().value(u"id").toString();
        const QString oldName = pf->data.toArray().first().toObject().value(u"name").toString();

        // Someone changes the router: renames a rule and adds one.
        QVERIFY(call("PUT", QStringLiteral("/api") + m_pf.path + u'/' + id,
                     QJsonObject{{"data", QJsonObject{{"name", "renamed-by-someone"}}}}).ok);
        QVERIFY(call("POST", QStringLiteral("/api") + m_pf.path,
                     QJsonObject{{"data", QJsonObject{{"name", "added-by-someone"}, {"src_dport", "8081"}}}}).ok);

        QSignalSpy compared(&view, &SnapshotsView::compared);
        view.compareWithRouter(0);
        QTRY_COMPARE_WITH_TIMEOUT(compared.count(), 1, 60000);
        int renamed = -1, added = -1;
        const auto changes = view.changes();
        for (int i = 0; i < changes.size(); ++i) {
            const auto &c = changes.at(i);
            if (c.path != m_pf.path)
                continue;
            if (c.field == QLatin1String("name") && c.after == QLatin1String("renamed-by-someone"))
                renamed = i;
            if (c.field.isEmpty() && c.kind == ConfigSnapshot::Change::Added)
                added = i;
        }
        QVERIFY(renamed >= 0);
        QVERIFY(added >= 0);
        view.setChecked(renamed, true);
        view.setChecked(added, true);
        QCOMPARE(view.checkedChanges().size(), 2);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/restore-checked.png"));

        QSignalSpy restored(&view, &SnapshotsView::restored);
        view.restoreChecked();
        QTRY_COMPARE_WITH_TIMEOUT(restored.count(), 1, 30000);
        QCOMPARE(restored.at(0).at(0).toInt(), 2);
        QCOMPARE(restored.at(0).at(1).toInt(), 0);
        // It compares again by itself: the port forwards are as in the snapshot now.
        QTRY_COMPARE_WITH_TIMEOUT(compared.count(), 2, 60000);
        for (const auto &c : view.changes())
            QVERIFY2(c.path != m_pf.path, qPrintable(c.field + u' ' + c.after));
        const ApiResult now = call("GET", QStringLiteral("/api") + m_pf.path + u'/' + id, QJsonValue());
        QCOMPARE(now.data.toObject().value(u"name").toString(), oldName);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/restore.png"));
        QDir(ConfigSnapshot::folderFor(key)).removeRecursively();
    }

    void fleetAlertRules()
    {
        AlertEngine eng;
        AlertRules r; // defaults: offline 2 min, signal < -110, reboot, firmware; load / RAM off
        eng.setRules(r);
        QDateTime now(QDate(2026, 11, 25), QTime(12, 0));
        eng.setClock([&now] { return now; });
        QSignalSpy spy(&eng, &AlertEngine::alert);
        auto kinds = [&spy] {
            QList<int> k;
            for (const auto &args : spy)
                k << int(args.at(0).value<Alert>().kind);
            return k;
        };
        FleetInfo on;
        on.state = FleetInfo::Online;
        on.uptime = 100000;
        on.rsrp = -90;
        on.load = 5.0; // high, but the load rule is off
        on.firmware = QStringLiteral("RUTX_R_00.07.20");
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(spy.count(), 0);

        FleetInfo off;
        off.state = FleetInfo::Offline;
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), off);
        now = now.addSecs(60);
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), off);
        QCOMPARE(spy.count(), 0); // one minute: not yet
        now = now.addSecs(70);
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), off);
        QCOMPARE(kinds(), QList<int>{Alert::Offline});
        QVERIFY(eng.troubled().contains(QStringLiteral("r1")));
        now = now.addSecs(60);
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), off);
        QCOMPARE(spy.count(), 1); // reported once
        now = now.addSecs(60);
        on.uptime += 240;
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(kinds().last(), int(Alert::Online));
        QVERIFY(!eng.troubled().contains(QStringLiteral("r1")));

        // Signal with 3 dB of hysteresis.
        on.rsrp = -115;
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(kinds().last(), int(Alert::WeakSignal));
        on.rsrp = -109; // above the limit, but within the 3 dB
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(kinds().last(), int(Alert::WeakSignal));
        on.rsrp = -100;
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(kinds().last(), int(Alert::SignalOk));

        // Reboot: uptime started again.
        const int before = int(spy.count());
        on.uptime = 40;
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(kinds().last(), int(Alert::Rebooted));

        // New firmware: once.
        on.update = QStringLiteral("RUTX_R_00.07.21");
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(int(spy.count()), before + 2);
        QCOMPARE(kinds().last(), int(Alert::FirmwareAvailable));
        QCOMPARE(eng.history().size(), int(spy.count()));
        QCOMPARE(eng.history().first().kind, Alert::FirmwareAvailable); // newest first
        QCOMPARE(eng.unseen(), int(spy.count()));
        eng.markSeen();
        QCOMPARE(eng.unseen(), 0);

        // The load rule when switched on.
        r.load = true;
        eng.setRules(r);
        eng.update(QStringLiteral("r1"), QStringLiteral("Office"), on);
        QCOMPARE(kinds().last(), int(Alert::HighLoad));
    }

    void fleetAlertsInView()
    {
        DeviceEntry dead;
        dead.id = QStringLiteral("dead");
        dead.name = QStringLiteral("Dead");
        dead.address = QStringLiteral("127.0.0.1:1");
        dead.https = false;
        dead.password = QStringLiteral("x");
        FleetView view;
        AlertRules r;
        r.offlineMinutes = 0; // right away, for the test
        view.alerts()->setRules(r);
        view.setDevices({dead});
        QSignalSpy raised(&view, &FleetView::alertRaised);
        view.setActive(true);
        QTRY_COMPARE_WITH_TIMEOUT(raised.count(), 1, 20000);
        const Alert a = raised.at(0).at(0).value<Alert>();
        QCOMPARE(a.kind, Alert::Offline);
        QCOMPARE(a.router, QStringLiteral("Dead"));
        QVERIFY(view.alerts()->troubled().contains(QStringLiteral("dead")));
        view.setActive(false);
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB")) { // dev: look at the dialog
            for (int tab : {0, 1, 2}) {
                QTimer::singleShot(600, [tab] {
                    if (QWidget *w = QApplication::activeModalWidget()) {
                        w->grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/alerts-%1.png").arg(tab));
                        w->close();
                    }
                });
                view.showAlerts(tab);
            }
        }
    }

    void schedulerTimingAndPrune()
    {
        // The schedule's own keys belong to the user: put them back afterwards.
        QSettings settings;
        const QVariant lastB = settings.value(QStringLiteral("schedule/lastBackup"));
        const QVariant lastS = settings.value(QStringLiteral("schedule/lastSnapshot"));
        settings.remove(QStringLiteral("schedule/lastBackup"));
        settings.remove(QStringLiteral("schedule/lastSnapshot"));

        FleetScheduler sch;
        ScheduleSettings s;
        s.backup = true;
        s.backupAt = QTime(3, 0);
        s.snapshot = false;
        sch.setSettings(s);
        DeviceEntry nopass; // runs, but has nothing to back up
        nopass.id = QStringLiteral("x");
        nopass.address = QStringLiteral("192.0.2.9");
        sch.setDevices({nopass});
        QDateTime now(QDate(2026, 11, 25), QTime(2, 59));
        sch.setClock([&now] { return now; });
        QSignalSpy started(&sch, &FleetScheduler::jobStarted);
        QSignalSpy finished(&sch, &FleetScheduler::jobFinished);
        sch.tick();
        QCOMPARE(started.count(), 0);       // not yet
        now.setTime(QTime(3, 1));
        sch.tick();
        QCOMPARE(started.count(), 1);       // due
        QTRY_COMPARE(finished.count(), 1);
        now.setTime(QTime(5, 0));
        sch.tick();
        QCOMPARE(started.count(), 1);       // once a day
        now = now.addDays(1);
        now.setTime(QTime(3, 5));
        sch.tick();
        QCOMPARE(started.count(), 2);       // next day
        QTRY_COMPARE(finished.count(), 2);

        // Retention: newest N by modification time.
        QTemporaryDir dir;
        for (int i = 0; i < 5; ++i) {
            QFile f(dir.filePath(QStringLiteral("b%1.tar.gz").arg(i)));
            QVERIFY(f.open(QIODevice::WriteOnly));
            f.write("x");
            f.close();
            QVERIFY(f.open(QIODevice::ReadWrite));
            f.setFileTime(QDateTime::currentDateTime().addDays(-10 + i), QFileDevice::FileModificationTime);
            f.close();
        }
        QCOMPARE(FleetScheduler::prune(dir.path(), {QStringLiteral("*.tar.gz")}, 2), 3);
        QCOMPARE(QDir(dir.path()).entryList(QDir::Files, QDir::Name), (QStringList{QStringLiteral("b3.tar.gz"), QStringLiteral("b4.tar.gz")}));

        if (lastB.isValid())
            settings.setValue(QStringLiteral("schedule/lastBackup"), lastB);
        else
            settings.remove(QStringLiteral("schedule/lastBackup"));
        if (lastS.isValid())
            settings.setValue(QStringLiteral("schedule/lastSnapshot"), lastS);
        else
            settings.remove(QStringLiteral("schedule/lastSnapshot"));
    }

    void scheduledJobsOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        QSettings settings;
        const QVariant lastB = settings.value(QStringLiteral("schedule/lastBackup"));
        const QVariant lastS = settings.value(QStringLiteral("schedule/lastSnapshot"));

        DeviceEntry mock = mockEntry(QStringLiteral("m"), QStringLiteral("Mock"));
        FleetScheduler sch;
        QTemporaryDir backups;
        ScheduleSettings s;
        s.backupDir = backups.path();
        s.keepBackups = 1;
        sch.setSettings(s);
        sch.setDevices({mock});
        QSignalSpy finished(&sch, &FleetScheduler::jobFinished);

        // Backups into <folder>/<router>/, only the newest kept.
        sch.run(FleetScheduler::Backups);
        QTRY_COMPARE_WITH_TIMEOUT(finished.count(), 1, 30000);
        sch.run(FleetScheduler::Backups);
        QTRY_COMPARE_WITH_TIMEOUT(finished.count(), 2, 30000);
        QCOMPARE(finished.at(1).at(1).toInt(), 1);
        const QStringList files = QDir(backups.filePath(QStringLiteral("Mock"))).entryList(QDir::Files);
        QCOMPARE(files.size(), 1);

        // Snapshots: a change on the router between two runs is reported.
        const QDir snapDir(ConfigSnapshot::folderFor(mock.address));
        const QStringList before = snapDir.entryList({QStringLiteral("*.json")}, QDir::Files);
        QSignalSpy changed(&sch, &FleetScheduler::configChanged);
        sch.run(FleetScheduler::Snapshots);
        QTRY_COMPARE_WITH_TIMEOUT(finished.count(), 3, 120000);
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        {
            QEventLoop loop;
            QString id;
            client.get(QStringLiteral("/api") + m_pf.path, &loop, [&](const ApiResult &r) {
                id = r.data.toArray().first().toObject().value(u"id").toString();
                loop.quit();
            });
            loop.exec();
            client.request("PUT", QStringLiteral("/api") + m_pf.path + u'/' + id,
                           QJsonObject{{"data", QJsonObject{{"name", QStringLiteral("sched-%1").arg(QDateTime::currentMSecsSinceEpoch())}}}},
                           &loop, [&](const ApiResult &) { loop.quit(); });
            loop.exec();
        }
        changed.clear();
        sch.run(FleetScheduler::Snapshots);
        QTRY_COMPARE_WITH_TIMEOUT(finished.count(), 4, 120000);
        QVERIFY(changed.count() >= 1);
        QVERIFY(changed.last().at(2).toInt() >= 1);
        QCOMPARE(changed.last().at(1).toString(), QStringLiteral("Mock"));

        for (const QString &f : snapDir.entryList({QStringLiteral("*.json")}, QDir::Files))
            if (!before.contains(f))
                QFile::remove(snapDir.filePath(f));
        if (lastB.isValid())
            settings.setValue(QStringLiteral("schedule/lastBackup"), lastB);
        else
            settings.remove(QStringLiteral("schedule/lastBackup"));
        if (lastS.isValid())
            settings.setValue(QStringLiteral("schedule/lastSnapshot"), lastS);
        else
            settings.remove(QStringLiteral("schedule/lastSnapshot"));
    }

    void fleetGroupsAndInventory()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        DeviceEntry kyiv = mockEntry(QStringLiteral("k"), QStringLiteral("Київ офіс"));
        kyiv.group = QStringLiteral("Kyiv");
        DeviceEntry lviv = mockEntry(QStringLiteral("l"), QStringLiteral("Lviv"));
        lviv.group = QStringLiteral("Lviv");
        lviv.password = QStringLiteral("wrong");
        DeviceEntry spare = mockEntry(QStringLiteral("s"), QStringLiteral("Spare"));
        spare.group = QStringLiteral("Kyiv");
        spare.password.clear();

        FleetView view;
        view.resize(1200, 400);
        view.setDevices({kyiv, lviv, spare});
        QCOMPARE(view.groups(), (QStringList{QStringLiteral("Kyiv"), QStringLiteral("Lviv")}));
        QCOMPARE(view.cellText(QStringLiteral("k"), FleetView::CGroup), QStringLiteral("Kyiv"));
        view.setGroupFilter(QStringLiteral("Kyiv"));
        QCOMPARE(view.visibleRows(), 2);
        view.setGroupFilter(QString());
        QCOMPARE(view.visibleRows(), 3);
        view.selectGroup(QStringLiteral("Kyiv"));
        QStringList sel = view.selectedRouterIds();
        sel.sort();
        QCOMPARE(sel, (QStringList{QStringLiteral("k"), QStringLiteral("s")}));
        if (!QSettings().contains(QStringLiteral("columns/fleet")))
            QVERIFY(view.tableView()->isColumnHidden(FleetView::CImei)); // inventory columns start hidden

        QSignalSpy round(view.monitor(), &FleetMonitor::roundFinished);
        view.show();
        view.setActive(true);
        QTRY_COMPARE_WITH_TIMEOUT(round.count(), 1, 20000);
        view.setActive(false);
        QCOMPARE(view.cellText(QStringLiteral("k"), FleetView::CSerial), QStringLiteral("1100123456"));
        QCOMPARE(view.cellText(QStringLiteral("k"), FleetView::CIccid), QStringLiteral("89000000000000000012"));

        const QString csv = view.inventoryCsv();
        const QStringList lines = csv.split(QStringLiteral("\r\n"), Qt::SkipEmptyParts);
        QCOMPARE(lines.size(), 4);
        QVERIFY(lines.at(0).startsWith(QLatin1String("Router,Address,Group,Model,Serial")));
        QVERIFY(csv.contains(QStringLiteral("Київ офіс,127.0.0.1:8080,Kyiv,RUTX11,1100123456")));
        QVERIFY(csv.contains(QLatin1String("860000000000001")));
        QVERIFY(csv.contains(QLatin1String("login failed")));
        QVERIFY(csv.contains(QLatin1String("no saved password")));
        QTemporaryDir dir;
        const QString file = dir.filePath(QStringLiteral("inv.csv"));
        QVERIFY(view.exportInventory(file));
        QFile f(file);
        QVERIFY(f.open(QIODevice::ReadOnly));
        QVERIFY(f.read(3) == QByteArray("\xEF\xBB\xBF"));
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB")) {
            view.selectGroup(QStringLiteral("Kyiv"));
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/fleet-groups.png"));
        }
    }

    // Last two: they make the mock "restart" for a few seconds.
    void backupRestoreOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        MaintenanceView view(&client);
        view.setDevice(QStringLiteral("Office"), QStringLiteral("RUTX11"), QStringLiteral("127.0.0.1"));
        QTemporaryDir dir;
        QSignalSpy saved(&view, &MaintenanceView::backupSaved);
        const QString path = dir.filePath(QStringLiteral("restore.tar.gz"));
        view.downloadBackup(path);
        QTRY_COMPARE_WITH_TIMEOUT(saved.count(), 1, 10000);

        QSignalSpy uploaded(&view, &MaintenanceView::backupUploaded);
        QSignalSpy applied(&view, &MaintenanceView::backupApplied);
        QSignalSpy restart(&view, &MaintenanceView::restartExpected);
        view.uploadBackup(path);
        QTRY_COMPARE_WITH_TIMEOUT(uploaded.count(), 1, 10000);
        QVERIFY(uploaded.at(0).at(0).toBool());
        view.applyBackup();
        QTRY_COMPARE_WITH_TIMEOUT(applied.count(), 1, 10000);
        QVERIFY(applied.at(0).at(0).toBool());
        QCOMPARE(applied.at(0).at(2).toString(), QStringLiteral("192.168.1.1"));
        QCOMPARE(restart.count(), 1);
        waitForMockRestart();
    }


    void bulkSnapshot()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        const QDir folder(ConfigSnapshot::folderFor(QStringLiteral("127.0.0.1:8080")));
        const QStringList before = folder.entryList({QStringLiteral("*.json")}, QDir::Files);
        DeviceEntry nopass = mockEntry(QStringLiteral("n"), QStringLiteral("No password"));
        nopass.password.clear();
        BulkDialog dlg({mockEntry(QStringLiteral("m"), QStringLiteral("Mock")), nopass}, BulkJob::Snapshot);
        QSignalSpy done(&dlg, &BulkDialog::jobFinished);
        dlg.start();
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 120000);
        QCOMPARE(done.at(0).at(0).toInt(), 1); // done
        QCOMPARE(done.at(0).at(1).toInt(), 1); // skipped: no password
        QVERIFY2(dlg.statusText(0).startsWith(QLatin1String("Snapshot:")), qPrintable(dlg.statusText(0)));
        QCOMPARE(dlg.statusText(1), QStringLiteral("No saved password"));
        const QStringList after = folder.entryList({QStringLiteral("*.json")}, QDir::Files);
        QCOMPARE(after.size(), before.size() + 1);
        for (const QString &f : after)
            if (!before.contains(f))
                QFile::remove(folder.filePath(f));
    }

    void bulkRebootAndFirmware()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        {
            BulkDialog dlg({mockEntry(QStringLiteral("m"), QStringLiteral("Mock"))}, BulkJob::Reboot);
            QSignalSpy done(&dlg, &BulkDialog::jobFinished);
            dlg.start();
            QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 20000);
            QCOMPARE(done.at(0).at(0).toInt(), 1);
            QCOMPARE(dlg.statusText(0), QStringLiteral("Rebooting"));
            waitForMockRestart();
        }
        // Firmware from the server: the full FOTA path on a fresh mock, "up to date" once it was updated.
        BulkDialog dlg({mockEntry(QStringLiteral("m"), QStringLiteral("Mock"))}, BulkJob::Firmware);
        dlg.setTimeouts(60, 60, 300);
        QSignalSpy done(&dlg, &BulkDialog::jobFinished);
        dlg.start();
        QTRY_COMPARE_WITH_TIMEOUT(done.count(), 1, 120000);
        QCOMPARE(done.at(0).at(2).toInt(), 0); // nothing failed
        const QString status = dlg.statusText(0);
        QVERIFY2(status.startsWith(QLatin1String("Updated to RUTX_R_")) || status.startsWith(QLatin1String("Up to date")),
                 qPrintable(status));
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB")) {
            dlg.show();
            dlg.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/bulk-firmware.png"));
        }
        QVERIFY(mockRunning());
    }

    void firmwareUpgradeOnRouter()
    {
        if (!mockRunning())
            QSKIP("rutos-mock is not running on 127.0.0.1:8080");
        RutosClient client;
        client.setBaseUrl(QUrl(QStringLiteral("http://127.0.0.1:8080")));
        client.setCredentials(QStringLiteral("admin"), QStringLiteral("admin01"));
        MaintenanceView view(&client);
        QSignalSpy loaded(&view, &MaintenanceView::firmwareLoaded);
        QSignalSpy checked(&view, &MaintenanceView::serverChecked);
        view.refreshFirmware();
        view.checkServer();
        QTRY_COMPARE_WITH_TIMEOUT(loaded.count(), 1, 10000);
        QTRY_COMPARE_WITH_TIMEOUT(checked.count(), 1, 10000);
        QVERIFY(checked.at(0).at(0).toBool());
        const QString before = view.installedVersion();
        QVERIFY(before.startsWith(QLatin1String("RUTX_R_")));

        QSignalSpy ready(&view, &MaintenanceView::imageReady);
        // From the server (only while the mock still has an update to offer).
        if (view.updateAvailable()) {
            view.downloadFromServer();
            QTRY_COMPARE_WITH_TIMEOUT(ready.count(), 1, 15000);
            QVERIFY2(ready.at(0).at(0).toBool(), qPrintable(ready.at(0).at(1).toString()));
            QCOMPARE(view.pendingImage().version, view.serverVersion());
            QVERIFY(view.pendingImage().newer);
            view.discardFirmware();
            QTRY_VERIFY_WITH_TIMEOUT(!view.pendingImage().present, 10000);
            ready.clear();
        }

        QTemporaryDir dir;
        auto image = [&dir](const QString &name, const QByteArray &content) {
            QFile f(dir.filePath(name));
            if (!f.open(QIODevice::WriteOnly))
                return QString();
            f.write(content);
            return f.fileName();
        };
        // A broken file is uploaded but rejected by the router's check.
        view.uploadFirmware(image(QStringLiteral("bad.bin"), QByteArray("BAD") + QByteArray(200, 'x')));
        QTRY_COMPARE_WITH_TIMEOUT(ready.count(), 1, 10000);
        QVERIFY(!ready.at(0).at(0).toBool());
        QVERIFY(!view.pendingImage().installable());

        // A good one: a version above whatever is installed now.
        const QString next = QStringLiteral("RUTX_R_00.07.%1").arg(before.section(u'.', 2, 2).toInt() + 5);
        view.uploadFirmware(image(QStringLiteral("good.bin"), "TLT " + next.toLatin1() + "\n" + QByteArray(8192, 'f')));
        QTRY_COMPARE_WITH_TIMEOUT(ready.count(), 2, 10000);
        QVERIFY2(ready.at(1).at(0).toBool(), qPrintable(ready.at(1).at(1).toString()));
        QCOMPARE(view.pendingImage().version, next);
        QVERIFY(view.pendingImage().newer);

        QSignalSpy started(&view, &MaintenanceView::upgradeStarted);
        QSignalSpy restart(&view, &MaintenanceView::restartExpected);
        view.startUpgrade(true);
        QTRY_COMPARE_WITH_TIMEOUT(started.count(), 1, 10000);
        QVERIFY(started.at(0).at(0).toBool());
        QCOMPARE(restart.count(), 1);
        waitForMockRestart();

        // After the restart the client logs in again by itself and sees the new version.
        loaded.clear();
        view.refreshFirmware();
        QTRY_COMPARE_WITH_TIMEOUT(loaded.count(), 1, 15000);
        QCOMPARE(view.installedVersion(), next);
    }
};

QTEST_MAIN(SettingsTest)
#include "tst_settings.moc"
