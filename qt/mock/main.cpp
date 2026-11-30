// rutos-mock: a tiny fake RutOS 7.x API for developing TeltoBox without a router.
//   rutos-mock [--port 8080]         login: admin / admin01
// Connect from TeltoBox to "127.0.0.1:8080" with HTTPS unchecked.

#include "SpecMock.h"

#include <QCommandLineParser>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QCoreApplication>
#include <QDateTime>
#include <QHash>
#include <QHttpServer>
#include <QHttpServerRequest>
#include <QHttpServerResponder>
#include <QHttpServerResponse>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QRandomGenerator>
#include <QRegularExpression>
#include <QStandardPaths>
#include <QTcpServer>
#include <QTcpSocket>
#include <QCryptographicHash>
#include <QTimer>
#include <QUrlQuery>
#include <QUuid>

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <memory>
#include <numbers>

using Status = QHttpServerResponse::StatusCode;

namespace {
QHash<QString, QDateTime> g_tokens;
qint64 g_bootTime = QDateTime::currentSecsSinceEpoch();
double g_rsrp = -88, g_sinr = 12, g_rssi = -63, g_rsrq = -9;
quint64 g_rx = 1'250'000'000, g_tx = 310'000'000;
QString g_fwVersion = "RUTX_R_00.07.20";
const QString kServerFirmware = "RUTX_R_00.07.21";

QJsonObject fail(int code, const QString &msg, const QString &source = QString())
{
    return {{"success", false},
            {"errors", QJsonArray{QJsonObject{{"code", code}, {"error", msg}, {"source", source}, {"section", ""}}}}};
}

QJsonObject ok(const QJsonValue &data)
{
    return {{"success", true}, {"data", data}};
}

bool authorized(const QHttpServerRequest &req)
{
    const QByteArray auth = req.headers().value(QHttpHeaders::WellKnownHeader::Authorization).toByteArray();
    if (!auth.startsWith("Bearer "))
        return false;
    const QString token = QString::fromLatin1(auth.mid(7));
    const auto it = g_tokens.constFind(token);
    return it != g_tokens.constEnd() && it.value() > QDateTime::currentDateTimeUtc();
}

double walk(double &v, double step, double lo, double hi)
{
    v += (QRandomGenerator::global()->generateDouble() - 0.5) * step;
    v = std::clamp(v, lo, hi);
    return v;
}

// Same shape as RutOS 7.20 GET /system/device/status (OpenAPI spec v1.12).
QJsonObject deviceStatus()
{
    return {
        {"mnfinfo", QJsonObject{{"name", "RUTX11000000"}, {"serial", "1100123456"}, {"mac", "00:1E:42:11:22:33"},
                                {"macEth", "00:1E:42:11:22:34"}, {"hwver", "0202"}, {"batch", "0021"}, {"blver", "3.0"}}},
        {"static", QJsonObject{{"fw_version", g_fwVersion}, {"kernel", "5.15.167"}, {"system", "ARMv7 Processor"},
                               {"device_name", "RUTX11"}, {"model", "RUTX11"}, {"hostname", "Teltonika-RUTX11.com"},
                               {"cpu_count", 4}, {"fw_build_date", "2025-10-14 09:12:33"}, {"board_name", "teltonika,rutx"}}},
        {"features", QJsonObject{{"ipv6", true}}},
        {"board", QJsonObject{{"model", QJsonObject{{"id", "teltonika,rutx"}, {"platform", "IPQ40xx"}, {"name", "RUTX11"}}},
                              {"hwinfo", QJsonObject{{"wifi", true}, {"mobile", true}, {"dual_sim", true}, {"gps", true}}}}},
    };
}

// RutOS 7.20 GET /system/device/usage/status: memory in MB, load averages, uptime.
double g_ramUsed = 150, g_load = 0.4;
QJsonObject deviceUsage()
{
    const qint64 up = QDateTime::currentSecsSinceEpoch() - g_bootTime + 86400 * 3;
    const double used = walk(g_ramUsed, 6, 120, 230);
    const double load = walk(g_load, 0.3, 0.02, 3.5);
    return {
        {"memory", QJsonObject{{"ram_total", 245.5}, {"ram_used", used}, {"ram_free", 245.5 - used},
                               {"ram_percentage", used * 100.0 / 245.5}, {"ram_buffered", 8.4}, {"ram_shared", 0.3},
                               {"flash_total", 97.59}, {"flash_used", 6.2}, {"flash_free", 91.39}, {"flash_percentage", 6.35}}},
        {"uptime", QStringLiteral("%1d %2h").arg(up / 86400).arg((up % 86400) / 3600)},
        {"uptime_seconds", double(up)},
        {"loadavg", load},
        {"load", QJsonObject{{"min1", load}, {"min5", load * 0.8}, {"min15", load * 0.6}}},
        {"localtime", double(QDateTime::currentSecsSinceEpoch())},
    };
}

QJsonArray modems()
{
    return QJsonArray{QJsonObject{
        {"id", "1-1"},
        {"name", "Internal modem"},
        {"model", "EG06-E"},
        {"imei", "860000000000001"},
        {"iccid", "89000000000000000012"},
        {"state", "Connected"},
        {"operator", "Kyivstar"},
        {"conntype", "LTE"},
        {"band", "B3 (1800 MHz)"},
        {"rssi", qRound(walk(g_rssi, 3, -105, -51))},
        {"rsrp", qRound(walk(g_rsrp, 4, -125, -70))},
        {"rsrq", qRound(walk(g_rsrq, 1.5, -18, -4))},
        {"sinr", qRound(walk(g_sinr, 3, -5, 28))},
        {"temperature", 410 + QRandomGenerator::global()->bounded(20)},
        {"sim", 1},
        {"simstate", "Inserted"},
        {"cellid", "1A2B3C"},
    }};
}

QJsonArray interfaces()
{
    g_rx += QRandomGenerator::global()->bounded(50000, 900000);
    g_tx += QRandomGenerator::global()->bounded(10000, 200000);
    // RutOS 7.20 GET /interfaces/status shape (subset).
    return QJsonArray{
        QJsonObject{{"id", "lan"}, {"ifname", "br-lan"}, {"device", "br-lan"}, {"proto", "static"}, {"up", true},
                    {"is_up", true}, {"typename", "Bridge"}, {"ipaddrs", QJsonArray{"192.168.1.1/24"}},
                    {"rx_bytes", 98765432}, {"tx_bytes", 345678901}, {"uptime", 86400}},
        QJsonObject{{"id", "wan"}, {"ifname", "eth1"}, {"device", "eth1"}, {"proto", "dhcp"}, {"up", false},
                    {"is_up", false}, {"typename", "Ethernet"}, {"ipaddrs", QJsonArray{}}, {"rx_bytes", 0}, {"tx_bytes", 0}},
        QJsonObject{{"id", "mob1s1a1"}, {"ifname", "qmimux0"}, {"device", "qmimux0"}, {"proto", "wwan"}, {"up", true},
                    {"is_up", true}, {"typename", "Mobile"}, {"ipaddrs", QJsonArray{"10.71.23.145/30"}},
                    {"rx_bytes", double(g_rx)}, {"tx_bytes", double(g_tx)}, {"modem_id", "1-1"}},
    };
}

QJsonArray leases()
{
    return QJsonArray{
        QJsonObject{{"hostname", "laptop"}, {"ipaddr", "192.168.1.150"}, {"macaddr", "A4:C3:F0:11:22:33"}, {"expires", 41000}},
        QJsonObject{{"hostname", "camera-01"}, {"ipaddr", "192.168.1.151"}, {"macaddr", "BC:32:5F:44:55:66"}, {"expires", 38212}},
        QJsonObject{{"hostname", "plc"}, {"ipaddr", "192.168.1.160"}, {"macaddr", "00:0E:8C:77:88:99"}, {"expires", 12001}},
    };
}

QJsonObject gps()
{
    return {{"fix_status", "3D"}, {"latitude", 50.4501}, {"longitude", 30.5234}, {"altitude", 179},
            {"satellites", 9}, {"speed", 0}, {"accuracy", 1.1},
            {"timestamp", QDateTime::currentDateTimeUtc().toString(Qt::ISODate)}};
}

// --- Starlink extension (rut260-sdk: starlink-telemetry + vuci-app-starlink) ----------------
// Installed by default; removing the "starlink-telemetry" package in the Package Manager makes
// its endpoints answer like a router without it (404, code 122).
bool g_starlinkInstalled = true;
bool g_dishStowed = false;
qint64 g_dishBoot = QDateTime::currentSecsSinceEpoch() - 3 * 86400 - 5000;
QJsonObject g_starlinkCfg{{"id", "main"},           {"host", "192.168.100.1"}, {"port", "9200"},
                          {"web", "0"},             {"timeout", "3"},          {"monitor", "1"},
                          {"interval", "10"},       {"hook", ""},              {"sms_number", ""},
                          {"sms_events", "outage_start dish_unreachable"}};

// Every 90 s the mock dish has a 10 s "OBSTRUCTED" outage.
bool dishInOutage(qint64 now, qint64 *since = nullptr)
{
    const qint64 phase = now % 90;
    if (since)
        *since = now - (phase - 80);
    return phase >= 80;
}

double dishLatency(qint64 t)
{
    return 38 + 9 * std::sin(t / 23.0) + 4 * std::sin(t / 5.0);
}

QJsonObject starlinkStatus()
{
    const qint64 now = QDateTime::currentSecsSinceEpoch();
    qint64 since = 0;
    const bool outage = g_dishStowed || dishInOutage(now, &since);
    QJsonObject s{
        {"ok", true}, {"api_version", 29},
        {"device", QJsonObject{{"id", "ut01000000-00000000-00a1b2c3"}, {"hardware_version", "rev4_prod2"},
                               {"software_version", "2026.11.20.mr61234"}, {"country_code", "UA"},
                               {"utc_offset_s", 7200}, {"bootcount", 42}}},
        {"uptime_s", now - g_dishBoot},
        {"state", g_dishStowed ? "STOWED" : outage ? "OBSTRUCTED" : "CONNECTED"},
        {"pop_ping_latency_ms", outage ? 0.0 : dishLatency(now)},
        {"pop_ping_drop_rate", outage ? 1.0 : 0.004},
        {"downlink_throughput_bps", outage ? 0.0 : 18e6 + 9e6 * std::sin(now / 17.0)},
        {"uplink_throughput_bps", outage ? 0.0 : 2.5e6 + 1e6 * std::sin(now / 11.0)},
        {"seconds_to_first_nonempty_slot", 0},
        {"obstruction", QJsonObject{{"currently_obstructed", outage && !g_dishStowed}, {"fraction_obstructed", 0.0142},
                                    {"time_obstructed", 0.0021}, {"valid_s", 86000},
                                    {"avg_prolonged_obstruction_duration_s", 9.5},
                                    {"avg_prolonged_obstruction_interval_s", 3600}}},
        {"boresight_azimuth_deg", -4.2}, {"boresight_elevation_deg", 66.8},
        {"gps", QJsonObject{{"valid", true}, {"sats", 14}}},
        {"eth_speed_mbps", 1000}, {"mobility_class", "STATIONARY"}, {"class_of_service", "CONSUMER"},
        {"software_update_state", "IDLE"}, {"is_snr_above_noise_floor", !outage}, {"is_snr_persistently_low", false},
        {"stow_requested", g_dishStowed}, {"swupdate_reboot_ready", false},
        {"alerts", QJsonArray{"slow_ethernet_speeds_100"}},
        {"dish", QStringLiteral("%1:%2").arg(g_starlinkCfg.value("host").toString(), g_starlinkCfg.value("port").toString())},
        {"cached_age_s", now % 10},
    };
    s.insert("outage", outage ? QJsonValue(QJsonObject{{"cause", s.value("state")},
                                                       {"start_ns", double(since) * 1e9},
                                                       {"duration_s", double(now - since)}})
                              : QJsonValue(QJsonValue::Null));
    return s;
}

QJsonObject starlinkHistory()
{
    const qint64 now = QDateTime::currentSecsSinceEpoch();
    QJsonArray lat, drop, down, up;
    for (qint64 t = now - 299; t <= now; ++t) {
        const bool o = dishInOutage(t);
        lat.append(o ? QJsonValue(QJsonValue::Null) : QJsonValue(dishLatency(t)));
        drop.append(o ? 1.0 : 0.0);
        down.append(o ? 0.0 : 18e6 + 9e6 * std::sin(t / 17.0));
        up.append(o ? 0.0 : 2.5e6 + 1e6 * std::sin(t / 11.0));
    }
    return {{"ok", true}, {"current", now}, {"ring_size", 900}, {"samples", 300}, {"interval_s", 1},
            {"pop_ping_latency_ms", lat}, {"pop_ping_drop_rate", drop},
            {"downlink_throughput_bps", down}, {"uplink_throughput_bps", up}};
}

// 61x61 sky disc: clear everywhere except a "tree" to the north-east; no data outside the disc.
QJsonObject starlinkObstructionMap()
{
    constexpr int N = 61;
    QJsonArray snr;
    for (int r = 0; r < N; ++r)
        for (int c = 0; c < N; ++c) {
            const double dx = c - N / 2.0, dy = r - N / 2.0;
            const double d = std::hypot(dx, dy) / (N / 2.0);
            if (d > 1.0) {
                snr.append(-1);
                continue;
            }
            const double az = std::atan2(dx, -dy) * 180 / std::numbers::pi; // 0 = north, clockwise
            const bool tree = az > 25 && az < 60 && d > 0.55;
            snr.append(tree ? 0.1 : (r * 7 + c * 3) % 11 == 0 ? -1 : 0.95);
        }
    return {{"ok", true}, {"rows", N}, {"cols", N}, {"min_elevation_deg", 25}, {"max_theta_deg", 65},
            {"frame", "UT"}, {"snr", snr}};
}

QJsonObject starlinkEvents()
{
    const qint64 now = QDateTime::currentSecsSinceEpoch();
    QJsonArray list; // newest first, like the router API
    for (qint64 k = 0; k < 5; ++k) {
        const qint64 start = (now / 90 - k) * 90 + 80 - 90;
        list.append(QJsonObject{{"ts", start + 10}, {"event", "outage_end"}, {"detail", "OBSTRUCTED, 10s"}});
        list.append(QJsonObject{{"ts", start}, {"event", "outage_start"}, {"detail", "OBSTRUCTED"}});
    }
    list.append(QJsonObject{{"ts", now - 600}, {"event", "alert_on"}, {"detail", "slow_ethernet_speeds_100"}});
    list.append(QJsonObject{{"ts", now - 900}, {"event", "monitor_started"}, {"detail", "192.168.100.1:9200 every 10s"}});
    return {{"ok", true}, {"monitor", g_starlinkCfg.value("monitor").toString() != "0"}, {"events", list}};
}

QJsonArray g_packages = {
    QJsonObject{{"name", "starlink-telemetry"}, {"description", "Starlink dish telemetry (rut260-sdk)"},
                {"version", "1.1.0"}, {"installed_version", "1.1.0"}, {"size", "13190"}, {"installed_size", "18000"}},
    QJsonObject{{"name", "tlt_custom_pkg_wireguard"}, {"description", "WireGuard VPN"}, {"version", "7.20.1"},
                {"installed_version", "7.20"}, {"upgrade", true}, {"size", "143360"}, {"installed_size", "420000"}},
    QJsonObject{{"name", "tlt_custom_pkg_zerotier"}, {"description", "ZeroTier VPN"}, {"version", "7.20"},
                {"installed_version", ""}, {"size", "512000"}, {"installed_size", "1400000"}},
    QJsonObject{{"name", "tlt_custom_pkg_mqtt_broker"}, {"description", "MQTT Broker (Mosquitto)"}, {"version", "7.20"},
                {"installed_version", "7.20"}, {"size", "98304"}, {"installed_size", "260000"}},
    QJsonObject{{"name", "tlt_custom_pkg_docker"}, {"description", "Docker engine"}, {"version", "7.20"},
                {"installed_version", ""}, {"size", "23068672"}, {"installed_size", "61000000"}, {"reboot", true}},
    QJsonObject{{"name", "tlt_custom_pkg_modbus_serial"}, {"description", "Modbus serial client/server"}, {"version", "7.20"},
                {"installed_version", ""}, {"size", "61440"}, {"installed_size", "180000"}},
    QJsonObject{{"name", "tlt_custom_pkg_tailscale"}, {"description", "Tailscale VPN"}, {"version", "7.20"},
                {"installed_version", ""}, {"size", "9437184"}, {"installed_size", "26000000"}},
};

// Newest spec downloaded by TeltoBox (%APPDATA%/TeltoBox/TeltoBox/specs), or an explicit file.
QSharedPointer<ApiSpec> loadSpec(const QString &explicitFile)
{
    QString file = explicitFile;
    if (file.isEmpty()) {
        // TeltoBox's own cache (SpecProvider::cacheDir): %APPDATA%/TeltoBox/TeltoBox/specs on
        // Windows, ~/.local/share/TeltoBox/TeltoBox/specs on Linux.
        const QString org = QCoreApplication::organizationName(), name = QCoreApplication::applicationName();
        QCoreApplication::setOrganizationName("TeltoBox");
        QCoreApplication::setApplicationName("TeltoBox");
        QDir dir(QStandardPaths::writableLocation(QStandardPaths::AppDataLocation) + "/specs");
        QCoreApplication::setOrganizationName(org);
        QCoreApplication::setApplicationName(name);
        const auto list = dir.entryInfoList({"*_v*.json"}, QDir::Files, QDir::Time);
        if (!list.isEmpty())
            file = list.first().absoluteFilePath();
    }
    QFile f(file);
    if (file.isEmpty() || !f.open(QIODevice::ReadOnly))
        return {};
    QString error;
    auto spec = ApiSpec::fromJson(f.readAll(), &error);
    if (spec)
        spec->sourceName = QFileInfo(file).fileName();
    else
        std::fprintf(stderr, "invalid spec %s: %s\n", qPrintable(file), qPrintable(error));
    return spec;
}

// --- Diagnostics (busybox-like output) -----------------------------------------------------
QString pingOutput(const QString &host)
{
    auto *rng = QRandomGenerator::global();
    const bool dead = host.startsWith(QLatin1String("10.255.")) || host.contains(QLatin1String("unreachable"));
    const QString ip = host.at(0).isDigit()
                           ? host
                           : QStringLiteral("142.250.%1.%2").arg(rng->bounded(1, 250)).arg(rng->bounded(1, 250));
    QString out = QStringLiteral("PING %1 (%2): 56 data bytes\n").arg(host, ip);
    const int count = 5;
    int received = 0;
    double mn = 1e9, mx = 0, sum = 0;
    for (int i = 0; i < count; ++i) {
        if (dead || rng->bounded(100) < 4)
            continue;
        const double ms = 14.0 + rng->bounded(2600) / 100.0;
        out += QStringLiteral("64 bytes from %1: seq=%2 ttl=117 time=%3 ms\n").arg(ip).arg(i).arg(ms, 0, 'f', 3);
        ++received;
        mn = qMin(mn, ms);
        mx = qMax(mx, ms);
        sum += ms;
    }
    out += QStringLiteral("\n--- %1 ping statistics ---\n").arg(host);
    out += QStringLiteral("%1 packets transmitted, %2 packets received, %3% packet loss\n")
               .arg(count)
               .arg(received)
               .arg((count - received) * 100 / count);
    if (received)
        out += QStringLiteral("round-trip min/avg/max = %1/%2/%3 ms\n")
                   .arg(mn, 0, 'f', 3)
                   .arg(sum / received, 0, 'f', 3)
                   .arg(mx, 0, 'f', 3);
    return out;
}

QString tracerouteOutput(const QString &host)
{
    auto *rng = QRandomGenerator::global();
    QString out = QStringLiteral("traceroute to %1 (%1), 30 hops max, 46 byte packets\n").arg(host);
    const QStringList hops{"10.64.0.1", "172.16.12.1", "195.12.44.9", "72.14.215.85", "108.170.250.33", host};
    for (int i = 0; i < hops.size(); ++i) {
        if (i == 2) {
            out += QStringLiteral("%1  *  *  *\n").arg(i + 1, 2);
            continue;
        }
        const double base = 2.0 + i * 6.5;
        out += QStringLiteral("%1  %2  %3 ms  %4 ms  %5 ms\n")
                   .arg(i + 1, 2)
                   .arg(hops[i])
                   .arg(base + rng->bounded(300) / 100.0, 0, 'f', 3)
                   .arg(base + rng->bounded(300) / 100.0, 0, 'f', 3)
                   .arg(base + rng->bounded(300) / 100.0, 0, 'f', 3);
    }
    return out;
}

QString nslookupOutput(const QString &host)
{
    return QStringLiteral("Server:\t\t127.0.0.1\nAddress:\t127.0.0.1:53\n\nNon-authoritative answer:\n"
                          "Name:\t%1\nAddress: 142.250.74.46\n\nName:\t%1\nAddress: 2a00:1450:400f:80c::200e\n")
        .arg(host);
}

// --- Events log ------------------------------------------------------------------------------
QJsonArray g_events;
int g_eventId = 0;

void addEvent(const QDateTime &when, const QString &group, const QString &type, const QString &sender,
              const QString &text)
{
    g_events.append(QJsonObject{{"id", ++g_eventId},
                                {"date", when.toString("yyyy-MM-dd HH:mm:ss")},
                                {"group", group},
                                {"type", type},
                                {"event_type", sender},
                                {"event", text}});
}

void randomEvent(const QDateTime &when)
{
    struct Tpl {
        const char *group, *type, *sender, *text;
    };
    static const Tpl tpls[] = {
        {"system", "info", "Startup", "Router started"},
        {"system", "warning", "Watchdog", "CPU load is high (95%)"},
        {"system", "info", "Config", "Configuration changed: network"},
        {"events", "info", "Mobile data", "Mobile data connected (mob1s1a1)"},
        {"events", "warning", "Mobile data", "Mobile data disconnected (mob1s1a1)"},
        {"events", "info", "SIM switch", "SIM 1 is in use"},
        {"events", "error", "Mobile", "Signal lost on modem 1-1"},
        {"connections", "info", "WebUI", "User admin logged in from 192.168.1.10"},
        {"connections", "warning", "SSH", "Bad password attempt from 192.168.1.77"},
        {"connections", "info", "SSH", "User root logged in from 192.168.1.10"},
        {"network", "info", "DHCP", "Lease 192.168.1.142 given to 3c:22:fb:10:aa:01"},
        {"network", "info", "WAN", "WAN failover: switched to mob1s1a1"},
        {"network", "error", "Ping reboot", "Ping to 8.8.8.8 failed"},
    };
    const Tpl &t = tpls[QRandomGenerator::global()->bounded(int(std::size(tpls)))];
    addEvent(when, t.group, t.type, t.sender, t.text);
}

void seedEvents()
{
    QDateTime when = QDateTime::currentDateTime().addSecs(-6 * 3600);
    for (int i = 0; i < 240; ++i) {
        when = when.addSecs(QRandomGenerator::global()->bounded(20, 80));
        randomEvent(when);
    }
}

QJsonArray queryEvents(const QString &group, const QUrlQuery &q)
{
    QList<QJsonObject> rows;
    const QString search = q.queryItemValue("search", QUrl::FullyDecoded);
    for (const QJsonValue &v : std::as_const(g_events)) {
        const QJsonObject e = v.toObject();
        if (!group.isEmpty() && e.value("group").toString() != group)
            continue;
        if (!search.isEmpty()) {
            bool hit = false;
            for (auto it = e.begin(); it != e.end() && !hit; ++it)
                hit = it.value().toVariant().toString().contains(search, Qt::CaseInsensitive);
            if (!hit)
                continue;
        }
        QJsonObject out = e;
        if (!group.isEmpty())
            out.remove("group"); // the per-group endpoint has no group field
        rows << out;
    }
    const QString sortby = q.queryItemValue("sortby");
    const bool desc = q.queryItemValue("orderby") == QLatin1String("desc");
    if (!sortby.isEmpty())
        std::stable_sort(rows.begin(), rows.end(), [&](const QJsonObject &a, const QJsonObject &b) {
            const QJsonValue va = a.value(sortby), vb = b.value(sortby);
            const bool less = va.isDouble() ? va.toDouble() < vb.toDouble() : va.toString() < vb.toString();
            const bool greater = va.isDouble() ? va.toDouble() > vb.toDouble() : va.toString() > vb.toString();
            return desc ? greater : less;
        });
    const int offset = q.queryItemValue("offset").toInt();
    const int limit = q.hasQueryItem("limit") ? q.queryItemValue("limit").toInt() : int(rows.size());
    QJsonArray arr;
    for (int i = offset; i < rows.size() && arr.size() < limit; ++i)
        arr.append(rows[i]);
    return arr;
}

// --- SMS inbox ---------------------------------------------------------------------------------
QJsonArray g_sms;
int g_smsId = 0;

void addSms(const QDateTime &when, const QString &sender, const QString &text, bool unread)
{
    g_sms.append(QJsonObject{{"id", QString::number(g_smsId++)},
                             {"modem_id", "1-1"},
                             {"sender", sender},
                             {"date", when.toString("yyyy-MM-dd HH:mm:ss")},
                             {"status", unread ? "unread" : "read"},
                             {"message", text}});
}

void seedSms()
{
    const QDateTime now = QDateTime::currentDateTime();
    addSms(now.addDays(-3), "+380671112233", "Router check: all good on site 4.", false);
    addSms(now.addDays(-2), "Kyivstar", "Your balance is 152.40 UAH. Data package: 18.2 GB left until 30.11.", false);
    addSms(now.addDays(-1), "+380501234567", "Hi! Can you reboot the camera on the gate?", false);
    addSms(now.addSecs(-5400), "Kyivstar", "Пакет 25 ГБ активовано. Дякуємо, що ви з нами!", true);
    addSms(now.addSecs(-600), "+380671112233", "ping", true);
}

void randomSms()
{
    static const char *texts[] = {"Status?", "Gate opened at 08:12", "Power restored", "Thanks, all OK now"};
    addSms(QDateTime::currentDateTime(), "+380501234567",
           texts[QRandomGenerator::global()->bounded(int(std::size(texts)))], true);
}

// --- Data usage -------------------------------------------------------------------------------
QJsonArray dataUsage(const QString &interval, const QString &source)
{
    // Deterministic per source, so the numbers do not jump on every reload.
    QRandomGenerator rng(uint(qHash(source + interval)));
    const QDateTime now = QDateTime::currentDateTime();
    QJsonArray out;
    auto entry = [&](const QDateTime &t, double scale) {
        const double rx = (20 + rng.bounded(180)) * scale * 1024 * 1024;
        const double tx = rx * (0.08 + rng.bounded(20) / 100.0);
        out.append(QJsonArray{double(t.toSecsSinceEpoch()), std::floor(rx), std::floor(tx)});
    };
    const double share = source.contains(QLatin1String("sim/2")) ? 0.15 : 1.0;
    if (interval == QLatin1String("day")) {
        const QDateTime start(now.date(), QTime(now.time().hour(), 0));
        for (int h = 23; h >= 0; --h)
            entry(start.addSecs(-3600 * h), share * 0.12);
    } else if (interval == QLatin1String("week") || interval == QLatin1String("month")) {
        const int days = interval == QLatin1String("week") ? 7 : 30;
        for (int d = days - 1; d >= 0; --d)
            entry(QDateTime(now.date().addDays(-d), QTime(0, 0)), share * 2.4);
    } else if (interval == QLatin1String("total")) {
        for (int m = 11; m >= 0; --m)
            entry(QDateTime(QDate(now.date().year(), now.date().month(), 1).addMonths(-m), QTime(0, 0)), share * 70);
    }
    return out;
}

// --- Backup / firmware (stateful) --------------------------------------------------------
QTcpServer *g_tcp = nullptr;
QObject *g_http = nullptr;
quint16 g_port = 8080;
QString g_defaultBackup = "-";   // date of the user's default config
bool g_backupReady = false;      // generate called
bool g_backupEncrypted = false;
bool g_backupUploaded = false;
qint64 g_scanStart = 0;
QJsonArray g_scanDevices;
QString g_speedUrl;
qint64 g_speedStart = 0;
QJsonObject g_fwImage;           // uploaded / downloaded firmware check, empty = none
qint64 g_fotaStart = 0;          // ms since epoch, 0 = no download
bool g_fotaCancelled = false;

QString fakeHash(const QByteArray &seed, QCryptographicHash::Algorithm a)
{
    return QString::fromLatin1(QCryptographicHash::hash(seed, a).toHex());
}

// The router "restarts": stops answering for a few seconds, then forgets all sessions.
void simulateRestart(const char *why)
{
    if (!g_tcp)
        return;
    int secs = 8;
    if (qEnvironmentVariableIsSet("RUTOS_MOCK_RESTART_SECS"))
        secs = qMax(0, qEnvironmentVariableIntValue("RUTOS_MOCK_RESTART_SECS"));
    std::printf("restart (%s): down for %d s\n", why, secs);
    std::fflush(stdout);
    if (secs == 0)
        return;
    QTimer::singleShot(400, [secs] { // let the answer go out first
        g_tcp->close();
        QList<QTcpSocket *> socks = g_tcp->findChildren<QTcpSocket *>();
        if (g_http)
            socks += g_http->findChildren<QTcpSocket *>();
        for (QTcpSocket *s : socks)
            s->abort();
        g_tokens.clear();
        QTimer::singleShot(secs * 1000, [] {
            g_bootTime = QDateTime::currentSecsSinceEpoch();
            g_tcp->listen(QHostAddress::Any, g_port);
            std::printf("restart: back\n");
            std::fflush(stdout);
        });
    });
}

// multipart/form-data: plain fields + the first file part.
QByteArray multipartFile(const QHttpServerRequest &req, QHash<QString, QString> *fields, QString *fileName)
{
    const QByteArray ct = req.headers().value(QHttpHeaders::WellKnownHeader::ContentType).toByteArray();
    const qsizetype b = ct.indexOf("boundary=");
    if (b < 0)
        return {};
    QByteArray boundary = ct.mid(b + 9);
    if (boundary.startsWith('"'))
        boundary = boundary.mid(1, boundary.indexOf('"', 1) - 1);
    const QByteArray sep = "--" + boundary;
    const QByteArray body = req.body();
    QByteArray file;
    qsizetype pos = body.indexOf(sep);
    while (pos >= 0) {
        pos += sep.size();
        if (body.mid(pos, 2) == "--")
            break;
        const qsizetype headEnd = body.indexOf("\r\n\r\n", pos);
        const qsizetype next = body.indexOf(sep, headEnd);
        if (headEnd < 0 || next < 0)
            break;
        const QByteArray head = body.mid(pos, headEnd - pos);
        QByteArray content = body.mid(headEnd + 4, next - headEnd - 4);
        if (content.endsWith("\r\n"))
            content.chop(2);
        static const QRegularExpression nameRe(QStringLiteral(R"re(name="([^"]*)")re"));
        static const QRegularExpression fileRe(QStringLiteral(R"re(filename="([^"]*)")re"));
        const QString h = QString::fromUtf8(head);
        const auto fm = fileRe.match(h);
        if (fm.hasMatch()) {
            if (file.isNull()) {
                file = content;
                if (fileName)
                    *fileName = fm.captured(1);
            }
        } else if (fields) {
            fields->insert(nameRe.match(h).captured(1), QString::fromUtf8(content));
        }
        pos = next;
    }
    return file;
}

// "RUTX_R_00.07.21" > "RUTX_R_00.07.20.3"?
bool versionNewer(const QString &a, const QString &b)
{
    static const QRegularExpression num(QStringLiteral(R"(\d+)"));
    QList<int> x, y;
    for (auto it = num.globalMatch(a); it.hasNext();)
        x << it.next().captured().toInt();
    for (auto it = num.globalMatch(b); it.hasNext();)
        y << it.next().captured().toInt();
    for (int i = 0; i < qMax(x.size(), y.size()); ++i) {
        const int p = i < x.size() ? x[i] : 0, q = i < y.size() ? y[i] : 0;
        if (p != q)
            return p > q;
    }
    return false;
}

QJsonObject imageCheck(const QByteArray &image, const QString &version)
{
    const bool valid = image.size() >= 64 && !image.startsWith("BAD");
    const bool hw = valid && !image.contains("RUT9");
    QJsonObject o{{"valid", valid ? "1" : "0"},
                  {"hw_support", hw ? "1" : "0"},
                  {"authorized", "1"},
                  {"passwd_warning", "0"},
                  {"md5", fakeHash(image, QCryptographicHash::Md5)},
                  {"sha256", fakeHash(image, QCryptographicHash::Sha256)},
                  {"size", QString::number(image.size())},
                  {"newer", versionNewer(version, g_fwVersion) ? "1" : "0"},
                  {"allow_backup", "1"},
                  {"message_code", valid ? (hw ? "" : "hw_not_supported") : "invalid_image"},
                  {"fw_version", valid ? version : ""}};
    return o;
}

using Handler = QJsonObject (*)();

void addGet(QHttpServer &server, const QString &path, Handler h)
{
    server.route(path, QHttpServerRequest::Method::Get, [h](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(h());
    });
}
} // namespace

int main(int argc, char *argv[])
{
    QCoreApplication app(argc, argv);
    QCommandLineParser cli;
    cli.addHelpOption();
    QCommandLineOption portOpt({"p", "port"}, "Listen port", "port", "8080");
    cli.addOption(portOpt);
    QCommandLineOption specOpt("spec", "RutOS API spec JSON (default: newest in TeltoBox's spec cache)", "file");
    cli.addOption(specOpt);
    cli.process(app);
    const quint16 port = cli.value(portOpt).toUShort();

    QHttpServer server;

    server.route("/api/login", QHttpServerRequest::Method::Post, [](const QHttpServerRequest &req) {
        const QJsonObject body = QJsonDocument::fromJson(req.body()).object();
        if (body.value("username").toString() != "admin" || body.value("password").toString() != "admin01")
            return QHttpServerResponse(fail(120, "Unauthorized access"), Status::Unauthorized);
        const QString token = QUuid::createUuid().toString(QUuid::Id128);
        g_tokens.insert(token, QDateTime::currentDateTimeUtc().addSecs(299));
        return QHttpServerResponse(ok(QJsonObject{{"username", "admin"}, {"token", token}, {"expires", 299}}));
    });
    server.route("/api/logout", QHttpServerRequest::Method::Post, [](const QHttpServerRequest &req) {
        const QByteArray auth = req.headers().value(QHttpHeaders::WellKnownHeader::Authorization).toByteArray();
        g_tokens.remove(QString::fromLatin1(auth.mid(7)));
        return QHttpServerResponse(ok(QJsonObject{{"response", "Logged out"}}));
    });
    server.route("/api/system/actions/reboot", QHttpServerRequest::Method::Post,
                 [](const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     std::printf("reboot requested\n");
                     g_bootTime = QDateTime::currentSecsSinceEpoch();
                     simulateRestart("reboot");
                     return QHttpServerResponse(ok(QJsonObject{}));
                 });

    addGet(server, "/api/system/device/status", [] { return ok(deviceStatus()); });
    addGet(server, "/api/system/device/usage/status", [] { return ok(deviceUsage()); });
    addGet(server, "/api/modems/status", [] { return ok(modems()); });
    addGet(server, "/api/interfaces/status", [] { return ok(interfaces()); });
    addGet(server, "/api/dhcp/leases/ipv4/status", [] { return ok(leases()); });
    addGet(server, "/api/gps/position/status", [] { return ok(gps()); });

    // --- Starlink extension -----------------------------------------------------------------
    {
        const auto notInstalled = [] {
            return QHttpServerResponse(fail(122, "Endpoint not implemented", "Request"), Status::NotFound);
        };
        server.route("/api/starlink/<arg>", QHttpServerRequest::Method::Get,
                     [notInstalled](const QString &what, const QHttpServerRequest &req) {
                         if (!authorized(req))
                             return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                         if (!g_starlinkInstalled)
                             return notInstalled();
                         if (what == QLatin1String("status"))
                             return QHttpServerResponse(ok(starlinkStatus()));
                         if (what == QLatin1String("history"))
                             return QHttpServerResponse(ok(starlinkHistory()));
                         if (what == QLatin1String("obstruction_map"))
                             return QHttpServerResponse(ok(starlinkObstructionMap()));
                         if (what == QLatin1String("events"))
                             return QHttpServerResponse(ok(starlinkEvents()));
                         return notInstalled();
                     });
        server.route("/api/starlink/actions/<arg>", QHttpServerRequest::Method::Post,
                     [notInstalled](const QString &action, const QHttpServerRequest &req) {
                         if (!authorized(req))
                             return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                         if (!g_starlinkInstalled)
                             return notInstalled();
                         if (action == QLatin1String("stow") || action == QLatin1String("unstow"))
                             g_dishStowed = action == QLatin1String("stow");
                         else if (action == QLatin1String("reboot"))
                             g_dishBoot = QDateTime::currentSecsSinceEpoch();
                         else
                             return notInstalled();
                         std::printf("starlink %s\n", qPrintable(action));
                         return QHttpServerResponse(ok(QJsonObject{{"ok", true}, {"action", action}}));
                     });
        const auto config = [notInstalled](const QHttpServerRequest &req) {
            if (!authorized(req))
                return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
            if (!g_starlinkInstalled)
                return notInstalled();
            if (req.method() == QHttpServerRequest::Method::Put) {
                const QJsonObject data = QJsonDocument::fromJson(req.body()).object().value("data").toObject();
                const int port = data.value("port").toString(g_starlinkCfg.value("port").toString()).toInt();
                if (port < 1 || port > 65535)
                    return QHttpServerResponse(fail(202, "Port must be 1-65535", "port"), Status::UnprocessableEntity);
                for (auto it = data.begin(); it != data.end(); ++it)
                    if (it.key() != QLatin1String("id"))
                        g_starlinkCfg.insert(it.key(), it.value());
            }
            return QHttpServerResponse(ok(g_starlinkCfg));
        };
        server.route("/api/starlink_c/config/main", QHttpServerRequest::Method::Get, config);
        server.route("/api/starlink_c/config/main", QHttpServerRequest::Method::Put, config);
    }

    // --- Package manager (stateful, so install / remove can be tried) ---------------------
    server.route("/api/package_manager/all_packages/status", QHttpServerRequest::Method::Get,
                 [](const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     return QHttpServerResponse(ok(g_packages));
                 });
    server.route("/api/package_manager/actions/<arg>", QHttpServerRequest::Method::Post,
                 [](const QString &action, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     if (action == QLatin1String("upload_package"))
                         return QHttpServerResponse(ok(QJsonArray{QJsonObject{{"name", "tlt_custom_pkg_demo"}, {"version", "1.0"}}}));
                     const QString name = QJsonDocument::fromJson(req.body()).object().value("data").toObject().value("package").toString();
                     for (int i = 0; i < g_packages.size(); ++i) {
                         QJsonObject p = g_packages.at(i).toObject();
                         if (p.value("name").toString() != name)
                             continue;
                         if (action == QLatin1String("install_package") || action == QLatin1String("update_package")) {
                             p.insert("installed_version", p.value("version"));
                             p.insert("upgrade", false);
                         } else if (action == QLatin1String("remove_package")) {
                             p.insert("installed_version", "");
                         }
                         g_packages[i] = p;
                         if (name == QLatin1String("starlink-telemetry"))
                             g_starlinkInstalled = action != QLatin1String("remove_package");
                         std::printf("package %s: %s\n", qPrintable(action), qPrintable(name));
                         return QHttpServerResponse(ok(p));
                     }
                     if (name == QLatin1String("tlt_custom_pkg_demo")) {
                         g_packages.append(QJsonObject{{"name", name}, {"version", "1.0"}, {"installed_version", "1.0"},
                                                       {"description", "Package installed from a file"}, {"size", "20480"}});
                         return QHttpServerResponse(ok(g_packages.last()));
                     }
                     return QHttpServerResponse(fail(104, "Package not found", "package"), Status::NotFound);
                 });

    // --- Diagnostics + events log --------------------------------------------------------------
    server.route("/api/diagnostics/actions/<arg>", QHttpServerRequest::Method::Post,
                 [](const QString &tool, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     const QString host = QJsonDocument::fromJson(req.body())
                                              .object()
                                              .value("data")
                                              .toObject()
                                              .value("host")
                                              .toString()
                                              .trimmed();
                     if (host.isEmpty() || host.contains(u' '))
                         return QHttpServerResponse(fail(202, "Invalid host", "host"), Status::UnprocessableEntity);
                     QString out;
                     if (tool == QLatin1String("ping"))
                         out = pingOutput(host);
                     else if (tool == QLatin1String("traceroute"))
                         out = tracerouteOutput(host);
                     else if (tool == QLatin1String("nslookup"))
                         out = nslookupOutput(host);
                     else
                         return QHttpServerResponse(fail(122, "Endpoint not implemented"), Status::NotFound);
                     std::printf("%s %s\n", qPrintable(tool), qPrintable(host));
                     std::fflush(stdout);
                     return QHttpServerResponse(ok(QJsonObject{{"response", out}}));
                 });
    seedEvents();
    auto *eventTimer = new QTimer(&app);
    QObject::connect(eventTimer, &QTimer::timeout, [] { randomEvent(QDateTime::currentDateTime()); });
    eventTimer->start(7000);
    server.route("/api/events_log/config", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(ok(queryEvents(QString(), QUrlQuery(req.url()))));
    });
    server.route("/api/events_log/config/<arg>", QHttpServerRequest::Method::Get,
                 [](const QString &group, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     static const QStringList groups{"system", "events", "connections", "network"};
                     if (!groups.contains(group))
                         return QHttpServerResponse(fail(104, "Unknown log type", "event_type"), Status::NotFound);
                     return QHttpServerResponse(ok(queryEvents(group, QUrlQuery(req.url()))));
                 });

    // --- SMS + data usage ----------------------------------------------------------------------
    seedSms();
    auto *smsTimer = new QTimer(&app);
    QObject::connect(smsTimer, &QTimer::timeout, [] { randomSms(); });
    smsTimer->start(90000);
    server.route("/api/messages/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(ok(g_sms));
    });
    server.route("/api/messages/modem/<arg>/sms/<arg>/status", QHttpServerRequest::Method::Get,
                 [](const QString &modem, const QString &id, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     for (int i = 0; i < g_sms.size(); ++i) {
                         QJsonObject m = g_sms[i].toObject();
                         if (m.value("modem_id").toString() == modem && m.value("id").toString() == id) {
                             m.insert("status", "read"); // reading marks it read, like the router
                             g_sms[i] = m;
                             return QHttpServerResponse(ok(m));
                         }
                     }
                     return QHttpServerResponse(fail(104, "Message not found", "sms_id"), Status::NotFound);
                 });
    server.route("/api/messages/storage/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(ok(QJsonArray{QJsonObject{{"used", QString::number(g_sms.size())},
                                                            {"total", "30"},
                                                            {"storage_id", "SM"},
                                                            {"alt_used", "0"},
                                                            {"alt_total", "255"},
                                                            {"alt_storage_id", "ME"},
                                                            {"sim_inserted", "1"},
                                                            {"modem_id", "1-1"},
                                                            {"modem_type", "Internal"}}}));
    });
    server.route("/api/messages/actions/send", QHttpServerRequest::Method::Post, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        const QJsonObject d = QJsonDocument::fromJson(req.body()).object().value("data").toObject();
        static const QRegularExpression phone(QStringLiteral(R"(^\+?[0-9]{5,15}$)"));
        if (!phone.match(d.value("number").toString()).hasMatch())
            return QHttpServerResponse(fail(202, "Phone number is not valid", "number"), Status::UnprocessableEntity);
        if (d.value("modem").toString() != QLatin1String("1-1"))
            return QHttpServerResponse(fail(202, "Modem not found", "modem"), Status::UnprocessableEntity);
        const QString text = d.value("message").toString();
        if (text.isEmpty())
            return QHttpServerResponse(fail(202, "Message is empty", "message"), Status::UnprocessableEntity);
        bool ascii = true;
        for (QChar c : text)
            ascii &= c.unicode() < 128;
        const int per = ascii ? 153 : 67;
        const int parts = text.size() <= (ascii ? 160 : 70) ? 1 : int((text.size() + per - 1) / per);
        std::printf("sms to %s (%d parts): %s\n", qPrintable(d.value("number").toString()), parts, qPrintable(text));
        std::fflush(stdout);
        return QHttpServerResponse(ok(QJsonObject{{"sms_used", parts}}));
    });
    server.route("/api/messages/actions/remove_messages", QHttpServerRequest::Method::Post,
                 [](const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     const QJsonObject d = QJsonDocument::fromJson(req.body()).object().value("data").toObject();
                     const QString modem = d.value("modem_id").toString();
                     QStringList ids;
                     for (const QJsonValue &v : d.value("sms_id").toArray())
                         ids << v.toVariant().toString();
                     for (int i = int(g_sms.size()) - 1; i >= 0; --i) {
                         const QJsonObject m = g_sms[i].toObject();
                         if (m.value("modem_id").toString() == modem && ids.contains(m.value("id").toString()))
                             g_sms.removeAt(i);
                     }
                     return QHttpServerResponse(ok(QJsonObject{{"response", "Messages removed"}}));
                 });
    static const QStringList kIntervals{"day", "week", "month", "total", "custom"};
    server.route("/api/data_usage/<arg>/status", QHttpServerRequest::Method::Get,
                 [](const QString &interval, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     if (!kIntervals.contains(interval))
                         return QHttpServerResponse(fail(202, "Invalid interval", "interval"), Status::UnprocessableEntity);
                     return QHttpServerResponse(ok(dataUsage(interval, "all")));
                 });
    server.route("/api/data_usage/<arg>/modem/<arg>/status", QHttpServerRequest::Method::Get,
                 [](const QString &interval, const QString &modem, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     if (modem != QLatin1String("1-1"))
                         return QHttpServerResponse(fail(104, "Modem not found", "modem_id"), Status::NotFound);
                     return QHttpServerResponse(ok(dataUsage(interval, "modem/" + modem)));
                 });
    server.route("/api/data_usage/<arg>/modem/<arg>/sim/<arg>/status", QHttpServerRequest::Method::Get,
                 [](const QString &interval, const QString &modem, const QString &sim, const QHttpServerRequest &req) {
                     if (!authorized(req))
                         return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
                     if (modem != QLatin1String("1-1") || (sim != QLatin1String("1") && sim != QLatin1String("2")))
                         return QHttpServerResponse(fail(104, "SIM not found", "sim_id"), Status::NotFound);
                     return QHttpServerResponse(ok(dataUsage(interval, "modem/" + modem + "/sim/" + sim)));
                 });

    // --- Backup ------------------------------------------------------------------------------
    server.route("/api/backup/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(ok(QJsonObject{{"date", g_defaultBackup},
                                                  {"sha256", g_defaultBackup == "-" ? "-" : fakeHash(g_defaultBackup.toUtf8(), QCryptographicHash::Sha256)},
                                                  {"md5", g_defaultBackup == "-" ? "-" : fakeHash(g_defaultBackup.toUtf8(), QCryptographicHash::Md5)}}));
    });
    server.route("/api/backup/actions/<arg>", QHttpServerRequest::Method::Post,
                 [](const QString &action, const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        const QJsonObject d = QJsonDocument::fromJson(req.body()).object().value("data").toObject();
        if (action == "generate") {
            g_backupEncrypted = d.value("encrypt").toString() == "1";
            if (g_backupEncrypted && d.value("password").toString().isEmpty())
                return QHttpServerResponse(fail(202, "Password is required", "password"), Status::UnprocessableEntity);
            g_backupReady = true;
            const QByteArray seed = QDateTime::currentDateTime().toString().toUtf8();
            return QHttpServerResponse(ok(QJsonObject{{"sha256", fakeHash(seed, QCryptographicHash::Sha256)},
                                                      {"md5", fakeHash(seed, QCryptographicHash::Md5)}}));
        }
        if (action == "download") {
            if (!g_backupReady)
                return QHttpServerResponse(fail(122, "Backup not found.", "Request"), Status::NotFound);
            g_backupReady = false;
            QByteArray data = g_backupEncrypted ? QByteArray("7z\xbc\xaf\x27\x1c\x00\x04", 8)
                                                : QByteArray("\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03", 10);
            for (int i = 0; i < 4096; ++i)
                data.append(char(QRandomGenerator::global()->bounded(256)));
            const QString name = QStringLiteral("backup-RUTX11-%1%2")
                                     .arg(QDate::currentDate().toString("yyyy-MM-dd"),
                                          g_backupEncrypted ? ".7z" : ".tar.gz");
            QHttpServerResponse resp(QByteArray(g_backupEncrypted ? "application/x-zip-compressed" : "application/x-targz"), data);
            QHttpHeaders h = resp.headers();
            h.append("Content-Disposition", QStringLiteral("attachment; filename=\"%1\"").arg(name).toLatin1());
            resp.setHeaders(std::move(h));
            return resp;
        }
        if (action == "upload") {
            QHash<QString, QString> fields;
            const QByteArray file = multipartFile(req, &fields, nullptr);
            const bool gz = file.startsWith("\x1f\x8b"), sevenZ = file.startsWith("7z\xbc\xaf");
            if (file.isEmpty() || (!gz && !sevenZ))
                return QHttpServerResponse(fail(202, "Invalid backup file", "file"), Status::UnprocessableEntity);
            if (sevenZ && fields.value("password").isEmpty())
                return QHttpServerResponse(fail(202, "Password is required for an encrypted backup", "password"),
                                           Status::UnprocessableEntity);
            g_backupUploaded = true;
            return QHttpServerResponse(ok(QJsonObject{{"sha256", fakeHash(file, QCryptographicHash::Sha256)},
                                                      {"md5", fakeHash(file, QCryptographicHash::Md5)}}));
        }
        if (action == "apply") {
            if (!g_backupUploaded)
                return QHttpServerResponse(fail(202, "No backup uploaded", "file"), Status::UnprocessableEntity);
            g_backupUploaded = false;
            simulateRestart("backup restore");
            return QHttpServerResponse(ok(QJsonObject{{"lan_ipv4", "192.168.1.1"}, {"lan_ipv6", "fd3b:de7b:3f52::1"},
                                                      {"http_port", "80"}, {"https_port", "443"}}));
        }
        if (action == "delete") {
            g_backupUploaded = false;
            return QHttpServerResponse(ok(QJsonObject{{"sha256", "-"}, {"md5", "-"}}));
        }
        if (action == "create_default") {
            g_defaultBackup = QDateTime::currentDateTime().toString("yyyy-MM-dd HH:mm:ss");
            return QHttpServerResponse(ok(QJsonObject{{"response", "Default backup created"}}));
        }
        if (action == "remove_default") {
            g_defaultBackup = "-";
            return QHttpServerResponse(ok(QJsonObject{{"response", "Default backup removed"}}));
        }
        return QHttpServerResponse(fail(122, "Endpoint not implemented"), Status::NotFound);
    });

    // --- Firmware ----------------------------------------------------------------------------
    server.route("/api/firmware/device/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(ok(QJsonObject{{"version", g_fwVersion}, {"kernel_version", "5.15.167"},
                                                  {"build_date", "2025-10-14 09:12:33"}}));
    });
    server.route("/api/firmware/device/updates/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        const bool latest = !versionNewer(kServerFirmware, g_fwVersion);
        return QHttpServerResponse(ok(QJsonObject{{"device", QJsonObject{{"version", latest ? "newest" : kServerFirmware},
                                                                          {"size", latest ? "0" : "23068672"},
                                                                          {"stable_version", "RUTX_R_00.07.20"},
                                                                          {"stable_size", "22544384"}}}}));
    });
    server.route("/api/firmware/device/progress/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        if (g_fotaStart == 0)
            return QHttpServerResponse(ok(QJsonObject{{"percents", "0"}, {"process", g_fotaCancelled ? "cancelled" : "idle"}}));
        const qint64 ms = QDateTime::currentMSecsSinceEpoch() - g_fotaStart;
        const int p = int(qMin<qint64>(100, ms / 40)); // 4 s
        if (p >= 100 && g_fwImage.isEmpty()) {
            QByteArray image("FOTA " + kServerFirmware.toLatin1());
            image.append(QByteArray(4096, 'x'));
            g_fwImage = imageCheck(image, kServerFirmware);
        }
        return QHttpServerResponse(ok(QJsonObject{{"percents", QString::number(p)},
                                                  {"process", p >= 100 ? "done" : "downloading"}}));
    });
    server.route("/api/firmware/actions/<arg>", QHttpServerRequest::Method::Post,
                 [](const QString &action, const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        if (action == "fota_download") {
            g_fwImage = {};
            g_fotaCancelled = false;
            g_fotaStart = QDateTime::currentMSecsSinceEpoch();
            return QHttpServerResponse(ok(QJsonObject{}));
        }
        if (action == "fota_cancel") {
            g_fotaStart = 0;
            g_fotaCancelled = true;
            return QHttpServerResponse(ok(QJsonObject{}));
        }
        if (action == "upload_device_firmware") {
            QString name;
            const QByteArray file = multipartFile(req, nullptr, &name);
            if (file.isEmpty())
                return QHttpServerResponse(fail(202, "No firmware file", "file"), Status::UnprocessableEntity);
            static const QRegularExpression ver(QStringLiteral(R"(RUT[A-Z0-9]*_R_\d+\.\d+\.\d+(?:\.\d+)?)"));
            const auto m = ver.match(QString::fromLatin1(file.left(256)));
            g_fotaStart = 0;
            g_fwImage = imageCheck(file, m.hasMatch() ? m.captured() : "RUTX_R_00.07.21");
            return QHttpServerResponse(ok(g_fwImage));
        }
        if (action == "verify") {
            if (g_fwImage.isEmpty())
                return QHttpServerResponse(fail(202, "Firmware image not found", "file"), Status::UnprocessableEntity);
            return QHttpServerResponse(ok(g_fwImage));
        }
        if (action == "delete_device_firmware") {
            g_fwImage = {};
            g_fotaStart = 0;
            return QHttpServerResponse(ok(QJsonObject{{"response", "Firmware deleted"}}));
        }
        if (action == "upgrade") {
            if (g_fwImage.isEmpty() || g_fwImage.value("valid").toString() != "1"
                || g_fwImage.value("hw_support").toString() != "1")
                return QHttpServerResponse(fail(202, "No valid firmware image to install", "file"),
                                           Status::UnprocessableEntity);
            const bool keep = QJsonDocument::fromJson(req.body()).object().value("data").toObject().value("keep_settings").toString() == "1";
            std::printf("firmware upgrade to %s (keep settings: %s)\n",
                        qPrintable(g_fwImage.value("fw_version").toString()), keep ? "yes" : "no");
            g_fwVersion = g_fwImage.value("fw_version").toString();
            g_fwImage = {};
            g_fotaStart = 0;
            simulateRestart("firmware upgrade");
            return QHttpServerResponse(ok(QJsonObject{}));
        }
        return QHttpServerResponse(fail(122, "Endpoint not implemented"), Status::NotFound);
    });

    // --- Speed test: ~1 s connecting, 3 s download, 3 s upload ------------------------------
    server.route("/api/speedtest/options", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        auto srv = [](const char *id, const char *sponsor, const char *city, const char *cc, double dist, int pref) {
            return QJsonObject{{"id", id}, {"sponsor", sponsor}, {"name", city}, {"country", "Ukraine"}, {"cc", cc},
                               {"distance", dist}, {"preferred", pref}, {"https_functional", 1},
                               {"host", QStringLiteral("speed-%1.example.net:8080").arg(id)},
                               {"url", QStringLiteral("http://speed-%1.example.net:8080/speedtest/upload.php").arg(id)},
                               {"lat", "50.45"}, {"lon", "30.52"}};
        };
        return QHttpServerResponse(ok(QJsonArray{srv("101", "Kyivstar", "Kyiv", "UA", 12.4, 0),
                                                 srv("102", "Lifecell", "Kyiv", "UA", 3.1, 0),
                                                 srv("103", "Vodafone", "Lviv", "UA", 470.0, 0)}));
    });
    server.route("/api/speedtest/actions/start", QHttpServerRequest::Method::Post, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        const QString url = QJsonDocument::fromJson(req.body()).object().value("data").toObject().value("url").toString();
        if (url.contains("unreachable"))
            return QHttpServerResponse(fail(202, "Server is unreachable", "url"), Status::UnprocessableEntity);
        g_speedUrl = url.isEmpty() ? "http://speed-102.example.net:8080/speedtest/upload.php" : url;
        g_speedStart = QDateTime::currentMSecsSinceEpoch();
        std::printf("speed test against %s\n", qPrintable(g_speedUrl));
        std::fflush(stdout);
        return QHttpServerResponse(ok(QJsonObject{{"response", "Speed test started"}}));
    });
    server.route("/api/speedtest/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        QJsonObject o{{"wan_name", "mob1s1a1"}, {"wan_ip", "10.120.4.17"}, {"isp", "Kyivstar"},
                      {"external_ip", "198.51.100.6"}, {"serverURL", g_speedUrl},
                      {"state", ""}, {"avgDownloadSpeed", "0"}, {"avgUploadSpeed", "0"},
                      {"downloaded", "0"}, {"uploaded", "0"}};
        if (g_speedStart) {
            const double t = (QDateTime::currentMSecsSinceEpoch() - g_speedStart) / 1000.0;
            const double downBps = 6.1e6, upBps = 1.9e6; // bytes/s: ~49 / ~15 Mbit/s
            const double dt = std::clamp(t - 1.0, 0.0, 3.0), ut = std::clamp(t - 4.0, 0.0, 3.0);
            const double wobble = 0.9 + 0.1 * std::sin(t * 3.0);
            if (t < 1.0)
                o["state"] = "connecting";
            else if (t < 4.0)
                o["state"] = "download";
            else if (t < 7.0)
                o["state"] = "upload";
            else
                o["state"] = "finished";
            if (dt > 0) {
                o["avgDownloadSpeed"] = QString::number(qint64(downBps * (t < 4.0 ? wobble : 1.0)));
                o["downloaded"] = QString::number(qint64(downBps * dt));
            }
            if (ut > 0) {
                o["avgUploadSpeed"] = QString::number(qint64(upBps * (t < 7.0 ? wobble : 1.0)));
                o["uploaded"] = QString::number(qint64(upBps * ut));
            }
        }
        return QHttpServerResponse(ok(o));
    });

    // --- LAN clients: ARP table, topology scan (~3 s), Wake on LAN ---------------------------
    server.route("/api/ip_neighbors/ipv4/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        auto n = [](const char *ip, const char *mac, const char *dev, const char *state) {
            QJsonObject o{{"dest", ip}, {"mac", mac}, {"dev", dev}, {"family", "ipv4"}, {"router", "0"}, {"proxy", "0"},
                          {"noarp", "0"}, {"permanent", "0"}, {"incomplete", "0"}, {"delay", "0"}, {"probe", "0"},
                          {"reachable", "0"}, {"stale", "0"}, {"failed", "0"}};
            o[state] = "1";
            return o;
        };
        return QHttpServerResponse(ok(QJsonArray{n("192.168.1.150", "a4:c3:f0:11:22:33", "br-lan", "reachable"),
                                                 n("192.168.1.151", "bc:32:5f:44:55:66", "br-lan", "stale"),
                                                 n("192.168.1.160", "00:0e:8c:77:88:99", "br-lan", "failed"),
                                                 n("192.168.1.170", "3c:2a:f4:10:20:30", "br-lan", "reachable"),
                                                 n("10.120.4.1", "", "qmimux0", "noarp")}));
    });
    server.route("/api/topology/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        return QHttpServerResponse(ok(QJsonObject{{"interfaces", QJsonArray{
            QJsonObject{{"proto", "static"}, {"disabled", "0"}, {"ip", "192.168.1.1/24"}, {"status", "true"},
                        {"device", "br-lan"}, {"type", "lan"}, {"interface", "lan"}, {"name", "lan_1"}},
            QJsonObject{{"proto", "qmi"}, {"disabled", "0"}, {"ip", "10.120.4.17/30"}, {"status", "true"},
                        {"device", "qmimux0"}, {"type", "wan"}, {"interface", "mob1s1a1"}, {"name", "wan_1"}}}}}));
    });
    server.route("/api/topology/actions/start_scan", QHttpServerRequest::Method::Post, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        const QJsonArray devices = QJsonDocument::fromJson(req.body()).object().value("data").toObject().value("device").toArray();
        if (devices.isEmpty())
            return QHttpServerResponse(fail(202, "Device is required", "device"), Status::UnprocessableEntity);
        g_scanStart = QDateTime::currentMSecsSinceEpoch();
        g_scanDevices = devices;
        return QHttpServerResponse(ok(QJsonObject{{"started", true}}));
    });
    server.route("/api/topology/scan/status", QHttpServerRequest::Method::Get, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        if (!g_scanStart)
            return QHttpServerResponse(ok(QJsonArray{}));
        const qint64 ms = QDateTime::currentMSecsSinceEpoch() - g_scanStart;
        auto d = [](const char *ip, const char *mac, const char *host, const char *vendor) {
            return QJsonObject{{"ip", ip}, {"mac", mac}, {"hostname", host}, {"vendor", vendor},
                               {"interface", "lan"}, {"type", "lan"}, {"name", "lan_1"}};
        };
        QJsonArray all{d("192.168.1.150", "a4:c3:f0:11:22:33", "laptop", "Intel"),
                       d("192.168.1.170", "3c:2a:f4:10:20:30", "", "Brother"),
                       d("192.168.1.200", "00:11:32:aa:bb:cc", "nas", "Synology")};
        QJsonArray results;
        const int shown = int(qMin<qint64>(all.size(), ms / 1000));
        for (int i = 0; i < shown; ++i)
            results.append(all.at(i));
        const bool done = ms >= 3000;
        return QHttpServerResponse(ok(QJsonArray{QJsonObject{
            {"ip_ranges", QJsonArray{"192.168.1.0/24"}}, {"devices", g_scanDevices},
            {"start", QString::number(g_scanStart / 1000)}, {"stop", done ? QString::number(g_scanStart / 1000 + 3) : ""},
            {"results", results}}}));
    });
    server.route("/api/wol/actions/wake_device", QHttpServerRequest::Method::Post, [](const QHttpServerRequest &req) {
        if (!authorized(req))
            return QHttpServerResponse(fail(121, "Missing bearer token"), Status::Unauthorized);
        const QJsonObject d = QJsonDocument::fromJson(req.body()).object().value("data").toObject();
        static const QRegularExpression mac(QStringLiteral(R"(^([0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}$)"));
        if (!mac.match(d.value("mac").toString()).hasMatch())
            return QHttpServerResponse(fail(202, "MAC address is not valid", "mac"), Status::UnprocessableEntity);
        if (d.value("name").toString().isEmpty())
            return QHttpServerResponse(fail(202, "Name is required", "name"), Status::UnprocessableEntity);
        std::printf("wake on lan: %s (%s)\n", qPrintable(d.value("mac").toString()), qPrintable(d.value("name").toString()));
        std::fflush(stdout);
        return QHttpServerResponse(ok(QJsonObject{{"status", 0}}));
    });

    // --- Everything else: answered from the API specification ---------------------------
    QSharedPointer<ApiSpec> spec = loadSpec(cli.value(specOpt));
    auto specMock = spec ? std::make_shared<SpecMock>(spec) : nullptr;
    if (specMock)
        std::printf("spec %s: %d paths served\n", qPrintable(spec->sourceName), specMock->pathCount());
    else
        std::printf("no API spec found: only the built-in endpoints are served (use --spec <file>)\n");

    server.setMissingHandler(&app, [specMock](const QHttpServerRequest &req, QHttpServerResponder &responder) {
        QString path = req.url().path();
        // Like a router without the DDNS package: its pages answer "not implemented".
        if (path.startsWith(QLatin1String("/api/ddns/"))) {
            responder.write(QJsonDocument(fail(122, "Endpoint not implemented", "Request")),
                            QHttpServerResponder::StatusCode::NotFound);
            return;
        }
        if (specMock && path.startsWith(QLatin1String("/api/"))) {
            if (!authorized(req)) {
                responder.write(QJsonDocument(fail(121, "Missing bearer token")), QHttpServerResponder::StatusCode::Unauthorized);
                return;
            }
            QByteArray method;
            switch (req.method()) {
            case QHttpServerRequest::Method::Get: method = "GET"; break;
            case QHttpServerRequest::Method::Post: method = "POST"; break;
            case QHttpServerRequest::Method::Put: method = "PUT"; break;
            case QHttpServerRequest::Method::Delete: method = "DELETE"; break;
            default: method = "OTHER"; break;
            }
            QHttpServerResponse resp(QHttpServerResponse::StatusCode::NotFound);
            if (specMock->handle(method, path.mid(4), req.body(), &resp)) {
                responder.sendResponse(std::move(resp));
                return;
            }
        }
        responder.write(QJsonDocument(fail(122, "Endpoint not implemented")),
                        QHttpServerResponder::StatusCode::NotFound);
    });

    auto *tcp = new QTcpServer(&app);
    if (!tcp->listen(QHostAddress::Any, port) || !server.bind(tcp)) {
        std::fprintf(stderr, "cannot listen on port %u\n", port);
        return 1;
    }
    g_tcp = tcp;
    g_http = &server;
    g_port = port;
    std::printf("RutOS mock on http://127.0.0.1:%u  (admin / admin01)\n", port);
    std::fflush(stdout);
    return app.exec();
}
