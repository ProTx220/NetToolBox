#include "ClientsView.h"
#include "Icons.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QHBoxLayout>
#include <QHeaderView>
#include <QHideEvent>
#include <QHostAddress>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMap>
#include <QMenu>
#include <QRegularExpression>
#include <QShowEvent>
#include <QSortFilterProxyModel>
#include <QStandardItemModel>
#include <QTableView>
#include <QTimer>
#include <QToolButton>
#include <QVBoxLayout>

namespace {
const QString kLeases = QStringLiteral("/api/dhcp/leases/ipv4/status");
const QString kNeighbors = QStringLiteral("/api/ip_neighbors/ipv4/status");
const QString kTopology = QStringLiteral("/api/topology/status");
const QString kScanStatus = QStringLiteral("/api/topology/scan/status");
const QString kScanStart = QStringLiteral("/api/topology/actions/start_scan");
const QString kWake = QStringLiteral("/api/wol/actions/wake_device");
constexpr int MacRole = Qt::UserRole + 1;
constexpr int SortRole = Qt::UserRole + 2;
constexpr int NameRole = Qt::UserRole + 3;

bool truthy(const QJsonValue &v)
{
    if (v.isBool())
        return v.toBool();
    if (v.isDouble())
        return v.toInt() != 0;
    const QString s = v.toString().trimmed().toLower();
    return s == QLatin1String("1") || s == QLatin1String("true") || s == QLatin1String("yes");
}

QString str(const QJsonObject &o, const QStringList &keys)
{
    for (const QString &k : keys) {
        const QString v = JsonUtil::text(o.value(k)).trimmed();
        if (!v.isEmpty() && v != QLatin1String("*") && v != QLatin1String("-"))
            return v;
    }
    return {};
}

// The last finished (or newest) scan's results, or a plain list of devices.
QJsonArray scanResults(const QJsonValue &scan)
{
    if (scan.isObject()) {
        const QJsonObject o = scan.toObject();
        if (o.contains(u"results"))
            return o.value(u"results").toArray();
        const QJsonArray devices = o.value(u"devices").toArray();
        if (!devices.isEmpty() && devices.first().isObject())
            return devices;
        return {};
    }
    const QJsonArray a = scan.toArray();
    for (qsizetype i = a.size() - 1; i >= 0; --i) {
        const QJsonObject o = a.at(i).toObject();
        if (o.contains(u"results")) {
            if (!o.value(u"results").toArray().isEmpty())
                return o.value(u"results").toArray();
            continue;
        }
        return a; // already a list of devices
    }
    return {};
}

quint32 ipKey(const QString &ip)
{
    return QHostAddress(ip).toIPv4Address();
}
} // namespace

QString ClientsView::normalizeMac(const QString &mac)
{
    QString hex = mac.toLower();
    hex.remove(QRegularExpression(QStringLiteral("[^0-9a-f]")));
    if (hex.size() != 12)
        return mac.trimmed().toLower();
    QStringList parts;
    for (int i = 0; i < 12; i += 2)
        parts << hex.mid(i, 2);
    return parts.join(u':');
}

QList<ClientsView::Client> ClientsView::merge(const QJsonValue &leases, const QJsonValue &neighbors,
                                              const QJsonValue &scan)
{
    QList<Client> out;
    QHash<QString, int> byMac, byIp;
    auto find = [&](const QString &mac, const QString &ip) -> Client & {
        int idx = -1;
        if (!mac.isEmpty())
            idx = byMac.value(mac, -1);
        if (idx < 0 && !ip.isEmpty()) {
            idx = byIp.value(ip, -1);
            // Same IP but another MAC: a different device took the address.
            if (idx >= 0 && !mac.isEmpty() && !out[idx].mac.isEmpty() && out[idx].mac != mac)
                idx = -1;
        }
        if (idx < 0) {
            idx = int(out.size());
            out.append(Client{});
        }
        Client &c = out[idx];
        if (c.mac.isEmpty() && !mac.isEmpty())
            c.mac = mac;
        if (c.ip.isEmpty() && !ip.isEmpty())
            c.ip = ip;
        if (!c.mac.isEmpty())
            byMac.insert(c.mac, idx);
        if (!c.ip.isEmpty())
            byIp.insert(c.ip, idx);
        return c;
    };

    for (const QJsonValue &v : leases.toArray()) {
        const QJsonObject o = v.toObject();
        const QString ip = str(o, {QStringLiteral("ipaddr"), QStringLiteral("ip")});
        const QString mac = normalizeMac(str(o, {QStringLiteral("macaddr"), QStringLiteral("mac")}));
        if (ip.isEmpty() && mac.isEmpty())
            continue;
        Client &c = find(mac, ip);
        c.fromDhcp = true;
        c.ip = ip.isEmpty() ? c.ip : ip;
        if (c.hostname.isEmpty())
            c.hostname = str(o, {QStringLiteral("hostname"), QStringLiteral("name")});
        if (c.interface.isEmpty())
            c.interface = str(o, {QStringLiteral("interface")});
        bool ok = false;
        const double exp = JsonUtil::number(o.value(u"expires"), &ok);
        if (ok)
            c.leaseSeconds = qint64(exp);
    }

    for (const QJsonValue &v : neighbors.toArray()) {
        const QJsonObject o = v.toObject();
        const QString ip = str(o, {QStringLiteral("dest"), QStringLiteral("ip")});
        const QString mac = normalizeMac(str(o, {QStringLiteral("mac"), QStringLiteral("lladdr")}));
        if (ip.isEmpty() || truthy(o.value(u"incomplete")) || (mac.isEmpty() && !truthy(o.value(u"failed"))))
            continue;
        Client &c = find(mac, ip);
        c.fromArp = true;
        if (c.interface.isEmpty())
            c.interface = str(o, {QStringLiteral("dev")});
        if (truthy(o.value(u"reachable")) || truthy(o.value(u"permanent")) || truthy(o.value(u"delay"))
            || truthy(o.value(u"probe")))
            c.reach = Reach::Reachable;
        else if (truthy(o.value(u"failed")))
            c.reach = c.reach == Reach::Reachable ? c.reach : Reach::Failed;
        else if (truthy(o.value(u"stale")) && c.reach != Reach::Reachable)
            c.reach = Reach::Stale;
    }

    for (const QJsonValue &v : scanResults(scan)) {
        const QJsonObject o = v.toObject();
        const QString ip = str(o, {QStringLiteral("ip")});
        const QString mac = normalizeMac(str(o, {QStringLiteral("mac")}));
        if (ip.isEmpty() && mac.isEmpty())
            continue;
        Client &c = find(mac, ip);
        c.fromScan = true;
        c.reach = Reach::Reachable; // it answered the scan
        if (c.hostname.isEmpty())
            c.hostname = str(o, {QStringLiteral("hostname")});
        if (c.vendor.isEmpty())
            c.vendor = str(o, {QStringLiteral("vendor")});
        if (c.interface.isEmpty())
            c.interface = str(o, {QStringLiteral("interface"), QStringLiteral("name")});
    }

    std::sort(out.begin(), out.end(), [](const Client &a, const Client &b) {
        const quint32 x = ipKey(a.ip), y = ipKey(b.ip);
        return x != y ? x < y : a.mac < b.mac;
    });
    return out;
}

ClientsView::ClientsView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 14, 20, 16);
    root->setSpacing(10);

    auto *bar = new QHBoxLayout;
    m_search = new QLineEdit(this);
    m_search->setPlaceholderText(tr("Filter: name, IP, MAC, vendor"));
    m_search->setClearButtonEnabled(true);
    m_search->setMinimumWidth(240);
    m_search->setMaximumWidth(300);
    m_search->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    m_summary = makeLabel(QString(), QStringLiteral("Muted"), this);
    auto *reload = new QToolButton(this);
    reload->setIcon(Icons::get(QStringLiteral("refresh")));
    reload->setToolTip(tr("Reload (F5); also every 15 s"));
    reload->setShortcut(QKeySequence::Refresh);
    m_scanBtn = new QToolButton(this);
    m_scanBtn->setIcon(Icons::get(QStringLiteral("radar")));
    m_scanBtn->setText(tr("Scan network"));
    m_scanBtn->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_scanBtn->setToolTip(tr("Let the router probe its LAN for devices that don't use DHCP (takes a while)"));
    bar->addWidget(m_search);
    bar->addSpacing(8);
    bar->addWidget(m_summary, 1);
    bar->addWidget(reload);
    bar->addWidget(m_scanBtn);
    root->addLayout(bar);

    m_model = new QStandardItemModel(0, CCount, this);
    m_model->setHorizontalHeaderLabels({QString(), tr("Name"), tr("IP address"), tr("MAC address"), tr("Vendor"),
                                        tr("Interface"), tr("Seen in"), tr("Lease left")});
    m_proxy = new QSortFilterProxyModel(this);
    m_proxy->setSourceModel(m_model);
    m_proxy->setFilterKeyColumn(-1);
    m_proxy->setFilterCaseSensitivity(Qt::CaseInsensitive);
    m_proxy->setSortRole(SortRole);

    auto *card = new QFrame(this);
    card->setObjectName(QStringLiteral("Card"));
    auto *cl = new QVBoxLayout(card);
    cl->setContentsMargins(1, 1, 1, 1);
    m_view = new QTableView(card);
    m_view->setModel(m_proxy);
    m_view->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_view->setSelectionMode(QAbstractItemView::ExtendedSelection);
    m_view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_view->setShowGrid(false);
    m_view->setAlternatingRowColors(true);
    m_view->setSortingEnabled(true);
    m_view->setWordWrap(false);
    m_view->verticalHeader()->hide();
    m_view->verticalHeader()->setDefaultSectionSize(28);
    m_view->horizontalHeader()->setStretchLastSection(true);
    m_view->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_view->horizontalHeader()->setSectionResizeMode(CState, QHeaderView::Fixed);
    m_view->setColumnWidth(CState, 30);
    m_view->setColumnWidth(CName, 180);
    m_view->setColumnWidth(CIp, 120);
    m_view->setColumnWidth(CMac, 140);
    m_view->setColumnWidth(CVendor, 130);
    m_view->setColumnWidth(CInterface, 90);
    m_view->setColumnWidth(CSource, 120);
    m_view->sortByColumn(CIp, Qt::AscendingOrder);
    m_view->setContextMenuPolicy(Qt::CustomContextMenu);
    cl->addWidget(m_view);
    root->addWidget(card, 1);
    TableTools::installCopyShortcut(m_view);
    TableTools::installColumnChooser(m_view, QStringLiteral("clients"));

    m_auto = new QTimer(this);
    m_auto->setInterval(15000);
    m_scanTimer = new QTimer(this);
    m_scanTimer->setInterval(1500);

    connect(m_search, &QLineEdit::textChanged, this, &ClientsView::setFilter);
    connect(reload, &QToolButton::clicked, this, &ClientsView::refresh);
    connect(m_scanBtn, &QToolButton::clicked, this, &ClientsView::startScan);
    connect(m_auto, &QTimer::timeout, this, &ClientsView::refresh);
    connect(m_scanTimer, &QTimer::timeout, this, &ClientsView::pollScan);
    connect(m_view, &QTableView::customContextMenuRequested, this, &ClientsView::showMenu);
    connect(m_view, &QTableView::doubleClicked, this, [this](const QModelIndex &idx) {
        const QString ip = idx.siblingAtColumn(CIp).data().toString();
        if (!ip.isEmpty())
            emit toolRequested(QStringLiteral("ping"), ip);
    });
}

void ClientsView::showEvent(QShowEvent *e)
{
    QWidget::showEvent(e);
    m_auto->start();
    if (!m_shown) {
        m_shown = true;
        refresh();
        // The scan needs the topology package; hide the button when it isn't there.
        m_client->get(kTopology, this, [this](const ApiResult &r) {
            if (!r.ok && (r.errorCode == 122 || r.httpStatus == 404))
                m_scanBtn->hide();
        });
    }
}

void ClientsView::hideEvent(QHideEvent *e)
{
    QWidget::hideEvent(e);
    m_auto->stop();
}

int ClientsView::rowCount() const
{
    return m_proxy->rowCount();
}

void ClientsView::setFilter(const QString &text)
{
    if (m_search->text() != text)
        m_search->setText(text);
    m_proxy->setFilterFixedString(text);
}

void ClientsView::refresh()
{
    if (m_pending > 0)
        return;
    m_pending = 3;
    auto done = [this] {
        if (--m_pending == 0)
            rebuild();
    };
    m_client->get(kLeases, this, [this, done](const ApiResult &r) {
        if (r.ok)
            m_leases = r.data;
        done();
    });
    m_client->get(kNeighbors, this, [this, done](const ApiResult &r) {
        if (r.ok)
            m_neighbors = r.data;
        done();
    });
    m_client->get(kScanStatus, this, [this, done](const ApiResult &r) {
        if (r.ok && !m_scanTimer->isActive())
            m_scan = r.data;
        done();
    });
}

void ClientsView::rebuild()
{
    const ThemeTokens &t = Theme::tokens();
    m_clients = merge(m_leases, m_neighbors, m_scan);

    // Keep the selection (by MAC / IP) across reloads.
    QStringList selected;
    for (const QModelIndex &idx : m_view->selectionModel()->selectedRows(CMac))
        selected << idx.data(MacRole).toString();

    m_view->setSortingEnabled(false);
    m_model->removeRows(0, m_model->rowCount());
    int reachable = 0;
    for (const Client &c : std::as_const(m_clients)) {
        QList<QStandardItem *> row;
        for (int i = 0; i < CCount; ++i) {
            auto *it = new QStandardItem;
            it->setData(c.mac.isEmpty() ? c.ip : c.mac, MacRole);
            it->setData(c.hostname, NameRole);
            row << it;
        }
        const QColor dot = c.reach == Reach::Reachable ? t.good
                           : c.reach == Reach::Stale   ? t.warn
                           : c.reach == Reach::Failed  ? t.bad
                                                       : t.muted;
        reachable += c.reach == Reach::Reachable;
        row[CState]->setIcon(QIcon(Icons::pixmap(QStringLiteral("dot"), dot, 14))); // keeps its colour when selected
        row[CState]->setToolTip(c.reach == Reach::Reachable ? tr("Answering")
                                : c.reach == Reach::Stale   ? tr("Not seen recently")
                                : c.reach == Reach::Failed  ? tr("Not answering")
                                                            : tr("Unknown (only a DHCP lease)"));
        row[CState]->setData(int(c.reach == Reach::Reachable ? 0 : c.reach == Reach::Stale ? 1 : c.reach == Reach::Unknown ? 2 : 3),
                             SortRole);
        row[CName]->setText(c.hostname);
        row[CName]->setData(c.hostname.isEmpty() ? QStringLiteral("~") : c.hostname.toLower(), SortRole);
        row[CIp]->setText(c.ip);
        row[CIp]->setData(ipKey(c.ip), SortRole);
        row[CMac]->setText(c.mac.toUpper());
        row[CMac]->setData(c.mac, SortRole);
        row[CVendor]->setText(c.vendor);
        row[CVendor]->setData(c.vendor.toLower(), SortRole);
        row[CInterface]->setText(c.interface);
        row[CInterface]->setData(c.interface, SortRole);
        QStringList src;
        if (c.fromDhcp)
            src << QStringLiteral("DHCP");
        if (c.fromArp)
            src << QStringLiteral("ARP");
        if (c.fromScan)
            src << tr("scan");
        row[CSource]->setText(src.join(QStringLiteral(", ")));
        row[CSource]->setData(src.join(u','), SortRole);
        row[CLease]->setText(c.leaseSeconds > 0 ? Format::duration(c.leaseSeconds)
                             : c.leaseSeconds == 0 && c.fromDhcp ? tr("static") : QString());
        row[CLease]->setData(double(c.leaseSeconds), SortRole);
        if (c.reach == Reach::Failed || c.reach == Reach::Stale)
            for (QStandardItem *it : row)
                if (it != row[CState])
                    it->setForeground(t.muted);
        m_model->appendRow(row);
    }
    m_view->setSortingEnabled(true);

    if (!selected.isEmpty()) {
        for (int r = 0; r < m_proxy->rowCount(); ++r)
            if (selected.contains(m_proxy->index(r, CMac).data(MacRole).toString()))
                m_view->selectionModel()->select(m_proxy->index(r, 0),
                                                 QItemSelectionModel::Select | QItemSelectionModel::Rows);
    }
    m_summary->setText(tr("%n device(s)", nullptr, int(m_clients.size()))
                       + (reachable ? QStringLiteral("  ·  ") + tr("%1 answering").arg(reachable) : QString()));
    emit loaded(int(m_clients.size()));
}

void ClientsView::startScan()
{
    if (m_scanTimer->isActive())
        return;
    m_scanBtn->setEnabled(false);
    m_scanBtn->setText(tr("Scanning…"));
    // Scan the LAN-side devices the router reports (br-lan, ...).
    m_client->get(kTopology, this, [this](const ApiResult &t) {
        QJsonArray devices;
        for (const QJsonValue &v : JsonUtil::at(t.data, QStringLiteral("interfaces")).toArray()) {
            const QJsonObject o = v.toObject();
            if (o.value(u"type").toString() == QLatin1String("lan") && !o.value(u"device").toString().isEmpty()
                && !devices.contains(o.value(u"device")))
                devices.append(o.value(u"device"));
        }
        if (devices.isEmpty())
            devices.append(QStringLiteral("br-lan"));
        m_client->post(kScanStart, QJsonObject{{QStringLiteral("data"), QJsonObject{{QStringLiteral("device"), devices}}}},
                       this, [this](const ApiResult &r) {
            if (!r.ok) {
                m_scanBtn->setEnabled(true);
                m_scanBtn->setText(tr("Scan network"));
                m_summary->setText(tr("Scan failed: %1").arg(r.error));
                emit scanFinished(false, 0);
                return;
            }
            m_scanPolls = 0;
            m_scanStart.clear();
            m_scanTimer->start();
        });
    });
}

void ClientsView::pollScan()
{
    if (++m_scanPolls > 80) { // ~2 min
        m_scanTimer->stop();
        m_scanBtn->setEnabled(true);
        m_scanBtn->setText(tr("Scan network"));
        emit scanFinished(false, 0);
        return;
    }
    m_client->get(kScanStatus, this, [this](const ApiResult &r) {
        if (!m_scanTimer->isActive() || !r.ok)
            return;
        const QJsonArray scans = r.data.toArray();
        const QJsonObject last = scans.isEmpty() ? QJsonObject() : scans.last().toObject();
        const bool finished = !last.value(u"stop").toString().isEmpty() && last.value(u"stop").toString() != QLatin1String("0");
        if (!finished) {
            m_scanBtn->setText(tr("Scanning… %1 found").arg(last.value(u"results").toArray().size()));
            return;
        }
        m_scanTimer->stop();
        m_scan = r.data;
        m_scanBtn->setEnabled(true);
        m_scanBtn->setText(tr("Scan network"));
        rebuild();
        emit scanFinished(true, int(last.value(u"results").toArray().size()));
    });
}

void ClientsView::wake(const QString &mac, const QString &name)
{
    const QJsonObject data{{QStringLiteral("name"), name.isEmpty() ? mac : name}, {QStringLiteral("mac"), mac.toUpper()}};
    m_client->post(kWake, QJsonObject{{QStringLiteral("data"), data}}, this, [this, name, mac](const ApiResult &r) {
        m_summary->setText(r.ok ? tr("Wake-on-LAN packet sent to %1").arg(name.isEmpty() ? mac : name)
                                : tr("Wake on LAN failed: %1").arg(r.error));
        emit woke(r.ok, r.error);
    });
}

void ClientsView::showMenu(const QPoint &pos)
{
    const QModelIndex idx = m_view->indexAt(pos);
    if (!idx.isValid())
        return;
    const QString ip = idx.siblingAtColumn(CIp).data().toString();
    const QString mac = idx.siblingAtColumn(CMac).data().toString();
    const QString name = idx.siblingAtColumn(CName).data().toString();
    QMenu menu(this);
    if (!ip.isEmpty()) {
        menu.addAction(Icons::get(QStringLiteral("activity")), tr("Ping %1").arg(ip), this,
                       [this, ip] { emit toolRequested(QStringLiteral("ping"), ip); });
        menu.addAction(Icons::get(QStringLiteral("route")), tr("Traceroute %1").arg(ip), this,
                       [this, ip] { emit toolRequested(QStringLiteral("traceroute"), ip); });
    }
    if (!mac.isEmpty())
        menu.addAction(Icons::get(QStringLiteral("power")), tr("Wake on LAN"), this,
                       [this, mac, name] { wake(mac, name); });
    menu.addSeparator();
    TableTools::addCopyActions(&menu, m_view, pos, QStringLiteral("clients"));
    menu.exec(m_view->viewport()->mapToGlobal(pos));
}
