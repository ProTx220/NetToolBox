#include "Format.h"
#include "JsonUtil.h"

#include <QHash>
#include <QSet>
#include <QStringList>

namespace Format {

QString bytes(double b)
{
    static const char *units[] = {"B", "KB", "MB", "GB", "TB"};
    int u = 0;
    while (b >= 1024.0 && u < 4) {
        b /= 1024.0;
        ++u;
    }
    return u == 0 ? QStringLiteral("%1 B").arg(qint64(b))
                  : QStringLiteral("%1 %2").arg(b, 0, 'f', b < 10 ? 2 : 1).arg(QLatin1String(units[u]));
}

QString bitrate(double bps)
{
    if (bps < 0)
        return QStringLiteral("—");
    static const char *units[] = {"bit/s", "kbit/s", "Mbit/s", "Gbit/s"};
    int u = 0;
    while (bps >= 1000.0 && u < 3) {
        bps /= 1000.0;
        ++u;
    }
    return u == 0 ? QStringLiteral("%1 bit/s").arg(qint64(bps))
                  : QStringLiteral("%1 %2").arg(bps, 0, 'f', bps < 10 ? 2 : (bps < 100 ? 1 : 0)).arg(QLatin1String(units[u]));
}

QString duration(qint64 s)
{
    if (s < 0)
        return QStringLiteral("—");
    const qint64 d = s / 86400, h = (s % 86400) / 3600, m = (s % 3600) / 60;
    if (d > 0)
        return QStringLiteral("%1d %2h %3m").arg(d).arg(h).arg(m);
    if (h > 0)
        return QStringLiteral("%1h %2m").arg(h).arg(m);
    if (m > 0)
        return QStringLiteral("%1m %2s").arg(m).arg(s % 60);
    return QStringLiteral("%1s").arg(s);
}

QString relative(const QDateTime &when)
{
    if (!when.isValid())
        return {};
    const qint64 s = when.secsTo(QDateTime::currentDateTime());
    if (s < 60)
        return QStringLiteral("just now");
    if (s < 3600)
        return QStringLiteral("%1 min ago").arg(s / 60);
    if (s < 86400)
        return QStringLiteral("%1 h ago").arg(s / 3600);
    if (s < 86400 * 7)
        return QStringLiteral("%1 d ago").arg(s / 86400);
    return when.toString(QStringLiteral("yyyy-MM-dd"));
}

QString humanizeKey(const QString &key)
{
    // Whole keys RutOS uses that read badly when split mechanically.
    static const QHash<QString, QString> whole{
        {"ipaddr", "IP address"},   {"ip6addr", "IPv6 address"}, {"macaddr", "MAC address"},
        {"netmask", "Netmask"},     {"mnfinfo", "Device"},       {"mnf_code", "Product code"},
        {"fw_version", "Firmware"}, {"hw_ver", "HW version"},    {"conntype", "Connection"},
        {"ntype", "Network type"},  {"simstate", "SIM state"},   {"cellid", "Cell ID"},
        {"ifname", "Interface"},    {"l3_device", "L3 device"},  {"static", "System"},
        {"cpu_usage", "CPU usage"}, {"proto", "Protocol"},       {"hostname", "Hostname"},
        {"lac", "LAC"},             {"tac", "TAC"},              {"pinstate", "PIN state"},
        {"netstate", "Network state"},
    };
    // Tokens that are acronyms.
    static const QHash<QString, QString> tokens{
        {"ip", "IP"},     {"mac", "MAC"},   {"rx", "RX"},     {"tx", "TX"},     {"cpu", "CPU"},
        {"sim", "SIM"},   {"imei", "IMEI"}, {"imsi", "IMSI"}, {"iccid", "ICCID"}, {"rssi", "RSSI"},
        {"rsrp", "RSRP"}, {"rsrq", "RSRQ"}, {"sinr", "SINR"}, {"id", "ID"},     {"gps", "GPS"},
        {"dhcp", "DHCP"}, {"dns", "DNS"},   {"wan", "WAN"},   {"lan", "LAN"},   {"ssid", "SSID"},
        {"bssid", "BSSID"}, {"mtu", "MTU"}, {"ipv4", "IPv4"}, {"ipv6", "IPv6"}, {"fw", "Firmware"},
        {"hw", "HW"},     {"ver", "version"}, {"addr", "address"}, {"pdp", "PDP"}, {"apn", "APN"},
        {"lte", "LTE"},   {"nr", "NR"},     {"pci", "PCI"},   {"earfcn", "EARFCN"}, {"uptime", "Uptime"},
    };
    QStringList parts = key.split(u'.', Qt::SkipEmptyParts);
    for (QString &p : parts) {
        const QString lower = p.toLower();
        if (whole.contains(lower)) {
            p = whole.value(lower);
            continue;
        }
        QStringList words = lower.split(u'_', Qt::SkipEmptyParts);
        for (int i = 0; i < words.size(); ++i) {
            if (tokens.contains(words[i]))
                words[i] = tokens.value(words[i]);
            else if (i == 0 && !words[i].isEmpty())
                words[i][0] = words[i][0].toUpper();
        }
        p = words.join(u' ');
        if (!p.isEmpty())
            p[0] = p[0].toUpper();
    }
    return parts.join(QStringLiteral(" · "));
}

namespace {
bool isBytesKey(const QString &key, const QString &leaf)
{
    static const QSet<QString> memLeaves{"total", "free", "used", "available", "shared",
                                         "buffered", "buffers", "cached"};
    if (leaf.contains(QLatin1String("bytes")))
        return true;
    const QString k = key.toLower();
    return (k.contains(QLatin1String("memory")) || k.contains(QLatin1String("ram"))
            || k.startsWith(QLatin1String("mem")))
           && memLeaves.contains(leaf);
}

bool isDurationKey(const QString &leaf)
{
    return leaf == QLatin1String("uptime") || leaf.endsWith(QLatin1String("_uptime"))
           || leaf == QLatin1String("expires") || leaf == QLatin1String("lease_time")
           || leaf == QLatin1String("connected_time");
}
} // namespace

Cell cell(const QString &key, const QJsonValue &v)
{
    Cell c;
    const QString leaf = key.section(u'.', -1).toLower();

    switch (v.type()) {
    case QJsonValue::Null:
    case QJsonValue::Undefined:
        c.text = QStringLiteral("—");
        c.tone = Tone::Muted;
        c.sort = QString();
        break;
    case QJsonValue::Bool:
        c.text = v.toBool() ? QStringLiteral("Yes") : QStringLiteral("No");
        c.tone = v.toBool() ? Tone::Good : Tone::Muted;
        c.sort = v.toBool() ? 1 : 0;
        break;
    case QJsonValue::Double: {
        const double d = v.toDouble();
        c.sort = d;
        c.align = Qt::AlignRight | Qt::AlignVCenter;
        if (isBytesKey(key, leaf))
            c.text = bytes(d);
        else if (isDurationKey(leaf))
            c.text = duration(qint64(d));
        else
            c.text = JsonUtil::text(v);
        break;
    }
    case QJsonValue::String: {
        c.text = v.toString();
        c.sort = c.text.toLower();
        static const QSet<QString> good{"connected", "up", "online", "registered", "inserted",
                                        "ok", "active", "enabled", "ready", "3d"};
        static const QSet<QString> bad{"disconnected", "down", "offline", "error", "failed",
                                       "not inserted", "no sim", "disabled"};
        const QString l = c.text.toLower();
        if (good.contains(l))
            c.tone = Tone::Good;
        else if (bad.contains(l))
            c.tone = Tone::Bad;
        if (c.text.isEmpty()) {
            c.text = QStringLiteral("—");
            c.tone = Tone::Muted;
        }
        break;
    }
    case QJsonValue::Array:
    case QJsonValue::Object:
        c.text = JsonUtil::text(v);
        c.sort = c.text;
        c.tone = Tone::Muted;
        break;
    }
    return c;
}

} // namespace Format
