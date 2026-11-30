#include "DeviceWindow.h"
#include "ApiExplorer.h"
#include "DashboardView.h"
#include "FloatingFrame.h"
#include "Icons.h"
#include "InterfacesView.h"
#include "JsonTableView.h"
#include "MobileView.h"
#include "ConfigPage.h"
#include "PackagesView.h"
#include "LogView.h"
#include "MessagesView.h"
#include "Tray.h"
#include "UsageView.h"
#include "ToolsView.h"
#include "MaintenanceView.h"
#include "SpeedTestView.h"
#include "StarlinkView.h"
#include "ClientsView.h"
#include "SshView.h"
#include "SnapshotsView.h"

#include "api/SpecProvider.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "api/RutosClient.h"
#include "core/JsonUtil.h"

#include <QCloseEvent>
#include <QDockWidget>
#include <QFontDatabase>
#include <QHBoxLayout>
#include <QJsonObject>
#include <QLabel>
#include <QListWidget>
#include <QMdiArea>
#include <QMdiSubWindow>
#include <QMenu>
#include <QMessageBox>
#include <QPainter>
#include <QPlainTextEdit>
#include <QProcess>
#include <QPushButton>
#include <QStyledItemDelegate>
#include <QLineEdit>
#include <QKeyEvent>
#include <QSettings>
#include <QShortcut>
#include <QStandardPaths>
#include <QStatusBar>
#include <QTabBar>
#include <QTime>
#include <QPointer>
#include <QTimer>
#include <QToolButton>
#include <QVBoxLayout>

#include <QApplication>
#include <QRegularExpression>
#include <QTabWidget>

#include <algorithm>
#include <cmath>
#include <functional>
#include <utility>
#include <vector>

namespace {
constexpr int KeyRole = Qt::UserRole + 1;
constexpr int MenuRole = Qt::UserRole + 2;   // nav item opens a flyout menu
constexpr int SearchPathRole = Qt::UserRole + 3;
constexpr int BadgeRole = Qt::UserRole + 4;      // count shown as a pill on the right
constexpr QSize kSpecPageSize(1060, 700);

QString iconForTop(const QString &top)
{
    if (top == QLatin1String("Status"))
        return QStringLiteral("dashboard");
    if (top == QLatin1String("Network"))
        return QStringLiteral("network");
    if (top == QLatin1String("Services"))
        return QStringLiteral("plug");
    if (top == QLatin1String("System"))
        return QStringLiteral("settings");
    return QStringLiteral("list");
}

// Sidebar item delegate: draws a "›" on items that open a flyout (WinBox style).
class NavDelegate : public QStyledItemDelegate
{
public:
    using QStyledItemDelegate::QStyledItemDelegate;
    void paint(QPainter *p, const QStyleOptionViewItem &opt, const QModelIndex &idx) const override
    {
        QStyledItemDelegate::paint(p, opt, idx);
        if (const int badge = idx.data(BadgeRole).toInt(); badge > 0) {
            const QString text = badge > 99 ? QStringLiteral("99+") : QString::number(badge);
            QFont f = opt.font;
            f.setPointSizeF(f.pointSizeF() - 1.5);
            f.setWeight(QFont::Medium);
            const QFontMetrics fm(f);
            const qreal h = 18, w = std::max<qreal>(h, fm.horizontalAdvance(text) + 12);
            const QRectF pill(opt.rect.right() - 14 - w, opt.rect.center().y() - h / 2 + 1, w, h);
            p->save();
            p->setRenderHint(QPainter::Antialiasing);
            p->setPen(Qt::NoPen);
            p->setBrush(Theme::tokens().active);
            p->drawRoundedRect(pill, h / 2, h / 2);
            p->setFont(f);
            p->setPen(Theme::tokens().text);
            p->drawText(pill, Qt::AlignCenter, text);
            p->restore();
        }
        if (!idx.data(MenuRole).toBool())
            return;
        const bool selected = opt.state & QStyle::State_Selected;
        const QPixmap chevron = Icons::pixmap(QStringLiteral("chevron-right"),
                                              selected ? Theme::tokens().text : Theme::tokens().muted, 14);
        p->drawPixmap(QPointF(opt.rect.right() - 30, opt.rect.center().y() - 7), chevron);
    }
};

struct PageDef {
    const char *key;
    const char *title;
    const char *icon;
    const char *endpoint; // nullptr = custom page or action
    int refresh;          // seconds
    QSize size;           // floating window size (visual, without shadow)
};

const PageDef kPages[] = {
    {"overview", "Overview", "dashboard", nullptr, 0, {900, 620}},
    {"interfaces", "Interfaces", "network", Endpoints::Interfaces, 3, {860, 600}},
    {"mobile", "Mobile", "signal", nullptr, 0, {880, 720}},
    {"wireless", "Wireless", "wifi", Endpoints::Wireless, 5, {760, 420}},
    {"gps", "GPS", "pin", Endpoints::Gps, 5, {520, 440}},
    {"dhcp", "DHCP Leases", "list", Endpoints::DhcpLeases, 5, {700, 360}},
    {"clients", "Clients", "network", nullptr, 0, {940, 560}},
    {"sms", "SMS", "message", nullptr, 0, {900, 640}},
    {"usage", "Data Usage", "chart", nullptr, 0, {900, 640}},
    {"log", "Log", "log", nullptr, 0, {980, 620}},
    {"starlink", "Starlink", "satellite", nullptr, 0, {1060, 820}},
    {"packages", "Packages", "package", nullptr, 0, {980, 640}},
    {"tools", "Ping / Traceroute", "tools", nullptr, 0, {820, 660}},
    {"maintenance", "Backup & Firmware", "archive", nullptr, 0, {780, 720}},
    {"speedtest", "Speed Test", "gauge", nullptr, 0, {760, 700}},
    {"snapshots", "Snapshots", "clock", nullptr, 0, {1000, 680}},
    {"api", "API Explorer", "code", nullptr, 0, {820, 600}},
    {"terminal", "Terminal", "terminal", nullptr, 0, {900, 580}},
    {"reboot", "Reboot", "power", nullptr, 0, {}},
};

const PageDef *pageDef(const QString &key)
{
    for (const PageDef &p : kPages)
        if (key == QLatin1String(p.key))
            return &p;
    return nullptr;
}

// Subtle dot grid behind floating windows.
QBrush dotGrid()
{
    const ThemeTokens &t = Theme::tokens();
    // Floating windows sit on the sidebar tone: one step darker than the windows, no pattern.
    return QBrush(t.sidebar);
}

QSettings settings()
{
    return QSettings(QSettings::IniFormat, QSettings::UserScope, QStringLiteral("TeltoBox"),
                     QStringLiteral("TeltoBox"));
}
} // namespace

DeviceWindow::DeviceWindow(RutosClient *client, const DeviceEntry &device, QWidget *parent)
    : QMainWindow(parent)
    , m_client(client)
    , m_device(device)
    , m_embedded(parent != nullptr)
{
    if (m_embedded)
        setWindowFlags(Qt::Widget); // a page of the main window, not a window of its own
    setAttribute(Qt::WA_DeleteOnClose);
    m_client->setParent(this);
    m_specs = new SpecProvider(this);

    auto *central = new QWidget(this);
    central->setObjectName(QStringLiteral("Content"));
    auto *row = new QHBoxLayout(central);
    row->setContentsMargins(0, 0, 0, 0);
    row->setSpacing(0);
    row->addWidget(buildSidebar());

    m_mdi = new QMdiArea(central);
    m_mdi->setDocumentMode(true);
    m_mdi->setTabsClosable(true);
    m_mdi->setTabsMovable(true);
    m_mdi->setActivationOrder(QMdiArea::ActivationHistoryOrder);
    m_mdi->setHorizontalScrollBarPolicy(Qt::ScrollBarAsNeeded);
    m_mdi->setVerticalScrollBarPolicy(Qt::ScrollBarAsNeeded);
    m_mdi->viewport()->setContextMenuPolicy(Qt::CustomContextMenu);

    auto *column = new QVBoxLayout;
    column->setContentsMargins(0, 0, 0, 0);
    column->setSpacing(0);
    column->addWidget(buildBanner());
    column->addWidget(m_mdi, 1);
    row->addLayout(column, 1);
    setCentralWidget(central);
    setFloating(false);
    connect(m_mdi, &QMdiArea::subWindowActivated, this, &DeviceWindow::syncNav);
    connect(m_mdi->viewport(), &QWidget::customContextMenuRequested, this, &DeviceWindow::showAreaMenu);

    // API traffic log
    m_log = new QPlainTextEdit(this);
    m_log->setReadOnly(true);
    m_log->setMaximumBlockCount(2000);
    m_log->setFont(QFontDatabase::systemFont(QFontDatabase::FixedFont));
    m_logDock = new QDockWidget(tr("API log"), this);
    m_logDock->setObjectName(QStringLiteral("apiLog"));
    m_logDock->setWidget(m_log);
    addDockWidget(Qt::BottomDockWidgetArea, m_logDock);
    m_logDock->hide();
    connect(m_logDock, &QDockWidget::visibilityChanged, m_logButton, [this] {
        m_logButton->setChecked(!m_logDock->isHidden());
    });

    m_lastLabel = new QLabel(this);
    statusBar()->addPermanentWidget(m_lastLabel);
    statusBar()->setSizeGripEnabled(false);

    connect(m_client, &RutosClient::sessionChanged, this, [this](bool active) {
        if (m_offline)
            return; // the offline banner already tells the story
        const ThemeTokens &t = Theme::tokens();
        m_dot->setColor(active ? t.good : t.bad);
        m_sessionLabel->setText(active ? tr("Online") : tr("Session lost"));
    });
    connect(m_client, &RutosClient::requestLogged, this,
            [this](const QString &method, const QString &path, int status, qint64 ms, bool ok,
                   const QString &error) {
                m_log->appendPlainText(QStringLiteral("%1  %2 %3  →  %4  %5 ms%6")
                                           .arg(QTime::currentTime().toString(QStringLiteral("HH:mm:ss")),
                                                method.leftJustified(4), path)
                                           .arg(status)
                                           .arg(ms)
                                           .arg(ok ? QString() : QStringLiteral("   ") + error));
                m_lastLabel->setText(QStringLiteral("%1 %2 · %3 ms").arg(method, path).arg(ms));
                // HTTP status 0 = no answer at all (timeout, refused, unreachable).
                if (status == 0 && !ok) {
                    if (++m_netFailures >= 2)
                        setOffline(true);
                    return;
                }
                m_netFailures = 0;
                if (m_offline)
                    setOffline(false);
                if (m_client->hasSession())
                    m_sessionLabel->setText(tr("Online · %1 ms").arg(ms));
            });

    // Heartbeat: keeps the session warm, detects a dead link even with no page open,
    // and retries quickly while offline.
    m_heartbeat = new QTimer(this);
    m_heartbeat->setInterval(30000);
    connect(m_heartbeat, &QTimer::timeout, this, &DeviceWindow::identify);
    m_heartbeat->start();

    // SMS watch: unread badge + notification, even when the SMS page is closed.
    m_smsTimer = new QTimer(this);
    m_smsTimer->setInterval(30000);
    connect(m_smsTimer, &QTimer::timeout, this, &DeviceWindow::pollMessages);
    m_smsTimer->start();
    QTimer::singleShot(1500, this, &DeviceWindow::pollMessages);

    new QShortcut(QKeySequence(QStringLiteral("Ctrl+W")), this, [this] {
        if (QMdiSubWindow *s = m_mdi->activeSubWindow())
            s->close();
    });
    new QShortcut(QKeySequence(QStringLiteral("Ctrl+Shift+F")), this,
                  [this] { m_floatButton->toggle(); });

    new QShortcut(QKeySequence(QStringLiteral("Ctrl+K")), this, [this] {
        m_search->setFocus();
        m_search->selectAll();
    });

    connect(m_specs, &SpecProvider::ready, this, &DeviceWindow::onSpecReady);
    connect(m_specs, &SpecProvider::progress, this, [this](const QString &text) {
        if (!m_spec)
            setSpecNavPlaceholder(tr("Loading router menu…"), QString(), text);
    });
    connect(m_specs, &SpecProvider::failed, this, [this](const QString &error) {
        if (!m_spec)
            setSpecNavPlaceholder(tr("Router menu unavailable · retry"), QStringLiteral("spec:retry"),
                                  tr("%1\nThe router menu is built from Teltonika's API specification for this "
                                     "model and firmware; the PC needs internet the first time.")
                                      .arg(error));
    });

    updateTitle();
    setMinimumSize(900, 560);
    QSettings s = settings();
    if (!m_embedded && !restoreGeometry(s.value(QStringLiteral("device/geometry")).toByteArray()))
        resize(1240, 800);
    identify();

    // After show(): requested --open pages come first, otherwise Overview; then the saved mode.
    const bool floating = s.value(QStringLiteral("device/floating"), false).toBool()
                          || qEnvironmentVariableIsSet("TELTOBOX_FLOATING");
    QTimer::singleShot(0, this, [this, floating] {
        // No --open pages: bring back what was open for this router last time.
        if (m_pages.isEmpty() && m_pendingSpecPages.isEmpty())
            restoreWorkspace();
        if (floating)
            m_floatButton->setChecked(true);
    });
}

DeviceWindow::~DeviceWindow()
{
    // Children are deleted by ~QWidget, after our members are gone: make sure none of their
    // signals (sub-window destroyed, activation, session changes) reaches this half-destroyed object.
    for (QMdiSubWindow *sub : m_mdi->subWindowList())
        sub->disconnect(this);
    m_mdi->disconnect(this);
    m_client->disconnect(this);
    m_client->logout();
}

QString DeviceWindow::workspaceGroup() const
{
    QString id = m_device.address;
    id.replace(QRegularExpression(QStringLiteral("[^A-Za-z0-9]")), QStringLiteral("_"));
    return QStringLiteral("workspace_") + id;
}

void DeviceWindow::closeEvent(QCloseEvent *e)
{
    QSettings s = settings();
    if (!m_embedded)
        s.setValue(QStringLiteral("device/geometry"), saveGeometry());
    s.setValue(QStringLiteral("device/floating"), isFloating());

    // Workspace of this router: open pages (the active one last, so it ends up on top) and
    // floating window positions.
    QStringList keys;
    QString activeKey;
    for (QMdiSubWindow *sub : m_mdi->subWindowList(QMdiArea::CreationOrder)) {
        rememberGeometry(sub);
        keys << sub->property("pageKey").toString();
    }
    if (QMdiSubWindow *a = m_mdi->activeSubWindow())
        activeKey = a->property("pageKey").toString();
    if (keys.removeOne(activeKey))
        keys << activeKey;
    QVariantMap geom;
    for (auto it = m_floatGeom.begin(); it != m_floatGeom.end(); ++it)
        geom.insert(it.key(), it.value());
    s.beginGroup(workspaceGroup());
    s.setValue(QStringLiteral("pages"), keys);
    s.setValue(QStringLiteral("geometry"), geom);
    s.endGroup();
    QMainWindow::closeEvent(e);
}

void DeviceWindow::restoreWorkspace()
{
    QSettings s = settings();
    s.beginGroup(workspaceGroup());
    const QStringList keys = s.value(QStringLiteral("pages")).toStringList();
    const QVariantMap geom = s.value(QStringLiteral("geometry")).toMap();
    s.endGroup();
    for (auto it = geom.begin(); it != geom.end(); ++it)
        m_floatGeom.insert(it.key(), it.value().toRect());
    if (keys.isEmpty()) {
        openPage(QStringLiteral("overview"));
        return;
    }
    for (const QString &key : keys) {
        if (key.startsWith(QLatin1String("cfg:")))
            openSpecPage(key.mid(4).split(u'/', Qt::SkipEmptyParts)); // waits for the router menu if needed
        else
            openPage(key);
    }
}

QWidget *DeviceWindow::buildSidebar()
{
    const ThemeTokens &t = Theme::tokens();
    auto *side = new QFrame(this);
    side->setObjectName(QStringLiteral("Sidebar"));
    side->setFixedWidth(232);
    auto *v = new QVBoxLayout(side);
    v->setContentsMargins(0, 18, 0, 12);
    v->setSpacing(0);

    // Device card
    auto *head = new QHBoxLayout;
    head->setContentsMargins(16, 0, 16, 0);
    head->setSpacing(10);
    auto *avatar = new QLabel(side);
    avatar->setPixmap(Icons::badge(QStringLiteral("router"), t.surface2, t.text, 40, 10));
    auto *names = new QVBoxLayout;
    names->setSpacing(1);
    m_title = makeLabel(QString(), QStringLiteral("H2"), side);
    m_subtitle = makeLabel(m_device.address, QStringLiteral("Muted"), side);
    names->addWidget(m_title);
    names->addWidget(m_subtitle);
    head->addWidget(avatar, 0, Qt::AlignTop);
    head->addLayout(names, 1);
    v->addLayout(head);

    auto *status = new QHBoxLayout;
    status->setContentsMargins(18, 12, 16, 8);
    status->setSpacing(8);
    m_dot = new StatusDot(side);
    m_dot->setColor(t.good);
    m_sessionLabel = makeLabel(tr("Online"), QStringLiteral("Muted"), side);
    status->addWidget(m_dot);
    status->addWidget(m_sessionLabel, 1);
    v->addLayout(status);

    // Quick search over every settings page and field (Ctrl+K)
    m_search = new QLineEdit(side);
    m_search->setPlaceholderText(tr("Search settings  (Ctrl+K)"));
    m_search->setClearButtonEnabled(true);
    m_search->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    auto *searchRow = new QHBoxLayout;
    searchRow->setContentsMargins(12, 2, 12, 6);
    searchRow->addWidget(m_search);
    v->addLayout(searchRow);
    m_searchPopup = new QListWidget(this);
    m_searchPopup->setWindowFlags(Qt::Popup | Qt::FramelessWindowHint);
    m_searchPopup->setFocusPolicy(Qt::NoFocus);
    m_searchPopup->setMinimumWidth(420);
    m_searchPopup->setUniformItemSizes(true);
    m_searchPopup->setStyleSheet(QStringLiteral("QListWidget { background: %1; border: 1px solid %2; padding: 4px; }"
                                                "QListWidget::item { padding: 6px 8px; border-radius: 5px; }"
                                                "QListWidget::item:selected { background: %3; color: %4; }")
                                     .arg(Theme::css(t.surface), Theme::css(t.borderStrong), Theme::css(t.selection),
                                          Theme::css(t.text)));
    m_searchPopup->hide();
    m_searchPopup->installEventFilter(this);
    connect(m_search, &QLineEdit::textEdited, this, &DeviceWindow::updateSearch);
    connect(m_search, &QLineEdit::returnPressed, this, [this] {
        if (m_searchPopup->isVisible() && m_searchPopup->count())
            openSearchResult(m_searchPopup->currentItem() ? m_searchPopup->currentItem() : m_searchPopup->item(0));
    });
    connect(m_searchPopup, &QListWidget::itemClicked, this, &DeviceWindow::openSearchResult);
    m_search->installEventFilter(this);

    // Navigation
    m_nav = new QListWidget(side);
    m_nav->setObjectName(QStringLiteral("NavList"));
    m_nav->installEventFilter(this); // compact rows when the window is too low for all of them
    for (auto sig : {&QAbstractItemModel::rowsInserted, &QAbstractItemModel::rowsRemoved})
        connect(m_nav->model(), sig, this, [this] { QMetaObject::invokeMethod(this, &DeviceWindow::fitNav, Qt::QueuedConnection); });
    m_nav->setIconSize(QSize(18, 18));
    m_nav->setFocusPolicy(Qt::NoFocus);
    m_nav->setVerticalScrollBarPolicy(Qt::ScrollBarAsNeeded);
    m_nav->setItemDelegate(new NavDelegate(m_nav));
    auto section = [this](const QString &text) {
        auto *it = new QListWidgetItem(text, m_nav);
        it->setFlags(Qt::NoItemFlags);
        QFont f = it->font();
        f.setPointSizeF(f.pointSizeF() - 0.5);
        f.setWeight(QFont::Medium);
        it->setFont(f);
    };
    auto item = [this, &t](const char *key, const QString &tip) {
        const PageDef *p = pageDef(QLatin1String(key));
        // Icons share the secondary text colour; Reboot asks for confirmation instead of being red.
        auto *it = new QListWidgetItem(Icons::get(QLatin1String(p->icon), t.muted), tr(p->title), m_nav);
        it->setData(KeyRole, QString::fromLatin1(key));
        it->setToolTip(tip);
    };
    section(tr("Monitor"));
    item("overview", tr("Uptime, resources, signal and device facts"));
    item("interfaces", tr("Network interfaces and traffic"));
    item("mobile", tr("Modem state and live signal"));
    item("wireless", tr("Wi-Fi interfaces"));
    item("gps", tr("GPS position"));
    item("clients", tr("Devices on the LAN: DHCP leases, ARP table, network scan; ping, Wake on LAN"));
    item("sms", tr("SMS inbox: read, reply, send"));
    item("usage", tr("Mobile data used per day, week, month"));
    item("log", tr("Router events log: system, connections, network"));
    // Pages of router extensions (packages from rut260-sdk); shown only when the router has them.
    section(tr("Extensions"));
    m_extHeader = m_nav->item(m_nav->count() - 1);
    m_extHeader->setHidden(true);
    item("starlink", tr("Starlink dish telemetry: state, latency, throughput, obstructions, events "
                        "(router package starlink-telemetry)"));
    m_nav->item(m_nav->count() - 1)->setHidden(true);
    section(tr("Configure"));
    m_configHeader = m_nav->item(m_nav->count() - 1);
    // The router's own menu (Status / Network / Services / System) is inserted here once the
    // API specification for this model + firmware is loaded.
    setSpecNavPlaceholder(tr("Loading router menu…"), QString());
    item("packages", tr("Install, update and remove packages (extensions)"));
    section(tr("Tools"));
    item("tools", tr("Ping, traceroute and DNS lookup from the router"));
    item("speedtest", tr("Measure the router's internet speed"));
    item("maintenance", tr("Download / restore configuration backups, upgrade the firmware"));
    item("snapshots", tr("Configuration snapshots: what changed, and when"));
    item("api", tr("Send raw requests to the RutOS API"));
    item("terminal", tr("SSH session to the router, right here"));
    item("reboot", tr("Reboot the router"));
    v->addWidget(m_nav, 1);

    connect(m_nav, &QListWidget::itemClicked, this, [this](QListWidgetItem *it) {
        const QString key = it->data(KeyRole).toString();
        if (it->data(MenuRole).toBool()) {
            showSpecMenu(it);
            return;
        }
        if (key == QLatin1String("spec:retry")) {
            setSpecNavPlaceholder(tr("Loading router menu…"), QString());
            m_specs->load(m_model, m_firmware);
            return;
        }
        if (!key.isEmpty())
            openPage(key);
    });

    // Footer
    auto footerButton = [side](const QString &icon, const QString &text) {
        auto *b = new QToolButton(side);
        b->setObjectName(QStringLiteral("SidebarButton"));
        b->setIcon(Icons::get(icon, Theme::tokens().muted));
        b->setText(text);
        b->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
        b->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        b->setFocusPolicy(Qt::NoFocus);
        return b;
    };
    auto *foot = new QVBoxLayout;
    foot->setContentsMargins(8, 8, 8, 0);
    foot->setSpacing(2);
    m_floatButton = footerButton(QStringLiteral("windows"), tr("Floating windows"));
    m_floatButton->setCheckable(true);
    m_floatButton->setToolTip(tr("Show pages as movable windows, like WinBox (Ctrl+Shift+F)"));
    m_logButton = footerButton(QStringLiteral("log"), tr("API log"));
    m_logButton->setCheckable(true);
    auto *disc = footerButton(QStringLiteral("logout"), tr("Disconnect"));
    if (m_embedded) {
        auto *home = footerButton(QStringLiteral("router"), tr("Routers"));
        home->setToolTip(tr("Back to the router list; this session stays open (Ctrl+Shift+R)"));
        connect(home, &QToolButton::clicked, this, &DeviceWindow::homeRequested);
        new QShortcut(QKeySequence(QStringLiteral("Ctrl+Shift+R")), this, [this] { emit homeRequested(); });
        foot->addWidget(home);
    }
    foot->addWidget(m_floatButton);
    foot->addWidget(m_logButton);
    foot->addWidget(disc);
    v->addLayout(foot);

    connect(m_floatButton, &QToolButton::toggled, this, &DeviceWindow::setFloating);
    connect(m_logButton, &QToolButton::toggled, this, [this](bool on) {
        if (m_logDock)
            m_logDock->setVisible(on);
    });
    connect(disc, &QToolButton::clicked, this, &QWidget::close);
    return side;
}

QWidget *DeviceWindow::buildBanner()
{
    const ThemeTokens &t = Theme::tokens();
    m_banner = new QFrame(this);
    QColor fill = t.warn;
    fill.setAlpha(t.dark ? 40 : 30);
    m_banner->setStyleSheet(QStringLiteral("QFrame { background: %1; border: none; border-bottom: 1px solid %2; }"
                                           "QLabel { background: transparent; border: none; }")
                                .arg(Theme::css(fill), Theme::css(t.warn)));
    auto *h = new QHBoxLayout(m_banner);
    h->setContentsMargins(16, 8, 12, 8);
    h->setSpacing(10);
    auto *icon = new QLabel(m_banner);
    icon->setPixmap(Icons::pixmap(QStringLiteral("info"), t.warn, 18));
    m_bannerText = new QLabel(m_banner);
    QFont f = m_bannerText->font();
    f.setWeight(QFont::Medium);
    m_bannerText->setFont(f);
    auto *retry = new QPushButton(Icons::get(QStringLiteral("refresh")), tr("Retry now"), m_banner);
    h->addWidget(icon);
    h->addWidget(m_bannerText, 1);
    h->addWidget(retry);
    connect(retry, &QPushButton::clicked, this, &DeviceWindow::identify);
    m_banner->hide();
    return m_banner;
}

void DeviceWindow::setOffline(bool offline)
{
    if (m_offline == offline)
        return;
    m_offline = offline;
    const ThemeTokens &t = Theme::tokens();
    if (offline) {
        m_offlineSince = QTime::currentTime();
        m_banner->show();
        m_heartbeat->setInterval(5000);
        if (!m_restartReason.isEmpty()) {
            // We asked for this (reboot, firmware upgrade, restored backup): no alarm.
            m_bannerText->setText(tr("%1: the router is restarting (since %2). Waiting for it to come back…")
                                      .arg(m_restartReason, m_offlineSince.toString(QStringLiteral("HH:mm:ss"))));
            m_dot->setColor(t.warn);
            m_sessionLabel->setText(tr("Restarting…"));
            return;
        }
        m_bannerText->setText(tr("Connection to %1 lost at %2. Retrying every few seconds…")
                                  .arg(m_device.address, m_offlineSince.toString(QStringLiteral("HH:mm:ss"))));
        m_dot->setColor(t.bad);
        m_sessionLabel->setText(tr("Offline · retrying"));
        Tray::instance()->notify(this, tr("%1 is offline").arg(windowTitle()),
                                 tr("No answer from %1 since %2.").arg(m_device.address, m_offlineSince.toString(QStringLiteral("HH:mm:ss"))),
                                 {}, true);
    } else {
        m_banner->hide();
        m_dot->setColor(t.good);
        m_sessionLabel->setText(tr("Online"));
        m_heartbeat->setInterval(30000);
        const int secs = m_offlineSince.secsTo(QTime::currentTime());
        if (!m_restartReason.isEmpty()) {
            const QString reason = std::exchange(m_restartReason, QString());
            statusBar()->showMessage(tr("%1: the router is back after %2 s").arg(reason).arg(qMax(0, secs)), 10000);
            Tray::instance()->notify(this, tr("%1 is back online").arg(windowTitle()),
                                     tr("%1 finished, the router answered again after %2 s.").arg(reason).arg(qMax(0, secs)));
            // The firmware may have changed: refresh what depends on it.
            identify();
            if (QMdiSubWindow *sub = m_pages.value(QStringLiteral("maintenance")))
                if (auto *m = sub->findChild<MaintenanceView *>()) {
                    m->refreshFirmware();
                    m->checkServer();
                    m->refreshBackupStatus();
                }
            return;
        }
        statusBar()->showMessage(tr("Connection restored after %1 s").arg(qMax(0, secs)), 6000);
        Tray::instance()->notify(this, tr("%1 is back online").arg(windowTitle()),
                                 tr("Connection restored after %1 s.").arg(qMax(0, secs)));
    }
}

void DeviceWindow::expectRestart(const QString &reason)
{
    m_restartReason = reason;
    m_heartbeat->setInterval(5000); // notice the restart (and the return) quickly
    m_sessionLabel->setText(tr("%1…").arg(reason));
    // If the router never went away, stop waiting after a while.
    QTimer::singleShot(15 * 60 * 1000, this, [this, reason] {
        if (!m_offline && m_restartReason == reason) {
            m_restartReason.clear();
            m_heartbeat->setInterval(30000);
        }
    });
}

FloatingFrame *DeviceWindow::frameOf(QMdiSubWindow *sub)
{
    return sub ? qobject_cast<FloatingFrame *>(sub->widget()) : nullptr;
}

bool DeviceWindow::isFloating() const
{
    return m_mdi->viewMode() == QMdiArea::SubWindowView;
}

QRect DeviceWindow::defaultFloatGeometry(const QString &key) const
{
    const PageDef *def = pageDef(key);
    const int sh = FloatingFrame::Shadow;
    QSize area = m_mdi->viewport()->size();
    if (area.width() < 400 || area.height() < 300)
        area = QSize(960, 680);
    const QSize vis = (def ? def->size : m_pageSizes.value(key, QSize(760, 480))).boundedTo(area - QSize(24, 24));

    // Cascade from the active window, or start near the top-left corner.
    QPoint pos(16, 16);
    if (QMdiSubWindow *active = m_mdi->activeSubWindow(); active && !active->isMaximized())
        pos = active->geometry().topLeft() + QPoint(sh, sh) + QPoint(32, 32);
    if (pos.x() + vis.width() > area.width() - 8)
        pos.setX(16);
    if (pos.y() + vis.height() > area.height() - 8)
        pos.setY(16);
    return QRect(pos - QPoint(sh, sh), vis + QSize(2 * sh, 2 * sh));
}

void DeviceWindow::rememberGeometry(QMdiSubWindow *sub)
{
    if (!sub || !isFloating() || sub->isMaximized())
        return;
    m_floatGeom.insert(sub->property("pageKey").toString(), sub->geometry());
}

QMdiSubWindow *DeviceWindow::showPage(const QString &key, QWidget *w)
{
    const PageDef *def = pageDef(key);
    return showPage(key, w, tr(def->title), QLatin1String(def->icon), def->size);
}

QMdiSubWindow *DeviceWindow::showPage(const QString &key, QWidget *w, const QString &title, const QString &iconName,
                                      QSize size)
{
    m_pageSizes.insert(key, size);
    const QIcon icon = Icons::get(iconName, Theme::tokens().muted);
    auto *frame = new FloatingFrame(w, title, icon);
    auto *sub = m_mdi->addSubWindow(frame, Qt::FramelessWindowHint);
    sub->setAttribute(Qt::WA_DeleteOnClose);
    sub->setAutoFillBackground(false);
    sub->setWindowTitle(title);
    sub->setWindowIcon(icon);
    sub->setProperty("pageKey", key);
    frame->setChrome(isFloating());
    m_pages.insert(key, sub);

    connect(sub, &QMdiSubWindow::windowStateChanged, frame,
            [frame](Qt::WindowStates, Qt::WindowStates now) {
                frame->setActive(now & Qt::WindowActive);
                frame->setMaximizedLook(now & Qt::WindowMaximized);
            });
    connect(frame, &FloatingFrame::geometryCommitted, this, [this, sub] { rememberGeometry(sub); });
    connect(sub, &QObject::destroyed, this, [this, key] {
        m_pages.remove(key);
        syncNav();
    });

    if (isFloating())
        sub->setGeometry(m_floatGeom.value(key, defaultFloatGeometry(key)));
    sub->show();
    m_mdi->setActiveSubWindow(sub);
    return sub;
}

void DeviceWindow::setFloating(bool floating)
{
    QMdiSubWindow *active = m_mdi->activeSubWindow();
    const QList<QMdiSubWindow *> subs = m_mdi->subWindowList(QMdiArea::CreationOrder);

    if (!floating) {
        for (QMdiSubWindow *s : subs)
            rememberGeometry(s);
        m_mdi->setViewMode(QMdiArea::TabbedView);
        m_mdi->setBackground(Theme::tokens().bg);
        if (QTabBar *bar = m_mdi->findChild<QTabBar *>()) {
            bar->setExpanding(false);
            bar->setElideMode(Qt::ElideRight);
        }
        for (QMdiSubWindow *s : subs)
            if (FloatingFrame *f = frameOf(s))
                f->setChrome(false);
    } else {
        m_mdi->setViewMode(QMdiArea::SubWindowView);
        m_mdi->setBackground(dotGrid());
        for (QMdiSubWindow *s : subs) {
            if (FloatingFrame *f = frameOf(s))
                f->setChrome(true);
            s->showNormal();
        }
        // Place windows: remembered geometry, otherwise a fresh cascade.
        int n = 0;
        for (QMdiSubWindow *s : subs) {
            const QString key = s->property("pageKey").toString();
            if (m_floatGeom.contains(key)) {
                s->setGeometry(m_floatGeom.value(key));
            } else {
                QRect g = defaultFloatGeometry(key);
                g.moveTopLeft(QPoint(16 + 32 * n, 16 + 32 * n) - QPoint(FloatingFrame::Shadow, FloatingFrame::Shadow));
                s->setGeometry(g);
                ++n;
            }
        }
    }
    if (active)
        m_mdi->setActiveSubWindow(active);
    if (m_floatButton && m_floatButton->isChecked() != floating) {
        QSignalBlocker block(m_floatButton);
        m_floatButton->setChecked(floating);
    }
}

void DeviceWindow::tileWindows()
{
    // Grid that fills the area; shadow margins overlap so the visible gaps stay even.
    const QList<QMdiSubWindow *> subs = m_mdi->subWindowList(QMdiArea::CreationOrder);
    if (subs.isEmpty())
        return;
    const int n = int(subs.size());
    const int cols = int(std::ceil(std::sqrt(double(n))));
    const int rows = (n + cols - 1) / cols;
    const QSize area = m_mdi->viewport()->size();
    const int gap = 8, sh = FloatingFrame::Shadow;
    const int cw = (area.width() - gap * (cols + 1)) / cols;
    const int ch = (area.height() - gap * (rows + 1)) / rows;
    for (int i = 0; i < n; ++i) {
        const int r = i / cols, c = i % cols;
        subs[i]->showNormal();
        subs[i]->setGeometry(gap + c * (cw + gap) - sh, gap + r * (ch + gap) - sh, cw + 2 * sh, ch + 2 * sh);
        rememberGeometry(subs[i]);
    }
}

void DeviceWindow::cascadeWindows()
{
    int n = 0;
    for (QMdiSubWindow *s : m_mdi->subWindowList(QMdiArea::CreationOrder)) {
        QRect g = defaultFloatGeometry(s->property("pageKey").toString());
        g.moveTopLeft(QPoint(16 + 32 * n, 16 + 32 * n) - QPoint(FloatingFrame::Shadow, FloatingFrame::Shadow));
        s->showNormal();
        s->setGeometry(g);
        s->raise();
        rememberGeometry(s);
        ++n;
    }
}

void DeviceWindow::showAreaMenu(const QPoint &pos)
{
    if (!isFloating())
        return;
    QMenu menu(this);
    const bool any = !m_mdi->subWindowList().isEmpty();
    menu.addAction(Icons::get(QStringLiteral("tile")), tr("Tile windows"), this, &DeviceWindow::tileWindows)->setEnabled(any);
    menu.addAction(Icons::get(QStringLiteral("cascade")), tr("Cascade windows"), this, &DeviceWindow::cascadeWindows)->setEnabled(any);
    menu.addAction(Icons::get(QStringLiteral("x")), tr("Close all"), m_mdi, &QMdiArea::closeAllSubWindows)->setEnabled(any);
    menu.addSeparator();
    menu.addAction(Icons::get(QStringLiteral("tabs")), tr("Back to tabs"), this, [this] { m_floatButton->setChecked(false); });
    menu.exec(m_mdi->viewport()->mapToGlobal(pos));
}

void DeviceWindow::syncNav()
{
    QMdiSubWindow *active = m_mdi->activeSubWindow();
    QString key = active ? active->property("pageKey").toString() : QString();
    // A router settings page highlights its top-level menu entry ("Network", ...).
    if (key.startsWith(QLatin1String("cfg:")))
        key = QStringLiteral("menu:") + key.mid(4).section(u'/', 0, 0);
    for (int i = 0; i < m_nav->count(); ++i) {
        QListWidgetItem *it = m_nav->item(i);
        if (!key.isEmpty() && it->data(KeyRole).toString() == key) {
            m_nav->setCurrentItem(it);
            return;
        }
    }
    m_nav->clearSelection();
}

void DeviceWindow::openPage(const QString &key)
{
    // The DHCP leases page grew into Clients (old workspaces / links still say "dhcp").
    if (key == QLatin1String("dhcp")) {
        openPage(QStringLiteral("clients"));
        return;
    }
    // "backup" / "firmware": the Backup & Firmware page on that tab.
    if (key == QLatin1String("backup") || key == QLatin1String("firmware")) {
        openPage(QStringLiteral("maintenance"));
        QMdiSubWindow *sub = m_pages.value(QStringLiteral("maintenance"));
        if (auto *m = sub ? sub->findChild<MaintenanceView *>() : nullptr)
            m->showTab(key);
        return;
    }
    // Deep link into the router settings: "settings:Network/Firewall/Port Forwards#Actions".
    if (key.startsWith(QLatin1String("settings:"))) {
        const QString rest = key.mid(9);
        openSpecPage(rest.section(u'#', 0, 0).split(u'/', Qt::SkipEmptyParts), rest.section(u'#', 1));
        return;
    }
    // "ping:8.8.8.8", "traceroute:host", "nslookup:host" (command line / links).
    for (const char *tool : {"ping", "traceroute", "nslookup"}) {
        const QString prefix = QLatin1String(tool) + u':';
        if (key.startsWith(prefix)) {
            openTool(QLatin1String(tool), key.mid(prefix.size()));
            return;
        }
    }
    if (key == QLatin1String("settings")) {
        m_search->setFocus();
        return;
    }
    if (key == QLatin1String("reboot")) {
        rebootDevice();
        syncNav();
        return;
    }
    const PageDef *def = pageDef(key);
    if (!def)
        return;

    if (QMdiSubWindow *existing = m_pages.value(key)) {
        m_mdi->setActiveSubWindow(existing);
        existing->raise();
        return;
    }

    QWidget *w = nullptr;
    if (key == QLatin1String("overview")) {
        w = new DashboardView(m_client);
    } else if (key == QLatin1String("interfaces")) {
        w = new InterfacesView(m_client);
    } else if (key == QLatin1String("mobile")) {
        w = new MobileView(m_client);
    } else if (key == QLatin1String("packages")) {
        auto *pkgs = new PackagesView(m_client);
        connect(pkgs, &PackagesView::packagesChanged, this, &DeviceWindow::checkExtensions);
        w = pkgs;
    } else if (key == QLatin1String("starlink")) {
        w = new StarlinkView(m_client);
    } else if (key == QLatin1String("api")) {
        w = new ApiExplorer(m_client);
    } else if (key == QLatin1String("log")) {
        w = new LogView(m_client);
    } else if (key == QLatin1String("sms")) {
        auto *sms = new MessagesView(m_client);
        connect(sms, &MessagesView::unreadChanged, this, &DeviceWindow::setSmsBadge);
        w = sms;
    } else if (key == QLatin1String("usage")) {
        w = new UsageView(m_client);
    } else if (key == QLatin1String("tools")) {
        w = new ToolsView(m_client);
    } else if (key == QLatin1String("snapshots")) {
        auto *snaps = new SnapshotsView(m_client, m_device.address, m_device.name, m_device.address);
        if (m_spec)
            snaps->setSpec(m_spec, m_model, m_firmware);
        connect(snaps, &SnapshotsView::openSettingsRequested, this,
                [this](const QStringList &menu) { openSpecPage(menu); });
        w = snaps;
    } else if (key == QLatin1String("terminal")) {
        auto *ssh = new SshView(m_device.host(), m_device.sshUser, m_device.password);
        connect(ssh, &SshView::externalRequested, this, &DeviceWindow::openTerminal);
        w = ssh;
    } else if (key == QLatin1String("clients")) {
        auto *c = new ClientsView(m_client);
        connect(c, &ClientsView::toolRequested, this, &DeviceWindow::openTool);
        w = c;
    } else if (key == QLatin1String("speedtest")) {
        w = new SpeedTestView(m_client);
    } else if (key == QLatin1String("maintenance")) {
        auto *m = new MaintenanceView(m_client);
        m->setDevice(m_device.name, m_model, m_device.host());
        connect(m, &MaintenanceView::restartExpected, this, &DeviceWindow::expectRestart);
        w = m;
    } else if (def->endpoint) {
        auto *table = new JsonTableView(m_client, QLatin1String(def->endpoint));
        table->setAutoRefresh(def->refresh);
        connect(table, &JsonTableView::toolRequested, this, &DeviceWindow::openTool);
        w = table;
    }
    if (w)
        showPage(key, w);
}

void DeviceWindow::openTool(const QString &tool, const QString &host)
{
    openPage(QStringLiteral("tools"));
    QMdiSubWindow *sub = m_pages.value(QStringLiteral("tools"));
    if (auto *tools = sub ? sub->findChild<ToolsView *>() : nullptr) {
        if (!host.isEmpty() && !tools->isRunning())
            tools->run(tool, host);
    }
}

// ---------------------------------------------------------------------------
// Router menu (from the API spec) — WinBox-style flyouts in the sidebar
// ---------------------------------------------------------------------------

void DeviceWindow::setSpecNavPlaceholder(const QString &text, const QString &key, const QString &tooltip)
{
    // Drop whatever router-menu rows are there (placeholder or the menu itself).
    for (int i = m_nav->count() - 1; i >= 0; --i) {
        QListWidgetItem *it = m_nav->item(i);
        const QString k = it->data(KeyRole).toString();
        if (it->data(MenuRole).toBool() || it->data(Qt::UserRole + 10).toBool())
            delete m_nav->takeItem(i);
        Q_UNUSED(k);
    }
    if (text.isEmpty())
        return;
    auto *ph = new QListWidgetItem(Icons::get(key.isEmpty() ? QStringLiteral("refresh") : QStringLiteral("info"),
                                              key.isEmpty() ? Theme::tokens().muted : Theme::tokens().warn),
                                   text);
    ph->setData(Qt::UserRole + 10, true); // placeholder marker
    ph->setData(KeyRole, key);
    ph->setToolTip(tooltip);
    ph->setForeground(key.isEmpty() ? Theme::tokens().muted : Theme::tokens().warn);
    m_nav->insertItem(m_nav->row(m_configHeader) + 1, ph);
}

bool DeviceWindow::nodeUsable(const SpecMenuNode &node) const
{
    if (!ConfigPage::usableEndpoints(*m_spec, node, m_model).isEmpty())
        return true;
    for (const SpecMenuNode &c : node.children)
        if (nodeUsable(c))
            return true;
    return false;
}

const SpecMenuNode *DeviceWindow::nodeFor(const QStringList &path) const
{
    if (!m_spec)
        return nullptr;
    const SpecMenuNode *node = &m_spec->menu();
    for (const QString &title : path) {
        const SpecMenuNode *next = nullptr;
        for (const SpecMenuNode &c : node->children)
            if (c.title.compare(title, Qt::CaseInsensitive) == 0)
                next = &c;
        if (!next)
            return nullptr;
        node = next;
    }
    return node;
}

void DeviceWindow::onSpecReady(QSharedPointer<ApiSpec> spec)
{
    m_spec = spec;
    if (QMdiSubWindow *sub = m_pages.value(QStringLiteral("snapshots")))
        if (auto *snaps = sub->findChild<SnapshotsView *>())
            snaps->setSpec(spec, m_model, m_firmware);
    m_searchIndex.clear();
    setSpecNavPlaceholder(QString(), QString());

    // Top-level entries in WebUI order; each opens a flyout with its groups.
    static const QStringList order{"Status", "Network", "Services", "System"};
    int row = m_nav->row(m_configHeader) + 1;
    for (const QString &top : order) {
        const SpecMenuNode *node = nodeFor({top});
        if (!node || !nodeUsable(*node))
            continue;
        auto *it = new QListWidgetItem(Icons::get(iconForTop(top)), top);
        it->setData(KeyRole, QStringLiteral("menu:") + top);
        it->setData(MenuRole, true);
        it->setToolTip(tr("%1 pages of the router").arg(top));
        m_nav->insertItem(row++, it);
    }
    statusBar()->showMessage(tr("Router menu loaded from %1 (RutOS %2, API v%3)")
                                 .arg(spec->sourceName, spec->firmware(), spec->apiVersion()),
                             6000);
    for (const auto &[path, tab] : std::exchange(m_pendingSpecPages, {}))
        openSpecPage(path, tab);
    syncNav();

    // Dev hooks for screenshots (--grab): TELTOBOX_DEMO_MENU="Network/Firewall", TELTOBOX_DEMO_SEARCH="mtu".
    if (qEnvironmentVariableIsSet("TELTOBOX_DEMO_MENU")) {
        QTimer::singleShot(800, this, [this] {
            const QStringList path = qEnvironmentVariable("TELTOBOX_DEMO_MENU").split(u'/');
            for (int i = 0; i < m_nav->count(); ++i)
                if (m_nav->item(i)->data(KeyRole).toString() == QStringLiteral("menu:") + path.first())
                    showSpecMenu(m_nav->item(i));
            if (path.size() < 2)
                return;
            QTimer::singleShot(300, this, [this, path] {
                for (QMenu *m : findChildren<QMenu *>())
                    for (QAction *a : m->actions())
                        if (a->text() == path[1] && a->menu()) {
                            m->setActiveAction(a);
                            a->menu()->popup(m->mapToGlobal(m->actionGeometry(a).topRight()));
                        }
            });
        });
    }
    if (qEnvironmentVariableIsSet("TELTOBOX_DEMO_SEARCH")) {
        QTimer::singleShot(800, this, [this] {
            m_search->setText(qEnvironmentVariable("TELTOBOX_DEMO_SEARCH"));
            updateSearch(m_search->text());
        });
    }
}

void DeviceWindow::fillSpecMenu(QMenu *menu, const SpecMenuNode &node)
{
    // Alphabetical, like WinBox flyouts.
    std::vector<const SpecMenuNode *> children;
    for (const SpecMenuNode &c : node.children)
        if (nodeUsable(c))
            children.push_back(&c);
    std::sort(children.begin(), children.end(), [](const SpecMenuNode *a, const SpecMenuNode *b) {
        return a->title.localeAwareCompare(b->title) < 0;
    });

    for (const SpecMenuNode *c : children) {
        const bool ownPage = !ConfigPage::usableEndpoints(*m_spec, *c, m_model).isEmpty();
        std::vector<const SpecMenuNode *> sub;
        for (const SpecMenuNode &g : c->children)
            if (nodeUsable(g))
                sub.push_back(&g);
        // "Interfaces › Interfaces": a group whose only page has its own name is one entry.
        if (!ownPage && sub.size() == 1 && sub.front()->children.empty() && sub.front()->title == c->title) {
            const QStringList path = sub.front()->path;
            menu->addAction(c->title, this, [this, path] { openSpecPage(path); });
            continue;
        }
        if (sub.empty()) {
            const QStringList path = c->path;
            menu->addAction(c->title, this, [this, path] { openSpecPage(path); });
            continue;
        }
        QMenu *submenu = menu->addMenu(c->title);
        if (ownPage) {
            const QStringList path = c->path;
            submenu->addAction(c->title, this, [this, path] { openSpecPage(path); });
            submenu->addSeparator();
        }
        fillSpecMenu(submenu, *c);
    }
}

void DeviceWindow::showSpecMenu(QListWidgetItem *item)
{
    const SpecMenuNode *node = nodeFor({item->data(KeyRole).toString().mid(5)});
    if (!node)
        return;
    auto *menu = new QMenu(this);
    menu->setAttribute(Qt::WA_DeleteOnClose);
    menu->setMinimumWidth(210);
    fillSpecMenu(menu, *node);
    // Open to the right of the sidebar, aligned with the clicked row (WinBox 4 style).
    const QRect r = m_nav->visualItemRect(item);
    menu->popup(m_nav->viewport()->mapToGlobal(QPoint(m_nav->viewport()->width() + 6, r.top() - 4)));
}

void DeviceWindow::openSpecPage(const QStringList &path, const QString &tab)
{
    if (!m_spec) {
        m_pendingSpecPages.append({path, tab}); // opened as soon as the router menu is loaded
        return;
    }
    const SpecMenuNode *node = nodeFor(path);
    if (!node || ConfigPage::usableEndpoints(*m_spec, *node, m_model).isEmpty()) {
        statusBar()->showMessage(tr("No such settings page: %1").arg(path.join(QStringLiteral(" › "))), 6000);
        return;
    }
    const QString key = QStringLiteral("cfg:") + node->path.join(u'/');
    QMdiSubWindow *sub = m_pages.value(key);
    if (sub) {
        m_mdi->setActiveSubWindow(sub);
        sub->raise();
    } else {
        // "Firewall · Port Forwards" reads better than just "Port Forwards" in tabs and title bars.
        const QString title = node->path.size() >= 3 ? QStringLiteral("%1 · %2").arg(node->path[node->path.size() - 2], node->title)
                                                     : node->title;
        auto *page = new ConfigPage(m_client, m_spec, *node, m_model);
        connect(page, &ConfigPage::packagesRequested, this, [this](const QString &search) {
            openPage(QStringLiteral("packages"));
            if (QMdiSubWindow *s = m_pages.value(QStringLiteral("packages")))
                if (auto *pv = s->findChild<PackagesView *>())
                    pv->setSearch(search);
        });
        sub = showPage(key, page, title, iconForTop(node->path.value(0)),
                       kSpecPageSize);
        sub->setToolTip(node->path.join(QStringLiteral(" › ")));
    }
    if (!tab.isEmpty())
        if (auto *tabs = sub->findChild<QTabWidget *>())
            for (int i = 0; i < tabs->count(); ++i)
                if (tabs->tabText(i).startsWith(tab, Qt::CaseInsensitive))
                    tabs->setCurrentIndex(i);
}

// ---------------------------------------------------------------------------
// Quick search
// ---------------------------------------------------------------------------

void DeviceWindow::updateSearch(const QString &text)
{
    const QString q = text.trimmed();
    if (q.isEmpty() || !m_spec) {
        m_searchPopup->hide();
        if (!m_spec && !q.isEmpty())
            statusBar()->showMessage(tr("The router menu is still loading…"), 3000);
        return;
    }
    // Every usable page with its menu path and field names (built once per spec).
    if (m_searchIndex.isEmpty()) {
        std::function<void(const SpecMenuNode &)> walk = [&](const SpecMenuNode &n) {
            if (!n.path.isEmpty() && n.path.first() != QLatin1String("Other")
                && !ConfigPage::usableEndpoints(*m_spec, n, m_model).isEmpty())
                m_searchIndex.insert(n.path.join(u'/'), ConfigPage::searchWords(*m_spec, n, m_model));
            for (const SpecMenuNode &c : n.children)
                walk(c);
        };
        walk(m_spec->menu());
    }

    struct Hit {
        int rank;
        QString path;
        QString hint;
    };
    QList<Hit> hits;
    for (auto it = m_searchIndex.begin(); it != m_searchIndex.end(); ++it) {
        const QString title = it.key().section(u'/', -1);
        if (title.contains(q, Qt::CaseInsensitive)) {
            hits.append({title.startsWith(q, Qt::CaseInsensitive) ? 0 : 1, it.key(), QString()});
        } else if (it.key().contains(q, Qt::CaseInsensitive)) {
            hits.append({2, it.key(), QString()});
        } else {
            // Name the matching field, so it is clear why the page is listed.
            for (const QString &w : it.value().split(u'\n'))
                if (w.contains(q, Qt::CaseInsensitive)) {
                    hits.append({3, it.key(), w});
                    break;
                }
        }
    }
    std::sort(hits.begin(), hits.end(), [](const Hit &a, const Hit &b) {
        return a.rank != b.rank ? a.rank < b.rank : a.path < b.path;
    });

    m_searchPopup->clear();
    for (const Hit &h : hits.mid(0, 40)) {
        const QStringList parts = h.path.split(u'/');
        QString text = parts.last() + QStringLiteral("    ") + parts.mid(0, parts.size() - 1).join(QStringLiteral(" › "));
        if (!h.hint.isEmpty())
            text += tr("    · field “%1”").arg(h.hint);
        auto *it = new QListWidgetItem(Icons::get(iconForTop(parts.first()), Theme::tokens().muted), text, m_searchPopup);
        it->setData(SearchPathRole, h.path);
    }
    if (hits.isEmpty()) {
        auto *it = new QListWidgetItem(tr("Nothing found for “%1”").arg(q), m_searchPopup);
        it->setFlags(Qt::NoItemFlags);
    }
    m_searchPopup->setCurrentRow(0);
    const int rows = qMin(12, m_searchPopup->count());
    m_searchPopup->resize(qMax(420, m_search->width()), rows * 32 + 10);
    m_searchPopup->move(m_search->mapToGlobal(QPoint(0, m_search->height() + 4)));
    if (!m_searchPopup->isVisible())
        m_searchPopup->show();
}

void DeviceWindow::openSearchResult(QListWidgetItem *item)
{
    if (!item || item->data(SearchPathRole).toString().isEmpty())
        return;
    m_searchPopup->hide();
    openSpecPage(item->data(SearchPathRole).toString().split(u'/'));
    m_search->clear();
    m_mdi->setFocus();
}

void DeviceWindow::fitNav()
{
    // Normal rows if everything fits, else tighter ones (so Tools / Reboot stay reachable on
    // small screens and with the wider Linux fonts).
    auto apply = [this](const char *density) {
        if (m_nav->property("density").toString() == QLatin1String(density))
            return;
        m_nav->setProperty("density", QString::fromLatin1(density));
        m_nav->style()->unpolish(m_nav);
        m_nav->style()->polish(m_nav);
        m_nav->doItemsLayout();
    };
    auto needed = [this] {
        int h = 0;
        for (int i = 0; i < m_nav->count(); ++i)
            if (!m_nav->item(i)->isHidden())
                h += m_nav->sizeHintForRow(i);
        return h;
    };
    // Roomiest rows that still fit.
    for (const char *density : {"", "compact"}) {
        apply(density);
        if (needed() <= m_nav->viewport()->height())
            return;
    }
    apply("tight");
}

bool DeviceWindow::eventFilter(QObject *watched, QEvent *e)
{
    if (watched == m_nav && (e->type() == QEvent::Resize || e->type() == QEvent::Show)) {
        QMetaObject::invokeMethod(this, &DeviceWindow::fitNav, Qt::QueuedConnection);
        return false;
    }
    // The popup grabs the keyboard while open: arrows / Enter / Esc drive the list,
    // everything else keeps typing into the search box.
    if (watched == m_searchPopup && e->type() == QEvent::KeyPress) {
        auto *ke = static_cast<QKeyEvent *>(e);
        switch (ke->key()) {
        case Qt::Key_Up:
        case Qt::Key_Down:
        case Qt::Key_PageUp:
        case Qt::Key_PageDown:
            return false;
        case Qt::Key_Return:
        case Qt::Key_Enter:
            openSearchResult(m_searchPopup->currentItem());
            return true;
        case Qt::Key_Escape:
            m_searchPopup->hide();
            m_search->setFocus();
            return true;
        default:
            QApplication::sendEvent(m_search, e);
            updateSearch(m_search->text());
            return true;
        }
    }
    if (watched == m_search && e->type() == QEvent::KeyPress) {
        auto *ke = static_cast<QKeyEvent *>(e);
        if (ke->key() == Qt::Key_Down && !m_search->text().isEmpty()) {
            updateSearch(m_search->text());
            return true;
        }
        if (ke->key() == Qt::Key_Escape) {
            m_search->clear();
            m_searchPopup->hide();
            return true;
        }
    }
    return QMainWindow::eventFilter(watched, e);
}

void DeviceWindow::openTerminal()
{
    const QString target = QStringLiteral("%1@%2").arg(m_device.sshUser, m_device.host());
#ifdef Q_OS_WIN
    const QString wt = QStandardPaths::findExecutable(QStringLiteral("wt"));
    bool ok = false;
    if (!wt.isEmpty())
        ok = QProcess::startDetached(wt, {QStringLiteral("ssh"), target});
    else
        ok = QProcess::startDetached(QStringLiteral("cmd.exe"),
                                     {QStringLiteral("/c"), QStringLiteral("start"),
                                      QStringLiteral("TeltoBox SSH"), QStringLiteral("ssh"), target});
#else
    const bool ok = QProcess::startDetached(QStringLiteral("x-terminal-emulator"),
                                            {QStringLiteral("-e"), QStringLiteral("ssh"), target});
#endif
    statusBar()->showMessage(ok ? tr("Opened SSH session to %1").arg(target)
                                : tr("Could not start ssh (is the OpenSSH client installed?)"),
                             5000);
}

void DeviceWindow::rebootDevice()
{
    QMessageBox box(QMessageBox::Warning, tr("Reboot router"),
                    tr("Reboot %1 now?").arg(m_device.name.isEmpty() ? m_device.address : m_device.name),
                    QMessageBox::Cancel, this);
    box.setInformativeText(tr("The router will be unreachable for about a minute."));
    QPushButton *yes = box.addButton(tr("Reboot"), QMessageBox::AcceptRole);
    yes->setObjectName(QStringLiteral("Primary"));
    box.setDefaultButton(QMessageBox::Cancel);
    box.exec();
    if (box.clickedButton() != yes)
        return;
    m_client->post(Endpoints::Reboot, QJsonObject{}, this, [this](const ApiResult &r) {
        if (r.ok) {
            statusBar()->showMessage(tr("Reboot command accepted"), 8000);
            expectRestart(tr("Reboot"));
        }
        else
            QMessageBox::critical(this, tr("Reboot"), tr("Reboot failed: %1").arg(r.error));
    });
}

void DeviceWindow::identify()
{
    m_client->get(Endpoints::DeviceStatus, this, [this](const ApiResult &r) {
        if (!r.ok)
            return;
        // "RUT260", not "Teltonika RUT2M": the spec's device lists (= which menu pages exist)
        // and Teltonika's spec index use the product name.
        const QString model = JsonUtil::productModel(r.data);
        QString firmware = JsonUtil::text(JsonUtil::at(r.data, QStringLiteral("static.fw_version")));
        if (firmware.isEmpty())
            firmware = JsonUtil::text(JsonUtil::findKey(r.data, {"fw_version", "firmware", "fw"}));
        if (!firmware.isEmpty())
            m_firmware = firmware;
        if (!model.isEmpty() && model != m_model) {
            m_model = model;
            updateTitle();
            emit modelDetected(model);
        }
        if (!m_optionalChecked) {
            m_optionalChecked = true;
            checkOptionalPages();
            checkExtensions();
        }
        // The settings pages are generated from the API spec of this model + firmware.
        if (!m_specRequested && !m_model.isEmpty()) {
            m_specRequested = true;
            m_specs->load(m_model, m_firmware);
        }
    });
}

void DeviceWindow::checkOptionalPages()
{
    const QList<QPair<const char *, QString>> optional{
        {"gps", QLatin1String(Endpoints::Gps)},
        {"wireless", QLatin1String(Endpoints::Wireless)},
        {"sms", QStringLiteral("/api/messages/status")},
        {"usage", QStringLiteral("/api/data_usage/day/status")},
        {"speedtest", QStringLiteral("/api/speedtest/status")},
    };
    for (const auto &[key, endpoint] : optional) {
        const QString k = QLatin1String(key);
        m_client->get(endpoint, this, [this, k](const ApiResult &r) {
            if (r.ok || !(r.errorCode == 122 || r.httpStatus == 404))
                return; // there, or just a hiccup: keep the page
            for (int i = 0; i < m_nav->count(); ++i)
                if (m_nav->item(i)->data(KeyRole).toString() == k) {
                    m_nav->item(i)->setHidden(true);
                    break;
                }
            QMetaObject::invokeMethod(this, &DeviceWindow::fitNav, Qt::QueuedConnection);
        });
    }
}

void DeviceWindow::checkExtensions()
{
    // Extension pages are hidden until the router proves it has the package: a missing
    // endpoint answers 404 / code 122, an installed one answers 200.
    const QList<QPair<const char *, QString>> extensions{
        {"starlink", StarlinkView::detectEndpoint()},
    };
    for (const auto &[key, endpoint] : extensions) {
        const QString k = QLatin1String(key);
        m_client->get(endpoint, this, [this, k](const ApiResult &r) {
            if (!r.ok && !(r.errorCode == 122 || r.httpStatus == 404))
                return; // a hiccup: leave the menu as it is
            bool anyVisible = false;
            for (int i = 0; i < m_nav->count(); ++i) {
                QListWidgetItem *it = m_nav->item(i);
                if (it->data(KeyRole).toString() == k)
                    it->setHidden(!r.ok);
            }
            // The section header follows its items.
            const int first = m_nav->row(m_extHeader) + 1;
            for (int i = first; i < m_nav->count() && m_nav->item(i)->flags() != Qt::NoItemFlags; ++i)
                anyVisible |= !m_nav->item(i)->isHidden();
            m_extHeader->setHidden(!anyVisible);
            QMetaObject::invokeMethod(this, &DeviceWindow::fitNav, Qt::QueuedConnection);
            emit extensionsChecked();
        });
    }
}

bool DeviceWindow::isNavVisible(const QString &key) const
{
    for (int i = 0; i < m_nav->count(); ++i)
        if (m_nav->item(i)->data(KeyRole).toString() == key)
            return !m_nav->item(i)->isHidden();
    return false;
}

void DeviceWindow::updateTitle()
{
    const QString main = !m_device.name.isEmpty() ? m_device.name
                         : !m_model.isEmpty()     ? m_model
                                                  : m_device.address;
    m_title->setText(main);
    QStringList sub{m_device.address};
    if (!m_model.isEmpty() && main != m_model)
        sub.prepend(m_model);
    m_subtitle->setText(sub.join(QStringLiteral(" · ")));

    QString title = QStringLiteral("%1@%2").arg(m_client->username(), m_device.address);
    if (!m_model.isEmpty())
        title += QStringLiteral(" · %1").arg(m_model);
    setWindowTitle(title + QStringLiteral(" — TeltoBox"));
}

// ---------------------------------------------------------------------------
// SMS watch
// ---------------------------------------------------------------------------

void DeviceWindow::pollMessages()
{
    if (m_offline || !m_client->hasSession())
        return;
    m_client->get(QStringLiteral("/api/messages/status"), this, [this](const ApiResult &r) {
        if (!r.ok) {
            if (r.errorCode == 122 || r.httpStatus == 404)
                m_smsTimer->stop(); // no modem / no SMS API on this router
            return;
        }
        int unread = 0;
        QList<QJsonObject> fresh;
        for (const QJsonValue &v : r.data.toArray()) {
            const QJsonObject m = v.toObject();
            const QString key = JsonUtil::text(m.value(QStringLiteral("modem_id"))) + u'|'
                                + JsonUtil::text(m.value(QStringLiteral("id"))) + u'|'
                                + JsonUtil::text(m.value(QStringLiteral("date")));
            const bool isUnread = MessagesView::isUnread(JsonUtil::text(m.value(QStringLiteral("status"))));
            unread += isUnread ? 1 : 0;
            if (!m_smsSeen.contains(key)) {
                m_smsSeen.insert(key);
                if (m_smsLoaded && isUnread)
                    fresh << m;
            }
        }
        m_smsLoaded = true;
        setSmsBadge(unread);
        if (fresh.isEmpty())
            return;
        // Open SMS page already reloads by itself; still tell the user when they look elsewhere.
        const QJsonObject &m = fresh.last();
        const QString title = fresh.size() == 1
                                  ? tr("SMS from %1").arg(JsonUtil::text(m.value(QStringLiteral("sender"))))
                                  : tr("%1 new SMS on %2").arg(fresh.size()).arg(windowTitle());
        QString text = JsonUtil::text(m.value(QStringLiteral("message")));
        if (text.size() > 160)
            text = text.left(157) + QStringLiteral("…");
        QPointer<DeviceWindow> self(this);
        Tray::instance()->notify(this, title, text, [self] {
            if (self)
                self->openPage(QStringLiteral("sms"));
        });
        if (QMdiSubWindow *sub = m_pages.value(QStringLiteral("sms")))
            if (auto *view = sub->findChild<MessagesView *>())
                view->refresh();
    });
}

void DeviceWindow::setSmsBadge(int unread)
{
    for (int i = 0; i < m_nav->count(); ++i) {
        QListWidgetItem *it = m_nav->item(i);
        if (it->data(KeyRole).toString() == QLatin1String("sms")) {
            it->setData(BadgeRole, unread);
            it->setToolTip(unread > 0 ? tr("SMS inbox: %n unread", nullptr, unread) : tr("SMS inbox: read, reply, send"));
        }
    }
}

int DeviceWindow::smsBadge() const
{
    for (int i = 0; i < m_nav->count(); ++i)
        if (m_nav->item(i)->data(KeyRole).toString() == QLatin1String("sms"))
            return m_nav->item(i)->data(BadgeRole).toInt();
    return 0;
}
