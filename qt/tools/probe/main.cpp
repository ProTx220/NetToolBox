// teltobox-probe: read-only check of TeltoBox against a real router.
//   teltobox-probe <address> [user] [--https] [--out <dir>] [--no-pages] [--no-spec]
// The password is asked on the console (or TELTOBOX_PASSWORD). Nothing is changed on the router:
// only GET requests, plus a ping of the router itself from the Ping page.
// Writes <out>/report.txt, masked raw answers in <out>/responses and page screenshots in <out>/pages.
#include "api/Endpoints.h"
#include "api/Fleet.h"
#include "api/RutosClient.h"
#include "api/SpecProvider.h"
#include "core/JsonUtil.h"
#include "ui/ClientsView.h"
#include "ui/DashboardView.h"
#include "ui/InterfacesView.h"
#include "ui/JsonTableView.h"
#include "ui/LogView.h"
#include "ui/MaintenanceView.h"
#include "ui/MobileView.h"
#include "ui/PackagesView.h"
#include "ui/SpeedTestView.h"
#include "ui/Theme.h"
#include "ui/ToolsView.h"
#include "ui/UsageView.h"

#include <QApplication>
#include <QDateTime>
#include <QDir>
#include <QEventLoop>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMap>
#include <QRegularExpression>
#include <QTimer>

#include <cmath>
#include <cstdio>
#include <functional>
#include <iostream>
#include <string>

#ifdef Q_OS_WIN
#include <windows.h>
#else
#include <termios.h>
#include <unistd.h>
#endif

namespace {
QString readPassword(const QString &prompt)
{
    std::fputs(prompt.toLocal8Bit().constData(), stdout);
    std::fflush(stdout);
    QString pw;
#ifdef Q_OS_WIN
    HANDLE in = GetStdHandle(STD_INPUT_HANDLE);
    DWORD mode = 0;
    const bool console = GetConsoleMode(in, &mode);
    if (console)
        SetConsoleMode(in, mode & ~ENABLE_ECHO_INPUT);
    if (console) {
        wchar_t buf[512];
        DWORD n = 0;
        if (ReadConsoleW(in, buf, 511, &n, nullptr))
            pw = QString::fromWCharArray(buf, int(n));
        SetConsoleMode(in, mode);
    } else {
        std::string line;
        std::getline(std::cin, line);
        pw = QString::fromLocal8Bit(line);
    }
#else
    termios old{};
    const bool tty = tcgetattr(STDIN_FILENO, &old) == 0;
    if (tty) {
        termios quiet = old;
        quiet.c_lflag &= ~tcflag_t(ECHO);
        tcsetattr(STDIN_FILENO, TCSANOW, &quiet);
    }
    std::string line;
    std::getline(std::cin, line);
    pw = QString::fromLocal8Bit(line);
    if (tty)
        tcsetattr(STDIN_FILENO, TCSANOW, &old);
#endif
    std::fputs("\n", stdout);
    while (pw.endsWith(u'\n') || pw.endsWith(u'\r'))
        pw.chop(1);
    return pw;
}

void wait(int ms)
{
    QEventLoop loop;
    QTimer::singleShot(ms, &loop, &QEventLoop::quit);
    loop.exec();
}

// Personal data stays out of the report: identifiers, phone numbers, SMS text, secrets.
QJsonValue mask(const QJsonValue &v, const QString &key = {})
{
    static const QRegularExpression sensitive(
        QStringLiteral("imei|imsi|iccid|serial|msisdn|phone|number|sender|message|text|password|passwd|psk|secret|token|key$|^key|mac|ssid|lat|lon|altitude|ip$|_ip|ipaddr|dest|external"),
        QRegularExpression::CaseInsensitiveOption);
    if (v.isObject()) {
        QJsonObject o = v.toObject();
        for (auto it = o.begin(); it != o.end(); ++it)
            it.value() = mask(it.value(), it.key());
        return o;
    }
    if (v.isArray()) {
        QJsonArray a = v.toArray();
        for (qsizetype i = 0; i < a.size(); ++i)
            a[i] = mask(a.at(i), key);
        return a;
    }
    if (!key.isEmpty() && sensitive.match(key).hasMatch() && (v.isString() || v.isDouble()) && !v.toVariant().toString().isEmpty())
        return QStringLiteral("<masked %1>").arg(v.isString() ? QStringLiteral("text, %1 chars").arg(v.toString().size())
                                                              : QStringLiteral("number"));
    return v;
}

QString keysOf(const QJsonValue &v)
{
    const QJsonObject o = v.isArray() ? (v.toArray().isEmpty() ? QJsonObject() : v.toArray().at(0).toObject()) : v.toObject();
    return o.keys().join(u',');
}

struct Probe {
    RutosClient client;
    QDir out;
    QStringList lines;
    int ok = 0, warn = 0, fail = 0;

    ApiResult get(const QString &path, int timeoutMs = 30000)
    {
        QEventLoop loop;
        ApiResult res;
        res.error = QStringLiteral("timeout");
        client.get(path, &loop, [&](const ApiResult &r) {
            res = r;
            loop.quit();
        });
        QTimer::singleShot(timeoutMs, &loop, &QEventLoop::quit);
        loop.exec();
        return res;
    }
    ApiResult post(const QString &path, const QJsonValue &body, int timeoutMs = 60000)
    {
        QEventLoop loop;
        ApiResult res;
        res.error = QStringLiteral("timeout");
        client.post(path, body, &loop, [&](const ApiResult &r) {
            res = r;
            loop.quit();
        });
        QTimer::singleShot(timeoutMs, &loop, &QEventLoop::quit);
        loop.exec();
        return res;
    }
    void say(const QString &s)
    {
        lines << s;
        std::printf("%s\n", s.toLocal8Bit().constData());
        std::fflush(stdout);
    }
    void saveRaw(const QString &name, const ApiResult &r)
    {
        QFile f(out.filePath(QStringLiteral("responses/%1.json").arg(name)));
        if (!f.open(QIODevice::WriteOnly))
            return;
        QJsonObject o{{"http", r.httpStatus}, {"ok", r.ok}, {"ms", double(r.elapsedMs)}, {"error", r.error},
                      {"errorCode", r.errorCode}, {"data", mask(r.data)}};
        f.write(QJsonDocument(o).toJson());
    }
    // One hand-made endpoint: request, save the masked answer, run TeltoBox's own parser on it.
    void check(const QString &name, const QString &path, const std::function<QString(const QJsonValue &)> &parse = {})
    {
        const ApiResult r = get(path);
        saveRaw(name, r);
        if (!r.ok) {
            const bool missing = r.errorCode == 122 || r.httpStatus == 404;
            (missing ? warn : fail)++;
            say(QStringLiteral("  %1 %2  %3 -> HTTP %4 %5")
                    .arg(missing ? QStringLiteral("[--]") : QStringLiteral("[FAIL]"), name.leftJustified(18), path)
                    .arg(r.httpStatus)
                    .arg(r.error));
            return;
        }
        QString note;
        if (parse)
            note = parse(r.data);
        const bool bad = note.startsWith(QLatin1String("!"));
        (bad ? warn : ok)++;
        say(QStringLiteral("  %1 %2  %3 (%4 ms) %5")
                .arg(bad ? QStringLiteral("[??]") : QStringLiteral("[ok]"), name.leftJustified(18), path)
                .arg(r.elapsedMs)
                .arg(note));
    }
};
} // namespace

int main(int argc, char *argv[])
{
    QApplication app(argc, argv);
    QApplication::setOrganizationName(QStringLiteral("TeltoBox"));
    QApplication::setApplicationName(QStringLiteral("TeltoBox")); // shares the spec cache with the app
    Theme::apply(app, Theme::Mode::Dark);

    QStringList args = app.arguments().mid(1);
    auto flag = [&args](const char *name) { return args.removeAll(QLatin1String(name)) > 0; };
    const bool https = flag("--https");
    const bool noPages = flag("--no-pages");
    const bool noSpec = flag("--no-spec");
    QString outDir;
    if (const qsizetype i = args.indexOf(QStringLiteral("--out")); i >= 0 && i + 1 < args.size()) {
        outDir = args.at(i + 1);
        args.remove(i, 2);
    }
    if (args.isEmpty()) {
        std::printf("usage: teltobox-probe <address> [user] [--https] [--out <dir>] [--no-pages] [--no-spec]\n"
                    "Read-only check of a real router. The password is asked here (or TELTOBOX_PASSWORD).\n");
        return 2;
    }
    const QString address = args.value(0);
    const QString user = args.value(1, QStringLiteral("admin"));
    QString password = qEnvironmentVariable("TELTOBOX_PASSWORD");
    if (password.isEmpty())
        password = readPassword(QStringLiteral("Password for %1@%2: ").arg(user, address));

    Probe p;
    if (outDir.isEmpty())
        outDir = QStringLiteral("teltobox-probe-%1").arg(QDateTime::currentDateTime().toString(QStringLiteral("yyyyMMdd-HHmmss")));
    QDir().mkpath(outDir + QStringLiteral("/responses"));
    QDir().mkpath(outDir + QStringLiteral("/pages"));
    p.out = QDir(outDir);
    p.client.setBaseUrl(QUrl(QStringLiteral("%1://%2").arg(https ? QStringLiteral("https") : QStringLiteral("http"), address)));
    p.client.setIgnoreSslErrors(true);
    p.client.setCredentials(user, password);

    p.say(QStringLiteral("TeltoBox probe, %1, %2").arg(QDateTime::currentDateTime().toString(Qt::ISODate), p.client.baseUrl().toString()));
    {
        QEventLoop loop;
        ApiResult res;
        p.client.login(&loop, [&](const ApiResult &r) {
            res = r;
            loop.quit();
        });
        QTimer::singleShot(30000, &loop, &QEventLoop::quit);
        loop.exec();
        if (!res.ok) {
            p.say(QStringLiteral("LOGIN FAILED: HTTP %1 %2").arg(res.httpStatus).arg(res.error));
            return 1;
        }
        p.say(QStringLiteral("login ok (%1 ms)").arg(res.elapsedMs));
    }

    // --- Endpoints of the hand-made pages, parsed by TeltoBox's own code ------------------------
    p.say(QStringLiteral("\n== Pages' endpoints"));
    FleetInfo fi;
    QString model, firmware, firstModem;
    p.check(QStringLiteral("device"), QLatin1String(Endpoints::DeviceStatus), [&](const QJsonValue &d) {
        FleetMonitor::applyDevice(fi, d);
        model = fi.model;
        firmware = fi.firmware;
        return fi.model.isEmpty() || fi.firmware.isEmpty() ? QStringLiteral("! model/firmware not found")
                                                           : QStringLiteral("model %1, firmware %2").arg(fi.model, fi.firmware);
    });
    p.check(QStringLiteral("usage"), QLatin1String(Endpoints::DeviceUsage), [&](const QJsonValue &d) {
        FleetMonitor::applyUsage(fi, d);
        return fi.uptime < 0 ? QStringLiteral("! no uptime")
                             : QStringLiteral("uptime %1 s, load %2, RAM %3 %").arg(fi.uptime).arg(fi.load).arg(qRound(fi.ramPercent));
    });
    p.check(QStringLiteral("modems"), QLatin1String(Endpoints::Modems), [&](const QJsonValue &d) {
        FleetMonitor::applyModems(fi, d);
        const QJsonArray a = d.isArray() ? d.toArray() : QJsonArray{d};
        firstModem = a.isEmpty() ? QString() : a.at(0).toObject().value(u"id").toString();
        return QStringLiteral("%1 modem(s), first id %2, RSRP %3, RSSI %4, %5 %6; keys: %7")
            .arg(a.size())
            .arg(firstModem)
            .arg(std::isnan(fi.rsrp) ? QStringLiteral("-") : QString::number(fi.rsrp))
            .arg(std::isnan(fi.rssi) ? QStringLiteral("-") : QString::number(fi.rssi))
            .arg(fi.operatorName.isEmpty() ? QStringLiteral("(no operator)") : QStringLiteral("operator set"), fi.network)
            .arg(keysOf(d));
    });
    p.check(QStringLiteral("interfaces"), QLatin1String(Endpoints::Interfaces), [](const QJsonValue &d) {
        return QStringLiteral("%1 interface(s); keys: %2").arg(d.toArray().size()).arg(keysOf(d));
    });
    p.check(QStringLiteral("wireless"), QLatin1String(Endpoints::Wireless), [](const QJsonValue &d) {
        return QStringLiteral("%1 Wi-Fi interface(s)").arg(d.toArray().size());
    });
    p.check(QStringLiteral("gps"), QLatin1String(Endpoints::Gps), [](const QJsonValue &d) { return QStringLiteral("keys: %1").arg(keysOf(d)); });
    QJsonValue leases, neighbors, scan;
    p.check(QStringLiteral("dhcp_leases"), QLatin1String(Endpoints::DhcpLeases), [&](const QJsonValue &d) {
        leases = d;
        return QStringLiteral("%1 lease(s); keys: %2").arg(d.toArray().size()).arg(keysOf(d));
    });
    p.check(QStringLiteral("ip_neighbors"), QStringLiteral("/api/ip_neighbors/ipv4/status"), [&](const QJsonValue &d) {
        neighbors = d;
        return QStringLiteral("%1 entr(ies); keys: %2").arg(d.toArray().size()).arg(keysOf(d));
    });
    p.check(QStringLiteral("topology"), QStringLiteral("/api/topology/status"), [](const QJsonValue &d) {
        return QStringLiteral("%1 interface(s)").arg(JsonUtil::at(d, QStringLiteral("interfaces")).toArray().size());
    });
    p.check(QStringLiteral("topology_scan"), QStringLiteral("/api/topology/scan/status"), [&](const QJsonValue &d) {
        scan = d;
        const auto clients = ClientsView::merge(leases, neighbors, scan);
        int reach = 0;
        for (const auto &c : clients)
            reach += c.reach == ClientsView::Reach::Reachable;
        return QStringLiteral("%1 earlier scan(s); Clients page merges %2 device(s), %3 answering")
            .arg(d.toArray().size())
            .arg(clients.size())
            .arg(reach);
    });
    p.check(QStringLiteral("sms_list"), QStringLiteral("/api/messages/status"), [](const QJsonValue &d) {
        QMap<QString, int> st;
        for (const QJsonValue &m : d.toArray())
            st[m.toObject().value(u"status").toString()]++;
        QStringList s;
        for (auto it = st.begin(); it != st.end(); ++it)
            s << QStringLiteral("%1=%2").arg(it.key()).arg(it.value());
        return QStringLiteral("%1 message(s) [%2]; keys: %3").arg(d.toArray().size()).arg(s.join(u' ')).arg(keysOf(d));
    });
    p.check(QStringLiteral("sms_storage"), QStringLiteral("/api/messages/storage/status"),
            [](const QJsonValue &d) { return QStringLiteral("keys: %1").arg(keysOf(d)); });
    for (const char *interval : {"day", "week", "month", "total"})
        p.check(QStringLiteral("data_usage_%1").arg(QLatin1String(interval)),
                QStringLiteral("/api/data_usage/%1/status").arg(QLatin1String(interval)), [](const QJsonValue &d) {
                    const auto e = UsageView::parse(d);
                    double rx = 0, tx = 0;
                    for (const auto &x : e) {
                        rx += x.rx;
                        tx += x.tx;
                    }
                    return e.isEmpty() && !d.toArray().isEmpty() ? QStringLiteral("! %1 raw entries, none parsed").arg(d.toArray().size())
                                                                 : QStringLiteral("%1 entries, rx %2 B, tx %3 B").arg(e.size()).arg(rx, 0, 'f', 0).arg(tx, 0, 'f', 0);
                });
    if (!firstModem.isEmpty())
        p.check(QStringLiteral("data_usage_modem"), QStringLiteral("/api/data_usage/month/modem/%1/status").arg(firstModem),
                [](const QJsonValue &d) { return QStringLiteral("%1 entries").arg(UsageView::parse(d).size()); });
    p.check(QStringLiteral("events_log"), QStringLiteral("/api/events_log/config?limit=20&offset=0&sortby=id&orderby=desc"),
            [](const QJsonValue &d) {
                const QJsonArray a = d.isArray() ? d.toArray() : JsonUtil::findKey(d, {QStringLiteral("data")}).toArray();
                return QStringLiteral("%1 entr(ies); keys: %2").arg(a.size()).arg(keysOf(d));
            });
    p.check(QStringLiteral("events_log_system"), QStringLiteral("/api/events_log/config/system?limit=5&offset=0&sortby=id&orderby=desc"));
    p.check(QStringLiteral("firmware"), QStringLiteral("/api/firmware/device/status"),
            [](const QJsonValue &d) { return QStringLiteral("version %1").arg(d.toObject().value(u"version").toString()); });
    p.check(QStringLiteral("firmware_updates"), QStringLiteral("/api/firmware/device/updates/status"), [&](const QJsonValue &d) {
        FleetMonitor::applyUpdates(fi, d);
        return QStringLiteral("server says: %1").arg(fi.update.isEmpty() ? QStringLiteral("(nothing)") : fi.update);
    });
    p.check(QStringLiteral("backup"), QStringLiteral("/api/backup/status"),
            [](const QJsonValue &d) { return QStringLiteral("user default: %1").arg(d.toObject().value(u"date").toString()); });
    p.check(QStringLiteral("speedtest_servers"), QStringLiteral("/api/speedtest/options"), [](const QJsonValue &d) {
        return QStringLiteral("%1 server(s), nearest index %2").arg(d.toArray().size()).arg(SpeedTestView::pickServer(d.toArray()));
    });
    p.check(QStringLiteral("speedtest_status"), QStringLiteral("/api/speedtest/status"),
            [](const QJsonValue &d) { return QStringLiteral("state '%1'; keys: %2").arg(d.toObject().value(u"state").toString(), keysOf(d)); });
    p.check(QStringLiteral("packages"), QStringLiteral("/api/package_manager/all_packages/status"),
            [](const QJsonValue &d) { return QStringLiteral("%1 package(s)").arg(d.toArray().size()); });
    // Ping run by the router, of itself (no traffic leaves it).
    {
        const ApiResult r = p.post(QStringLiteral("/api/diagnostics/actions/ping"),
                                   QJsonObject{{"data", QJsonObject{{"host", "127.0.0.1"}, {"proto", "ipv4"}}}});
        p.saveRaw(QStringLiteral("ping"), r);
        const QString out = JsonUtil::text(JsonUtil::findKey(r.data, {QStringLiteral("response")}));
        const auto st = ToolsView::parsePing(out);
        (r.ok && st.received > 0 ? p.ok : p.fail)++;
        p.say(QStringLiteral("  %1 %2  ping 127.0.0.1 on the router: %3 sent / %4 received, avg %5 ms %6")
                  .arg(r.ok && st.received > 0 ? QStringLiteral("[ok]") : QStringLiteral("[FAIL]"), QStringLiteral("ping").leftJustified(18))
                  .arg(st.sent)
                  .arg(st.received)
                  .arg(st.avg)
                  .arg(r.ok ? QString() : r.error));
    }

    // --- Every settings page of the router's own menu (from its API spec) ------------------------
    if (!noSpec) {
        p.say(QStringLiteral("\n== Router menu pages (spec for %1, firmware %2)").arg(model, firmware));
        SpecProvider provider;
        QSharedPointer<ApiSpec> spec;
        QString specError;
        {
            QEventLoop loop;
            QObject::connect(&provider, &SpecProvider::ready, &loop, [&](QSharedPointer<ApiSpec> s) {
                spec = s;
                loop.quit();
            });
            QObject::connect(&provider, &SpecProvider::failed, &loop, [&](const QString &e) {
                specError = e;
                loop.quit();
            });
            provider.load(model, firmware);
            QTimer::singleShot(180000, &loop, &QEventLoop::quit);
            loop.exec();
        }
        if (!spec) {
            p.fail++;
            p.say(QStringLiteral("  [FAIL] spec: %1").arg(specError.isEmpty() ? QStringLiteral("timeout") : specError));
        } else {
            p.say(QStringLiteral("  spec %1 (API %2)").arg(spec->sourceName, spec->apiVersion()));
            int pages = 0, okPages = 0, missing = 0, skipped = 0;
            QStringList failed;
            for (const SpecEndpoint &ep : spec->endpoints()) {
                if (ep.hidden || ep.menu.isEmpty() || !ep.methods.contains(QLatin1String("GET")) || !spec->supports(ep, model))
                    continue;
                if (ep.kind != SpecEndpoint::Collection && ep.kind != SpecEndpoint::Single && ep.kind != SpecEndpoint::Status)
                    continue;
                if (!ep.pathParams.isEmpty()) {
                    ++skipped; // nested sections need a parent entry picked first
                    continue;
                }
                ++pages;
                const ApiResult r = p.get(QStringLiteral("/api") + ep.path, 20000);
                if (r.ok) {
                    ++okPages;
                } else if (r.errorCode == 122 || r.httpStatus == 404) {
                    ++missing;
                } else {
                    failed << QStringLiteral("    %1  %2 -> HTTP %3 %4").arg(ep.menu.join(u'/'), ep.path).arg(r.httpStatus).arg(r.error);
                }
            }
            p.ok += okPages;
            p.warn += missing;
            p.fail += int(failed.size());
            p.say(QStringLiteral("  %1 endpoints read: %2 ok, %3 not on this router (code 122 / 404), %4 failed; %5 nested ones skipped")
                      .arg(pages)
                      .arg(okPages)
                      .arg(missing)
                      .arg(failed.size())
                      .arg(skipped));
            for (const QString &f : std::as_const(failed))
                p.say(f);
        }
    }

    // --- The pages themselves, rendered off screen with the router's data ------------------------
    if (!noPages) {
        p.say(QStringLiteral("\n== Page screenshots (%1)").arg(p.out.filePath(QStringLiteral("pages"))));
        struct Page {
            const char *name;
            std::function<QWidget *()> make;
            int waitMs;
        };
        RutosClient *c = &p.client;
        const QList<Page> pageList{
            {"overview", [c] { return new DashboardView(c); }, 6000},
            {"interfaces", [c] { return new InterfacesView(c); }, 7000},
            {"mobile", [c] { return new MobileView(c); }, 7000},
            {"wireless", [c] { return new JsonTableView(c, QLatin1String(Endpoints::Wireless)); }, 4000},
            {"gps", [c] { return new JsonTableView(c, QLatin1String(Endpoints::Gps)); }, 4000},
            {"clients", [c] { return new ClientsView(c); }, 5000},
            {"data-usage", [c] { return new UsageView(c); }, 6000},
            {"log", [c] { return new LogView(c); }, 6000},
            {"packages", [c] { return new PackagesView(c); }, 8000},
            {"backup-firmware", [c] { return new MaintenanceView(c); }, 8000},
            {"speed-test", [c] { return new SpeedTestView(c); }, 5000},
            {"ping", [c] {
                 auto *t = new ToolsView(c);
                 QTimer::singleShot(300, t, [t] { t->run(QStringLiteral("ping"), QStringLiteral("127.0.0.1")); });
                 return static_cast<QWidget *>(t);
             }, 9000},
        };
        for (const Page &pg : pageList) {
            QWidget *w = pg.make();
            w->setAttribute(Qt::WA_DontShowOnScreen);
            w->resize(1100, 720);
            w->show();
            wait(pg.waitMs);
            const QString file = p.out.filePath(QStringLiteral("pages/%1.png").arg(QLatin1String(pg.name)));
            w->grab().save(file);
            delete w;
            p.say(QStringLiteral("  %1").arg(QFileInfo(file).fileName()));
        }
    }

    p.say(QStringLiteral("\nSummary: %1 ok, %2 not available on this router, %3 failed").arg(p.ok).arg(p.warn).arg(p.fail));
    QFile rep(p.out.filePath(QStringLiteral("report.txt")));
    if (rep.open(QIODevice::WriteOnly | QIODevice::Text))
        rep.write(p.lines.join(u'\n').toUtf8() + '\n');
    std::printf("\nReport: %s\n", QDir::toNativeSeparators(QFileInfo(rep).absoluteFilePath()).toLocal8Bit().constData());
    return p.fail > 0 ? 3 : 0;
}
