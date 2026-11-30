#include "DashboardView.h"
#include "JsonTableView.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "api/RutosClient.h"
#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QGridLayout>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QScrollArea>
#include <QTimer>
#include <QVBoxLayout>

#include <cmath>
#include <functional>

namespace {
double num(const QJsonValue &v, const QStringList &keys, bool *ok = nullptr)
{
    bool found = false;
    const double d = JsonUtil::number(JsonUtil::findKey(v, keys), &found);
    if (ok)
        *ok = found;
    return found ? d : std::nan("");
}

QString str(const QJsonValue &v, const QStringList &keys)
{
    return JsonUtil::text(JsonUtil::findKey(v, keys));
}

struct Fact {
    const char *id;
    const char *label;
    QStringList paths; // exact RutOS 7.x locations (GET /system/device/status)
    QStringList keys;  // fallback: search anywhere
};

const QList<Fact> &facts()
{
    static const QList<Fact> f{
        {"model", "Model", {"static.device_name", "static.model", "board.model.name"}, {"model", "device_name"}},
        {"hostname", "Hostname", {"static.hostname"}, {"hostname"}},
        {"serial", "Serial", {"mnfinfo.serial"}, {"serial", "serial_num", "sn"}},
        {"firmware", "Firmware", {"static.fw_version"}, {"fw_version", "firmware", "fw"}},
        {"build", "Built", {"static.fw_build_date"}, {"fw_build_date"}},
        {"kernel", "Kernel", {"static.kernel"}, {"kernel", "kernel_version"}},
        {"mac", "MAC", {"mnfinfo.mac", "mnfinfo.macEth"}, {"mac", "mac_address"}},
        {"hw", "Hardware", {"mnfinfo.hwver"}, {"hwver", "hw_ver", "hw_version"}},
        {"code", "Product code", {"mnfinfo.name"}, {"mnf_code"}},
    };
    return f;
}

void clearLayout(QLayout *l)
{
    while (QLayoutItem *it = l->takeAt(0)) {
        if (QWidget *w = it->widget())
            w->deleteLater();
        else if (QLayout *child = it->layout())
            clearLayout(child); // `it` is the child layout itself, deleted below
        delete it;
    }
}
} // namespace

DashboardView::DashboardView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    auto *scroll = new QScrollArea(this);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    outer->addWidget(scroll);

    auto *content = new QWidget(scroll);
    content->setObjectName(QStringLiteral("Content"));
    auto *v = new QVBoxLayout(content);
    v->setContentsMargins(20, 18, 20, 20);
    v->setSpacing(14);
    scroll->setWidget(content);

    // Metric tiles
    auto *tiles = new QGridLayout;
    tiles->setSpacing(14);
    m_uptime = new MetricCard(tr("Uptime"), QStringLiteral("clock"), content);
    m_cpu = new MetricCard(tr("CPU load"), QStringLiteral("cpu"), content);
    m_mem = new MetricCard(tr("Memory"), QStringLiteral("memory"), content);
    m_signal = new MetricCard(tr("Mobile signal"), QStringLiteral("signal"), content);
    m_bars = new SignalBars(m_signal);
    m_signal->setSideWidget(m_bars);
    tiles->addWidget(m_uptime, 0, 0);
    tiles->addWidget(m_cpu, 0, 1);
    tiles->addWidget(m_mem, 0, 2);
    tiles->addWidget(m_signal, 0, 3);
    for (int c = 0; c < 4; ++c)
        tiles->setColumnStretch(c, 1);
    v->addLayout(tiles);

    // Device facts + interfaces
    auto *mid = new QHBoxLayout;
    mid->setSpacing(14);
    auto *device = new Card(tr("Device"), QStringLiteral("router"), content);
    auto *grid = new QGridLayout;
    grid->setHorizontalSpacing(18);
    grid->setVerticalSpacing(7);
    int row = 0;
    for (const Fact &f : facts()) {
        grid->addWidget(makeLabel(tr(f.label), QStringLiteral("Muted"), device), row, 0);
        auto *val = makeLabel(QStringLiteral("—"), QString(), device);
        val->setTextInteractionFlags(Qt::TextSelectableByMouse);
        grid->addWidget(val, row, 1);
        m_facts.insert(QLatin1String(f.id), val);
        ++row;
    }
    grid->setColumnStretch(1, 1);
    device->body()->addLayout(grid);
    device->body()->addStretch();

    auto *ifaces = new Card(tr("Interfaces"), QStringLiteral("network"), content);
    m_ifaceRows = new QVBoxLayout;
    m_ifaceRows->setSpacing(2);
    ifaces->body()->addLayout(m_ifaceRows);
    m_ifaceNote = makeLabel(tr("Loading…"), QStringLiteral("Muted"), ifaces);
    m_ifaceNote->setWordWrap(true);
    ifaces->body()->addWidget(m_ifaceNote);
    ifaces->body()->addStretch();

    mid->addWidget(device, 2);
    mid->addWidget(ifaces, 3);
    v->addLayout(mid);

    // All properties
    auto *props = new Card(tr("All properties"), QStringLiteral("list"), content);
    m_props = new JsonTableView(client, QString(), props);
    m_props->setEmbedded(true);
    m_props->setPropertyMode(true);
    props->header()->addWidget(m_props->filterEdit());
    m_props->setMinimumHeight(280);
    props->body()->addWidget(m_props);
    v->addWidget(props, 1);

    m_signal->setValue(QStringLiteral("—"));
    m_signal->setSub(tr("Waiting for modem…"));
    m_bars->setLevel(0, t.muted);

    m_timer = new QTimer(this);
    connect(m_timer, &QTimer::timeout, this, &DashboardView::poll);
    m_timer->start(5000);
    poll();
}

void DashboardView::poll()
{
    auto fetch = [this](const char *ep, void (DashboardView::*handler)(const QJsonValue &),
                        std::function<void(const ApiResult &)> onError) {
        const QString key = QLatin1String(ep);
        if (m_inFlight.value(key))
            return;
        m_inFlight[key] = true;
        m_client->get(key, this, [this, key, handler, onError](const ApiResult &r) {
            m_inFlight[key] = false;
            if (r.ok)
                (this->*handler)(r.data);
            else if (onError)
                onError(r);
        });
    };
    fetch(Endpoints::DeviceStatus, &DashboardView::onStatus, nullptr);
    // Uptime, load and memory live in a separate endpoint on RutOS 7.x; older firmware may
    // only have them in the device status, which onStatus() then uses.
    fetch(Endpoints::DeviceUsage, &DashboardView::onUsage, [this](const ApiResult &) { m_usageMissing = true; });
    fetch(Endpoints::Modems, &DashboardView::onModems, [this](const ApiResult &r) {
        m_signal->setValue(QStringLiteral("—"));
        m_signal->setSub(r.errorCode == 122 ? tr("No modem API") : r.error);
        m_bars->setLevel(0, Theme::tokens().muted);
    });
    fetch(Endpoints::Interfaces, &DashboardView::onInterfaces, [this](const ApiResult &r) {
        m_ifaceNote->setText(tr("Not available: %1").arg(r.error));
        m_ifaceNote->show();
    });
}

void DashboardView::onStatus(const QJsonValue &data)
{
    const ThemeTokens &t = Theme::tokens();
    Q_UNUSED(t);
    m_props->setData(data);

    for (const Fact &f : facts()) {
        QString v = JsonUtil::text(JsonUtil::firstOf(data, f.paths));
        if (v.isEmpty())
            v = str(data, f.keys);
        m_facts.value(QLatin1String(f.id))->setText(v.isEmpty() ? QStringLiteral("—") : v);
    }
    bool ok = false;
    const double cpus = JsonUtil::number(JsonUtil::at(data, QStringLiteral("static.cpu_count")), &ok);
    if (ok && cpus > 0)
        m_cpuCount = int(cpus);
    if (m_usageMissing)
        onUsage(data);
}

void DashboardView::onUsage(const QJsonValue &data)
{
    const ThemeTokens &t = Theme::tokens();

    // Uptime: "uptime_seconds" (7.x usage endpoint) or a numeric "uptime".
    bool ok = false;
    double up = JsonUtil::number(JsonUtil::at(data, QStringLiteral("uptime_seconds")), &ok);
    if (!ok) {
        const QJsonValue u = JsonUtil::at(data, QStringLiteral("uptime"));
        up = u.isDouble() ? u.toDouble() : 0;
        ok = u.isDouble();
    }
    if (ok) {
        m_uptime->setValue(Format::duration(qint64(up)));
        m_uptime->setSub(tr("since %1").arg(QDateTime::currentDateTime().addSecs(-qint64(up))
                                                 .toString(QStringLiteral("dd MMM, HH:mm"))));
    }

    // CPU: a real percentage when the firmware gives one, else the load average vs. CPU count.
    const double cpu = num(data, {"cpu_usage", "cpu_percent"}, &ok);
    bool okLoad = false;
    double load1 = JsonUtil::number(JsonUtil::firstOf(data, {"load.min1", "loadavg"}), &okLoad);
    if (!okLoad) {
        const QJsonValue l = JsonUtil::at(data, QStringLiteral("load"));
        if (l.isArray()) {
            load1 = l.toArray().at(0).toDouble();
            okLoad = true;
        }
    }
    if (ok) {
        m_cpu->setValue(QString::number(qRound(cpu)), QStringLiteral("%"));
        m_cpu->setProgress(qRound(cpu), cpu > 85 ? t.bad : (cpu > 60 ? t.warn : t.accent));
        m_cpu->setSub(okLoad ? tr("load %1").arg(load1, 0, 'f', 2) : QString());
    } else if (okLoad) {
        const int pct = qRound(load1 * 100.0 / qMax(1, m_cpuCount));
        m_cpu->setValue(QString::number(load1, 'f', 2));
        m_cpu->setProgress(qMin(100, pct), pct > 85 ? t.bad : (pct > 60 ? t.warn : t.accent));
        const QJsonValue l5 = JsonUtil::at(data, QStringLiteral("load.min5"));
        const QJsonValue l15 = JsonUtil::at(data, QStringLiteral("load.min15"));
        m_cpu->setSub(l5.isDouble() ? tr("5 min %1 · 15 min %2").arg(l5.toDouble(), 0, 'f', 2).arg(l15.toDouble(), 0, 'f', 2)
                                    : tr("load average"));
        m_cpu->setToolTip(tr("Load average over %1 CPU cores (1.0 per core = fully busy)").arg(m_cpuCount));
    }

    // Memory: 7.x reports MB ("ram_total": 254.57, "ram_used": 159.42); others bytes.
    const QJsonValue mem = JsonUtil::findObject(data, {"memory", "mem", "ram"});
    bool okT = false, okU = false, okF = false;
    double total = JsonUtil::number(JsonUtil::firstOf(mem, {"ram_total", "total", "mem_total"}), &okT);
    double used = JsonUtil::number(JsonUtil::firstOf(mem, {"ram_used", "used"}), &okU);
    const double free = JsonUtil::number(JsonUtil::firstOf(mem, {"ram_free", "available", "free", "mem_free"}), &okF);
    if (okT && !okU && okF) {
        used = total - free;
        okU = true;
    }
    if (okT && okU && total > 0) {
        const double scale = total < 1e6 ? 1024.0 * 1024.0 : 1.0; // MB -> bytes
        const int pct = qRound(used * 100.0 / total);
        m_mem->setValue(QString::number(pct), QStringLiteral("%"));
        m_mem->setProgress(pct, pct > 90 ? t.bad : (pct > 75 ? t.warn : t.accent));
        m_mem->setSub(tr("%1 of %2").arg(Format::bytes(used * scale), Format::bytes(total * scale)));
        bool okFl = false;
        const double flash = JsonUtil::number(JsonUtil::at(mem, QStringLiteral("flash_percentage")), &okFl);
        m_mem->setToolTip(okFl ? tr("Flash storage used: %1%").arg(qRound(flash)) : QString());
    }
}

void DashboardView::onModems(const QJsonValue &data)
{
    const QJsonArray arr = data.toArray();
    const QJsonValue modem = data.isArray() ? (arr.isEmpty() ? QJsonValue() : arr.at(0)) : data;
    const double rsrp = num(modem, {"rsrp"});
    const double rssi = num(modem, {"rssi", "signal"});
    const auto q = std::isnan(rsrp) ? SignalQuality::rssi(rssi) : SignalQuality::rsrp(rsrp);
    const double shown = std::isnan(rsrp) ? rssi : rsrp;
    m_signal->setValue(std::isnan(shown) ? QStringLiteral("—") : QString::number(qRound(shown)),
                       QStringLiteral("dBm"), q.color);
    m_bars->setLevel(q.level, q.color);
    QStringList sub{q.text};
    const QString op = JsonUtil::meaningful(str(modem, {"operator", "oper", "provider"}));
    const QString net = JsonUtil::meaningful(str(modem, {"conntype", "ntype", "net_mode", "network_type"}));
    if (str(modem, {"simstate", "pinstate"}).contains(QLatin1String("not inserted"), Qt::CaseInsensitive))
        sub = {tr("No SIM card")};
    if (!op.isEmpty())
        sub << op;
    if (!net.isEmpty())
        sub << net;
    m_signal->setSub(sub.join(QStringLiteral(" · ")));
}

void DashboardView::onInterfaces(const QJsonValue &data)
{
    const ThemeTokens &t = Theme::tokens();
    clearLayout(m_ifaceRows);
    QJsonArray list;
    if (data.isArray()) {
        list = data.toArray();
    } else if (data.isObject()) {
        const QJsonObject o = data.toObject();
        for (auto it = o.begin(); it != o.end(); ++it) {
            QJsonObject e = it.value().toObject();
            if (!e.contains(QStringLiteral("id")))
                e.insert(QStringLiteral("id"), it.key());
            list.append(e);
        }
    }
    m_ifaceNote->setVisible(list.isEmpty());
    m_ifaceNote->setText(tr("No interfaces reported."));

    for (const QJsonValue &v : std::as_const(list)) {
        const QString name = str(v, {"id", "name", "interface", "ifname"});
        const QString dev = str(v, {"device", "ifname", "l3_device"});
        // 7.x: "ipaddrs": ["192.168.1.1/24"] or "ipv4-address": [{address, mask}].
        QString ip = JsonUtil::text(JsonUtil::at(v, QStringLiteral("ipaddrs.0")));
        if (ip.isEmpty()) {
            const QString addr = JsonUtil::text(JsonUtil::at(v, QStringLiteral("ipv4-address.0.address")));
            const QString mask = JsonUtil::text(JsonUtil::at(v, QStringLiteral("ipv4-address.0.mask")));
            ip = addr.isEmpty() ? str(v, {"ipaddr", "ip", "address", "ipv4"}) : (mask.isEmpty() ? addr : addr + u'/' + mask);
        }
        const QJsonValue upV = JsonUtil::findKey(v, {"up", "is_up", "status", "state"});
        const bool up = upV.isBool() ? upV.toBool()
                                     : QStringList{"up", "connected", "online"}.contains(upV.toString().toLower());
        bool okRx = false, okTx = false;
        const double rx = num(v, {"rx_bytes", "rx"}, &okRx);
        const double tx = num(v, {"tx_bytes", "tx"}, &okTx);

        auto *row = new QHBoxLayout;
        row->setSpacing(10);
        auto *dot = new StatusDot;
        dot->setColor(up ? t.good : t.borderStrong);
        auto *nameL = new QLabel(name.isEmpty() ? dev : name);
        QFont f = nameL->font();
        f.setWeight(QFont::Medium);
        nameL->setFont(f);
        nameL->setMinimumWidth(90);
        auto *ipL = makeLabel(ip.isEmpty() ? (up ? dev : tr("down")) : ip, QStringLiteral("Muted"));
        auto *traffic = makeLabel(okRx || okTx ? QStringLiteral("↓ %1   ↑ %2").arg(Format::bytes(rx), Format::bytes(tx))
                                               : QString(),
                                  QStringLiteral("Muted"));
        row->addWidget(dot);
        row->addWidget(nameL);
        row->addWidget(ipL, 1);
        row->addWidget(traffic);
        m_ifaceRows->addLayout(row);
    }
}
