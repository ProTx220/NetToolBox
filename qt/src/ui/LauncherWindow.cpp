#include "LauncherWindow.h"
#include "BatchBackupDialog.h"
#include "DeviceWindow.h"
#include "FleetView.h"
#include "Tray.h"
#include "api/FleetAlerts.h"
#include "FleetScheduler.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/Format.h"
#include "net/NeighborScanner.h"
#include "net/ReachabilityProbe.h"

#include <QAction>
#include <QApplication>
#include <QCheckBox>
#include <QComboBox>
#include <QHBoxLayout>
#include <QHostAddress>
#include <QInputDialog>
#include <QKeyEvent>
#include <QLabel>
#include <QLineEdit>
#include <QListView>
#include <QMenu>
#include <QMessageBox>
#include <QPainter>
#include <QProgressBar>
#include <QPushButton>
#include <QScreen>
#include <QPointer>
#include <QCloseEvent>
#include <QSettings>
#include <QShortcut>
#include <QSortFilterProxyModel>
#include <QStackedWidget>
#include <QStyle>
#include <QStandardItemModel>
#include <QStyledItemDelegate>
#include <QTabBar>
#include <QToolButton>
#include <QVBoxLayout>

#include <utility>

namespace {
enum Roles {
    TitleRole = Qt::UserRole + 1,
    SubtitleRole,
    ChipRole,
    MetaRole,
    HighlightRole,
    IdRole,
    FilterRole,
    SortRole,
    IconRole,
    StatusRole,  // 0 unknown, 1 online, 2 offline
    LatencyRole, // ms
    SeenRole,    // "just now" / "2 h ago"
};

// Card-like row: avatar, title, subtitle, chip and meta text on the right.
class DeviceCardDelegate : public QStyledItemDelegate
{
public:
    using QStyledItemDelegate::QStyledItemDelegate;

    QSize sizeHint(const QStyleOptionViewItem &opt, const QModelIndex &) const override
    {
        return {opt.rect.width(), 66};
    }

    void paint(QPainter *p, const QStyleOptionViewItem &opt, const QModelIndex &idx) const override
    {
        const ThemeTokens &t = Theme::tokens();
        p->save();
        p->setRenderHint(QPainter::Antialiasing);

        const QRectF r = QRectF(opt.rect).adjusted(1, 3, -1, -3);
        const bool selected = opt.state & QStyle::State_Selected;
        const bool hover = opt.state & QStyle::State_MouseOver;
        p->setPen(QPen(selected ? t.accent : t.border, 1));
        p->setBrush(selected ? t.selection : (hover ? t.hover : t.surface));
        p->drawRoundedRect(r.adjusted(0.5, 0.5, -0.5, -0.5), 9, 9);

        const bool hl = idx.data(HighlightRole).toBool();
        const QRectF av(r.left() + 12, r.center().y() - 19, 38, 38);
        p->drawPixmap(av.topLeft(),
                      Icons::badge(idx.data(IconRole).toString(), t.surface2, hl ? t.text : t.muted, 38, 9));
        // Reachability dot on the avatar corner.
        if (const int status = idx.data(StatusRole).toInt(); status != 0) {
            const QPointF c(av.right() - 2, av.bottom() - 2);
            p->setPen(QPen(selected ? t.selection : (hover ? t.hover : t.surface), 3));
            p->setBrush(status == 1 ? t.good : t.bad);
            p->drawEllipse(c, 5.5, 5.5);
        }

        const QFont f = opt.font;
        QFont bold = f;
        bold.setWeight(QFont::Medium);
        bold.setPointSizeF(f.pointSizeF() + 0.5);
        QFont small = f;
        small.setPointSizeF(f.pointSizeF() - 0.5);
        const QFontMetricsF fm(f), fms(small), fmb(bold);

        const QString chip = idx.data(ChipRole).toString();
        const QString meta = idx.data(MetaRole).toString();
        const qreal right = r.right() - 14;
        const qreal chipW = chip.isEmpty() ? 0 : fms.horizontalAdvance(chip) + 18;
        const qreal metaW = meta.isEmpty() ? 0 : fms.horizontalAdvance(meta);
        const qreal block = qMax(chipW, metaW);

        if (!chip.isEmpty()) {
            const QRectF cr(right - chipW, r.top() + 12, chipW, 20);
            const QColor c = hl ? t.accent : t.muted;
            QColor fill = c;
            fill.setAlpha(t.dark ? 46 : 30);
            p->setPen(Qt::NoPen);
            p->setBrush(fill);
            p->drawRoundedRect(cr, 10, 10);
            p->setPen(c);
            p->setFont(small);
            p->drawText(cr, Qt::AlignCenter, chip);
        }
        if (!meta.isEmpty()) {
            p->setPen(t.muted);
            p->setFont(small);
            const QRectF mr = chip.isEmpty() ? QRectF(right - metaW, r.top(), metaW, r.height())
                                             : QRectF(right - metaW, r.bottom() - 28, metaW, 18);
            p->drawText(mr, Qt::AlignRight | Qt::AlignVCenter, meta);
        }

        const qreal tx = av.right() + 14;
        const qreal tw = qMax(40.0, right - block - 14 - tx);
        p->setFont(bold);
        p->setPen(t.text);
        p->drawText(QRectF(tx, r.top() + 11, tw, 22), Qt::AlignLeft | Qt::AlignVCenter,
                    fmb.elidedText(idx.data(TitleRole).toString(), Qt::ElideRight, tw));
        p->setFont(f);
        p->setPen(t.muted);
        p->drawText(QRectF(tx, r.top() + 33, tw, 20), Qt::AlignLeft | Qt::AlignVCenter,
                    fm.elidedText(idx.data(SubtitleRole).toString(), Qt::ElideRight, tw));
        p->restore();
    }
};

QLabel *fieldCaption(const QString &text, QWidget *parent)
{
    return makeLabel(text, QStringLiteral("Caption"), parent);
}
} // namespace

// Text filter over FilterRole + optional "highlighted only".
class ListFilterModel : public QSortFilterProxyModel
{
public:
    using QSortFilterProxyModel::QSortFilterProxyModel;
    void setText(const QString &text)
    {
        refilter([&] { m_text = text; });
    }
    void setHighlightOnly(bool on)
    {
        refilter([&] { m_highlightOnly = on; });
    }

private:
    template <typename F>
    void refilter(F change)
    {
#if QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
        beginFilterChange(); // invalidateFilter() is deprecated from Qt 6.11
        change();
        endFilterChange(QSortFilterProxyModel::Direction::Rows);
#else
        change();
        invalidateFilter();
#endif
    }

public:

protected:
    bool filterAcceptsRow(int row, const QModelIndex &parent) const override
    {
        const QModelIndex idx = sourceModel()->index(row, 0, parent);
        if (m_highlightOnly && !idx.data(HighlightRole).toBool())
            return false;
        return m_text.isEmpty() || idx.data(FilterRole).toString().contains(m_text, Qt::CaseInsensitive);
    }

private:
    QString m_text;
    bool m_highlightOnly = false;
};

LauncherWindow::LauncherWindow(QWidget *parent)
    : QMainWindow(parent)
{
    setWindowTitle(QStringLiteral("TeltoBox"));
    m_store.load();
    m_scanner = new NeighborScanner(this);
    m_probe = new ReachabilityProbe(this);
    connect(m_probe, &ReachabilityProbe::result, this, &LauncherWindow::onReachability);

    auto *central = new QWidget(this);
    central->setObjectName(QStringLiteral("Content"));
    auto *row = new QHBoxLayout(central);
    row->setContentsMargins(0, 0, 0, 0);
    row->setSpacing(0);
    row->addWidget(buildConnectPanel());
    row->addWidget(buildListsPanel(), 1);
    m_home = central;
    m_screens = new QStackedWidget(this);
    m_screens->addWidget(m_home);
    setCentralWidget(m_screens);
    connect(m_screens, &QStackedWidget::currentChanged, this, &LauncherWindow::updateTitle);

    reloadSaved();
    // Reopen on the Fleet tab when it was the last one (not on Discovered: that starts a scan).
    if (QSettings().value(QStringLiteral("launcher/tab")).toInt() == 2)
        m_tabs->setCurrentIndex(2);
    // Daily backups / snapshots of the saved routers, if switched on.
    m_fleet->scheduler()->start();
    // Alerts: watch the saved routers in the background when the rules say so.
    if (m_fleet->alerts()->rules().background && !m_store.devices().isEmpty())
        m_fleet->setActive(true);
    setMinimumSize(900, 560);
    QSettings s(QSettings::IniFormat, QSettings::UserScope, QStringLiteral("TeltoBox"), QStringLiteral("TeltoBox"));
    if (!restoreGeometry(s.value(QStringLiteral("launcher/geometry")).toByteArray()))
        resize(980, 620);
}

LauncherWindow::~LauncherWindow()
{
    // Sessions are deleted by ~QWidget after our members: keep their signals away from us.
    for (DeviceWindow *w : std::as_const(m_sessions))
        w->disconnect(this);
}

void LauncherWindow::closeEvent(QCloseEvent *e)
{
    // Each router session saves its workspace and logs out.
    for (DeviceWindow *w : m_sessions)
        w->close();
    QSettings s(QSettings::IniFormat, QSettings::UserScope, QStringLiteral("TeltoBox"), QStringLiteral("TeltoBox"));
    s.setValue(QStringLiteral("launcher/geometry"), saveGeometry());
    QMainWindow::closeEvent(e);
}

QWidget *LauncherWindow::buildConnectPanel()
{
    const ThemeTokens &t = Theme::tokens();
    auto *panel = new QFrame(this);
    panel->setObjectName(QStringLiteral("Sidebar"));
    panel->setFixedWidth(330);
    auto *v = new QVBoxLayout(panel);
    v->setContentsMargins(28, 28, 28, 22);
    v->setSpacing(6);

    // Brand
    auto *brand = new QHBoxLayout;
    brand->setSpacing(12);
    auto *logo = new QLabel(panel);
    logo->setPixmap(Icons::brandMark(40, t.dark ? t.accent : Icons::brandColor().darker(115)));
    auto *names = new QVBoxLayout;
    names->setSpacing(0);
    names->addWidget(makeLabel(QStringLiteral("TeltoBox"), QStringLiteral("H1"), panel));
    names->addWidget(makeLabel(tr("RutOS router manager"), QStringLiteral("Muted"), panel));
    brand->addWidget(logo);
    brand->addLayout(names);
    brand->addStretch();
    v->addLayout(brand);
    v->addSpacing(26);

    // Fields
    m_address = new QComboBox(panel);
    m_address->setEditable(true);
    m_address->setInsertPolicy(QComboBox::NoInsert);
    m_address->lineEdit()->setPlaceholderText(QStringLiteral("192.168.1.1"));
    m_login = new QLineEdit(QStringLiteral("admin"), panel);
    m_password = new QLineEdit(panel);
    m_password->setEchoMode(QLineEdit::Password);
    m_password->setPlaceholderText(tr("Password"));
    QAction *eye = m_password->addAction(Icons::get(QStringLiteral("eye"), t.muted), QLineEdit::TrailingPosition);
    eye->setCheckable(true);
    eye->setToolTip(tr("Show password"));
    connect(eye, &QAction::toggled, this, [this](bool on) {
        m_password->setEchoMode(on ? QLineEdit::Normal : QLineEdit::Password);
    });

    v->addWidget(fieldCaption(tr("Address"), panel));
    v->addWidget(m_address);
    v->addSpacing(8);
    v->addWidget(fieldCaption(tr("Login"), panel));
    v->addWidget(m_login);
    v->addSpacing(8);
    v->addWidget(fieldCaption(tr("Password"), panel));
    v->addWidget(m_password);
    v->addSpacing(12);

    m_https = new QCheckBox(tr("Use HTTPS"), panel);
    m_https->setChecked(true);
    m_ignoreSsl = new QCheckBox(tr("Accept self-signed certificate"), panel);
    m_ignoreSsl->setChecked(true);
    m_keepPassword = new QCheckBox(tr("Remember password"), panel);
    m_keepPassword->setChecked(true);
    v->addWidget(m_https);
    v->addWidget(m_ignoreSsl);
    v->addWidget(m_keepPassword);
    v->addStretch();

    // Routers connected in this window: one button each, back to its session.
    m_sessionsBox = new QWidget(panel);
    m_sessionsLayout = new QVBoxLayout(m_sessionsBox);
    m_sessionsLayout->setContentsMargins(0, 0, 0, 8);
    m_sessionsLayout->setSpacing(4);
    m_sessionsBox->hide();
    v->addWidget(m_sessionsBox);

    m_status = makeLabel(QString(), QStringLiteral("Muted"), panel);
    m_status->setWordWrap(true);
    v->addWidget(m_status);
    v->addSpacing(6);

    m_connectBtn = new QPushButton(Icons::get(QStringLiteral("plug"), t.primaryText), tr("Connect"), panel);
    m_connectBtn->setObjectName(QStringLiteral("Primary"));
    m_connectBtn->setMinimumHeight(36);
    m_connectBtn->setDefault(true);
    auto *saveBtn = new QPushButton(Icons::get(QStringLiteral("bookmark")), tr("Save to list"), panel);
    saveBtn->setMinimumHeight(32);
    v->addWidget(m_connectBtn);
    v->addWidget(saveBtn);

    // Certificate checks only matter over HTTPS.
    connect(m_https, &QCheckBox::toggled, m_ignoreSsl, &QWidget::setEnabled);
    connect(m_address->lineEdit(), &QLineEdit::returnPressed, m_password, [this] { m_password->setFocus(); });
    connect(m_login, &QLineEdit::returnPressed, m_password, [this] { m_password->setFocus(); });
    connect(m_connectBtn, &QPushButton::clicked, this, &LauncherWindow::connectToDevice);
    connect(m_password, &QLineEdit::returnPressed, this, &LauncherWindow::connectToDevice);
    connect(saveBtn, &QPushButton::clicked, this, &LauncherWindow::saveCurrent);
    connect(m_address, &QComboBox::currentTextChanged, this, [this](const QString &text) {
        if (const DeviceEntry *e = m_store.findByAddress(text))
            fillForm(*e);
    });
    return panel;
}

QListView *LauncherWindow::makeList()
{
    auto *view = new QListView(this);
    view->setObjectName(QStringLiteral("CardList"));
    view->setItemDelegate(new DeviceCardDelegate(view));
    view->setMouseTracking(true);
    view->viewport()->setAttribute(Qt::WA_Hover);
    view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    view->setSelectionMode(QAbstractItemView::SingleSelection);
    view->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
    view->setUniformItemSizes(true);
    view->setSpacing(1);
    return view;
}

QWidget *LauncherWindow::buildListsPanel()
{
    const ThemeTokens &t = Theme::tokens();
    auto *panel = new QWidget(this);
    auto *v = new QVBoxLayout(panel);
    v->setContentsMargins(24, 24, 24, 18);
    v->setSpacing(12);

    // Header: segmented tabs + search + scan
    auto *head = new QHBoxLayout;
    auto *seg = new QFrame(panel);
    seg->setObjectName(QStringLiteral("SegmentedFrame"));
    auto *segL = new QHBoxLayout(seg);
    segL->setContentsMargins(0, 0, 0, 0);
    m_tabs = new QTabBar(seg);
    m_tabs->setObjectName(QStringLiteral("Segmented"));
    m_tabs->setDrawBase(false);
    m_tabs->setExpanding(false);
    // Never hide a tab behind scroll arrows (wider fonts on Linux): the search box gives way instead.
    m_tabs->setUsesScrollButtons(false);
    m_tabs->setElideMode(Qt::ElideNone);
    m_tabs->addTab(Icons::get(QStringLiteral("bookmark"), t.muted), tr("Saved"));
    m_tabs->addTab(Icons::get(QStringLiteral("radar"), t.muted), tr("Discovered"));
    m_tabs->addTab(Icons::get(QStringLiteral("dashboard"), t.muted), tr("Fleet"));
    m_tabs->setTabToolTip(2, tr("Live state of all saved routers: online, firmware, updates, uptime, signal"));
    segL->addWidget(m_tabs);
    head->addWidget(seg);
    head->addStretch();

    m_onlyTeltonika = new QToolButton(panel);
    m_onlyTeltonika->setText(tr("Teltonika only"));
    m_onlyTeltonika->setCheckable(true);
    m_onlyTeltonika->setChecked(true);
    m_onlyTeltonika->hide();
    head->addWidget(m_onlyTeltonika);

    m_search = new QLineEdit(panel);
    m_search->setPlaceholderText(tr("Search"));
    m_search->setClearButtonEnabled(true);
    m_search->setMinimumWidth(110);
    m_search->setMaximumWidth(220);
    m_search->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    head->addWidget(m_search);

    m_backupBtn = new QToolButton(panel);
    m_backupBtn->setIcon(Icons::get(QStringLiteral("archive")));
    m_backupBtn->setText(tr("Back up…"));
    m_backupBtn->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_backupBtn->setToolTip(tr("Download configuration backups of the saved routers into one folder"));
    head->addWidget(m_backupBtn);

    m_scanBtn = new QToolButton(panel);
    m_scanBtn->setIcon(Icons::get(QStringLiteral("radar")));
    m_scanBtn->setText(tr("Scan"));
    m_scanBtn->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_scanBtn->hide();
    head->addWidget(m_scanBtn);
    v->addLayout(head);

    m_scanProgress = new QProgressBar(panel);
    m_scanProgress->setTextVisible(false);
    m_scanProgress->setFixedHeight(3);
    m_scanProgress->setVisible(false);
    v->addWidget(m_scanProgress);

    // Saved
    m_savedModel = new QStandardItemModel(this);
    m_savedProxy = new ListFilterModel(this);
    m_savedProxy->setSourceModel(m_savedModel);
    m_savedProxy->setSortRole(SortRole);
    m_savedView = makeList();
    m_savedView->setModel(m_savedProxy);
    m_savedView->setContextMenuPolicy(Qt::CustomContextMenu);
    m_savedStack = new QStackedWidget(panel);
    m_savedStack->addWidget(m_savedView);
    auto *savedEmpty = makeLabel(tr("No saved routers yet.\nConnect to one and it will appear here."),
                                 QStringLiteral("EmptyState"), panel);
    savedEmpty->setAlignment(Qt::AlignCenter);
    m_savedStack->addWidget(savedEmpty);

    // Discovered
    m_neighModel = new QStandardItemModel(this);
    m_neighProxy = new ListFilterModel(this);
    m_neighProxy->setSourceModel(m_neighModel);
    m_neighProxy->setSortRole(SortRole);
    m_neighProxy->setHighlightOnly(true);
    m_neighView = makeList();
    m_neighView->setModel(m_neighProxy);
    m_neighStack = new QStackedWidget(panel);
    m_neighStack->addWidget(m_neighView);
    m_neighEmpty = makeLabel(tr("Press Scan to look for routers on your local networks"),
                             QStringLiteral("EmptyState"), panel);
    m_neighEmpty->setAlignment(Qt::AlignCenter);
    m_neighEmpty->setWordWrap(true);
    m_neighStack->addWidget(m_neighEmpty);
    m_neighStack->setCurrentIndex(1);

    m_pages = new QStackedWidget(panel);
    m_pages->addWidget(m_savedStack);
    m_pages->addWidget(m_neighStack);
    m_fleet = new FleetView(panel);
    m_pages->addWidget(m_fleet);
    v->addWidget(m_pages, 1);

    // Wiring
    connect(m_tabs, &QTabBar::currentChanged, this, [this](int i) {
        m_pages->setCurrentIndex(i);
        m_scanBtn->setVisible(i == 1);
        m_backupBtn->setVisible(i == 0 || i == 2);
        m_fleet->setActive(i == 2 || (m_fleet->alerts()->rules().background && !m_store.devices().isEmpty()));
        QSettings().setValue(QStringLiteral("launcher/tab"), i);
        m_onlyTeltonika->setVisible(i == 1);
        if (i == 1 && m_neighModel->rowCount() == 0 && !m_scanner->isRunning())
            startScan();
    });
    connect(m_search, &QLineEdit::textChanged, this, [this](const QString &s) {
        m_savedProxy->setText(s);
        m_neighProxy->setText(s);
        m_fleet->setFilter(s);
        updateCounts();
    });
    connect(m_onlyTeltonika, &QToolButton::toggled, this, [this](bool on) {
        m_neighProxy->setHighlightOnly(on);
        updateCounts();
    });

    connect(m_savedView->selectionModel(), &QItemSelectionModel::currentChanged, this, [this] {
        if (const DeviceEntry *e = entryById(currentSavedId()))
            fillForm(*e);
    });
    connect(m_savedView, &QListView::doubleClicked, this, [this] {
        if (const DeviceEntry *e = entryById(currentSavedId())) {
            fillForm(*e);
            connectToDevice();
        }
    });
    connect(m_savedView, &QListView::customContextMenuRequested, this, &LauncherWindow::showSavedMenu);
    auto *del = new QShortcut(QKeySequence::Delete, m_savedView);
    connect(del, &QShortcut::activated, this, [this] {
        if (!currentSavedId().isEmpty())
            removeEntry(currentSavedId());
    });

    connect(m_neighView, &QListView::doubleClicked, this, [this](const QModelIndex &idx) {
        m_address->setEditText(idx.data(IdRole).toString());
        m_password->setFocus();
        setStatus(tr("Address set to %1. Enter the password and connect.").arg(idx.data(IdRole).toString()));
    });

    connect(m_scanBtn, &QToolButton::clicked, this, &LauncherWindow::startScan);
    connect(m_fleet, &FleetView::connectRequested, this, [this](const QString &id, const QStringList &pages) {
        if (const DeviceEntry *e = entryById(id)) {
            fillForm(*e);
            m_openPages = pages;
            connectToDevice();
        }
    });
    connect(m_fleet, &FleetView::backupRequested, this, &LauncherWindow::backupRouters);
    connect(m_fleet, &FleetView::groupRequested, this, [this](const QStringList &ids) {
        QStringList known = m_fleet->groups();
        const DeviceEntry *first = ids.isEmpty() ? nullptr : entryById(ids.first());
        bool ok = false;
        const QString group = QInputDialog::getItem(this, tr("Set group"),
                                                    tr("Group for %n router(s) (empty = none):", nullptr, int(ids.size())),
                                                    QStringList{first ? first->group : QString()} + known, 0, true, &ok)
                                  .trimmed();
        if (!ok)
            return;
        for (const QString &id : ids)
            if (const DeviceEntry *e = entryById(id)) {
                DeviceEntry copy = *e;
                copy.group = group;
                m_store.upsert(copy);
            }
        m_store.save();
        reloadSaved();
    });
    connect(m_fleet, &FleetView::countsChanged, this, &LauncherWindow::updateCounts);
    connect(m_fleet, &FleetView::rulesChanged, this, [this] {
        m_fleet->setActive(m_tabs->currentIndex() == 2
                           || (m_fleet->alerts()->rules().background && !m_store.devices().isEmpty()));
    });
    connect(m_fleet, &FleetView::alertRaised, this, [this](const Alert &a) {
        Tray::instance()->notify(this, QStringLiteral("%1: %2").arg(a.router, a.problem() ? tr("problem") : tr("update")),
                                 a.text, [this] {
                                     showNormal();
                                     raise();
                                     activateWindow();
                                     m_tabs->setCurrentIndex(2);
                                     m_fleet->showAlerts(0);
                                 },
                                 a.problem());
    });
    connect(m_backupBtn, &QToolButton::clicked, this, [this] { backupRouters({}); });
    connect(m_scanner, &NeighborScanner::progress, this, [this](int done, int total) {
        m_scanProgress->setMaximum(qMax(1, total));
        m_scanProgress->setValue(done);
    });
    connect(m_scanner, &NeighborScanner::found, this, &LauncherWindow::onNeighbor);
    connect(m_scanner, &NeighborScanner::finished, this, [this](int count) {
        m_scanBtn->setText(tr("Scan"));
        m_scanProgress->setVisible(false);
        int telt = 0;
        for (int r = 0; r < m_neighModel->rowCount(); ++r)
            if (m_neighModel->item(r)->data(HighlightRole).toBool())
                ++telt;
        m_neighEmpty->setText(m_onlyTeltonika->isChecked() && count > 0
                                  ? tr("No Teltonika devices found among %1 hosts.\n"
                                       "Turn off \"Teltonika only\" to see all of them.").arg(count)
                                  : tr("Nothing found. Check that this PC is on the router's network."));
        setStatus(tr("Scan finished: %1 hosts, %2 Teltonika").arg(count).arg(telt));
        updateCounts();
    });
    return panel;
}

void LauncherWindow::reloadSaved()
{
    const QString current = m_address->currentText();
    m_savedModel->clear();
    m_address->blockSignals(true);
    m_address->clear();
    QHash<QString, ReachabilityProbe::Target> targets;
    for (const DeviceEntry &e : m_store.devices()) {
        auto *it = new QStandardItem;
        const QString title = e.name.isEmpty() ? (e.model.isEmpty() ? e.address : e.model) : e.name;
        QStringList sub{e.address, e.username};
        if (!e.model.isEmpty() && title != e.model)
            sub << e.model;
        it->setData(title, TitleRole);
        it->setData(sub.join(QStringLiteral("  ·  ")), SubtitleRole);
        it->setData(e.group, ChipRole);
        it->setData(Format::relative(e.lastSeen), SeenRole);
        it->setData(Format::relative(e.lastSeen), MetaRole);
        it->setData(true, HighlightRole);
        it->setData(e.id, IdRole);
        it->setData(QStringLiteral("router"), IconRole);
        it->setData(QStringList{title, e.address, e.model, e.group, e.note}.join(u' '), FilterRole);
        it->setData(title.toLower(), SortRole);
        m_savedModel->appendRow(it);
        m_address->addItem(e.address);
        if (const auto known = m_reach.constFind(e.id); known != m_reach.constEnd())
            applyReachability(it, known->first, known->second);
        const QUrl url = e.baseUrl();
        targets.insert(e.id, {url.host(), quint16(url.port(e.https ? 443 : 80))});
    }
    m_probe->setTargets(targets);
    m_fleet->setDevices(m_store.devices());
    m_savedProxy->sort(0);
    m_address->setEditText(current);
    m_address->blockSignals(false);
    updateCounts();
}

void LauncherWindow::applyReachability(QStandardItem *it, bool online, int ms)
{
    it->setData(online ? 1 : 2, StatusRole);
    it->setData(ms, LatencyRole);
    const QString seen = it->data(SeenRole).toString();
    const QString state = online ? tr("%1 ms").arg(ms) : tr("offline");
    it->setData(seen.isEmpty() ? state : QStringLiteral("%1  ·  %2").arg(state, seen), MetaRole);
}

void LauncherWindow::onReachability(const QString &id, bool online, int ms)
{
    m_reach.insert(id, {online, ms});
    for (int r = 0; r < m_savedModel->rowCount(); ++r) {
        QStandardItem *it = m_savedModel->item(r);
        if (it->data(IdRole).toString() == id) {
            applyReachability(it, online, ms);
            break;
        }
    }
}

void LauncherWindow::updateCounts()
{
    m_tabs->setTabText(0, tr("Saved  %1").arg(m_savedProxy->rowCount()));
    m_tabs->setTabText(1, tr("Discovered  %1").arg(m_neighProxy->rowCount()));
    if (m_fleet)
        m_tabs->setTabText(2, tr("Fleet  %1").arg(m_fleet->visibleRows()));
    m_savedStack->setCurrentIndex(m_savedProxy->rowCount() > 0 ? 0 : 1);
    m_neighStack->setCurrentIndex(m_neighProxy->rowCount() > 0 ? 0 : 1);
}

const DeviceEntry *LauncherWindow::entryById(const QString &id) const
{
    for (const DeviceEntry &e : m_store.devices())
        if (e.id == id)
            return &e;
    return nullptr;
}

QString LauncherWindow::currentSavedId() const
{
    return m_savedView->currentIndex().data(IdRole).toString();
}

DeviceEntry LauncherWindow::entryFromForm() const
{
    DeviceEntry e;
    if (const DeviceEntry *known = m_store.findByAddress(m_address->currentText()))
        e = *known;
    e.address = m_address->currentText().trimmed();
    e.username = m_login->text().trimmed();
    e.password = m_password->text();
    e.https = m_https->isChecked();
    e.ignoreSsl = m_ignoreSsl->isChecked();
    e.keepPassword = m_keepPassword->isChecked();
    return e;
}

void LauncherWindow::fillForm(const DeviceEntry &e)
{
    m_address->blockSignals(true);
    m_address->setEditText(e.address);
    m_address->blockSignals(false);
    m_login->setText(e.username);
    m_password->setText(e.password);
    m_https->setChecked(e.https);
    m_ignoreSsl->setChecked(e.ignoreSsl);
    m_ignoreSsl->setEnabled(e.https);
    m_keepPassword->setChecked(e.keepPassword);
}

void LauncherWindow::setBusy(bool busy)
{
    m_connectBtn->setEnabled(!busy);
    m_connectBtn->setText(busy ? tr("Connecting…") : tr("Connect"));
}

void LauncherWindow::setStatus(const QString &text, bool error)
{
    m_status->setText(text);
    m_status->setObjectName(error ? QStringLiteral("Error") : QStringLiteral("Muted"));
    m_status->style()->unpolish(m_status);
    m_status->style()->polish(m_status);
}

void LauncherWindow::quickConnect(const QString &address, const QString &user, const QString &password,
                                  bool https, const QStringList &openPages)
{
    m_openPages = openPages;
    if (const DeviceEntry *known = m_store.findByAddress(address))
        fillForm(*known);
    m_address->setEditText(address);
    if (!user.isEmpty())
        m_login->setText(user);
    if (!password.isEmpty())
        m_password->setText(password);
    m_https->setChecked(https);
    connectToDevice();
}

void LauncherWindow::connectToDevice()
{
    DeviceEntry e = entryFromForm();
    if (e.address.isEmpty()) {
        m_address->setFocus();
        return;
    }
    // Already connected in this window: just go back to it.
    if (DeviceWindow *open = sessionFor(e)) {
        showSession(open);
        for (const QString &page : std::exchange(m_openPages, {}))
            open->openPage(page.trimmed());
        return;
    }
    auto *client = new RutosClient;
    client->setBaseUrl(e.baseUrl());
    client->setIgnoreSslErrors(e.ignoreSsl);
    client->setCredentials(e.username, e.password);

    setBusy(true);
    setStatus(tr("Connecting to %1…").arg(e.baseUrl().toString()));
    client->login(this, [this, client, e](const ApiResult &r) mutable {
        setBusy(false);
        if (!r.ok) {
            setStatus(tr("Could not log in to %1: %2").arg(e.address, r.error), true);
            client->deleteLater();
            return;
        }
        setStatus(tr("Connected to %1 in %2 ms").arg(e.address).arg(r.elapsedMs));
        e.lastSeen = QDateTime::currentDateTime();
        m_store.upsert(e);
        m_store.save();
        reloadSaved();

        auto *w = new DeviceWindow(client, e, m_screens);
        connect(w, &DeviceWindow::modelDetected, this, [this, address = e.address](const QString &model) {
            if (const DeviceEntry *known = m_store.findByAddress(address)) {
                DeviceEntry copy = *known;
                copy.model = model;
                m_store.upsert(copy);
                m_store.save();
                reloadSaved();
            }
        });
        addSession(w);
        for (const QString &page : std::exchange(m_openPages, {}))
            w->openPage(page.trimmed());
    });
}

DeviceWindow *LauncherWindow::sessionFor(const DeviceEntry &e) const
{
    for (DeviceWindow *w : m_sessions) {
        const DeviceEntry &d = w->device();
        if (d.address.compare(e.address, Qt::CaseInsensitive) == 0 && d.username == e.username && d.https == e.https)
            return w;
    }
    return nullptr;
}

void LauncherWindow::addSession(DeviceWindow *w)
{
    m_sessions << w;
    m_screens->addWidget(w);
    connect(w, &DeviceWindow::homeRequested, this, &LauncherWindow::showHome);
    connect(w, &QWidget::windowTitleChanged, this, [this] {
        updateTitle();
        updateSessions();
    });
    // Disconnect: the session closes itself (and is deleted); back to the router list.
    connect(w, &QObject::destroyed, this, [this, w] {
        m_sessions.removeAll(w);
        QWidget *cur = m_screens->currentWidget();
        if (!cur || cur == w || cur->isHidden())
            showHome();
        updateSessions();
    });
    // Closing hides the page at once; deletion follows a moment later.
    w->installEventFilter(this);
    updateSessions();
    showSession(w);
}

bool LauncherWindow::eventFilter(QObject *watched, QEvent *e)
{
    if (e->type() == QEvent::Hide && watched == m_screens->currentWidget()
        && m_sessions.contains(static_cast<DeviceWindow *>(watched))) {
        // A session page hidden by its own close(): show the router list right away.
        QMetaObject::invokeMethod(this, [this] {
            if (QWidget *cur = m_screens->currentWidget(); cur && cur != m_home && cur->isHidden())
                showHome();
        }, Qt::QueuedConnection);
    }
    return QMainWindow::eventFilter(watched, e);
}

DeviceWindow *LauncherWindow::currentSession() const
{
    return qobject_cast<DeviceWindow *>(m_screens->currentWidget());
}

void LauncherWindow::showHome()
{
    m_screens->setCurrentWidget(m_home);
    updateSessions();
    updateTitle();
}

void LauncherWindow::showSession(QWidget *w)
{
    for (QWidget *p = w; p; p = p->parentWidget())
        if (auto *session = qobject_cast<DeviceWindow *>(p); session && m_sessions.contains(session)) {
            fitForSession();
            m_screens->setCurrentWidget(session);
            updateTitle();
            return;
        }
}

void LauncherWindow::updateTitle()
{
    DeviceWindow *w = currentSession();
    setWindowTitle(w ? w->windowTitle() : QStringLiteral("TeltoBox"));
}

void LauncherWindow::updateSessions()
{
    while (QLayoutItem *item = m_sessionsLayout->takeAt(0)) {
        delete item->widget();
        delete item;
    }
    m_sessionsBox->setVisible(!m_sessions.isEmpty());
    if (m_sessions.isEmpty())
        return;
    m_sessionsLayout->addWidget(makeLabel(tr("Connected"), QStringLiteral("Caption"), m_sessionsBox));
    for (DeviceWindow *w : std::as_const(m_sessions)) {
        const DeviceEntry &d = w->device();
        // Saved name, else the model from the session title ("admin@addr · RUTX11 — TeltoBox").
        QString title = d.name;
        if (title.isEmpty()) {
            QString t = w->windowTitle();
            t = t.left(t.indexOf(QStringLiteral(" — ")));
            const qsizetype dot = t.indexOf(QStringLiteral(" · "));
            title = dot >= 0 ? t.mid(dot + 3).trimmed() : QString();
        }
        auto *b = new QToolButton(m_sessionsBox);
        b->setObjectName(QStringLiteral("SidebarButton"));
        b->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
        b->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        b->setIcon(Icons::get(QStringLiteral("router"), Theme::tokens().muted));
        b->setText(title.isEmpty() ? d.address : QStringLiteral("%1  ·  %2").arg(title, d.address));
        b->setToolTip(tr("Back to %1 (still connected)").arg(d.address));
        QPointer<DeviceWindow> pw(w);
        connect(b, &QToolButton::clicked, this, [this, pw] {
            if (pw)
                showSession(pw);
        });
        m_sessionsLayout->addWidget(b);
    }
}

void LauncherWindow::fitForSession()
{
    // A router session needs more room than the router list: grow once, stay on screen.
    if (isMaximized() || isFullScreen() || !isVisible() || !screen())
        return;
    const QRect avail = screen()->availableGeometry();
    const QSize want = size().expandedTo(QSize(1240, 800)).boundedTo(avail.size() - QSize(24, 48));
    if (want == size())
        return;
    resize(want);
    QRect frame = frameGeometry();
    if (!avail.contains(frame)) {
        frame.moveCenter(avail.center());
        move(frame.topLeft());
    }
}

void LauncherWindow::saveCurrent()
{
    DeviceEntry e = entryFromForm();
    if (e.address.isEmpty()) {
        m_address->setFocus();
        return;
    }
    bool ok = false;
    const QString name = QInputDialog::getText(this, tr("Save router"), tr("Name for %1:").arg(e.address),
                                               QLineEdit::Normal, e.name, &ok);
    if (!ok)
        return;
    e.name = name.trimmed();
    m_store.upsert(e);
    m_store.save();
    reloadSaved();
    setStatus(tr("Saved %1").arg(e.name.isEmpty() ? e.address : e.name));
}

void LauncherWindow::editEntry(const QString &id)
{
    const DeviceEntry *known = entryById(id);
    if (!known)
        return;
    DeviceEntry e = *known;
    bool ok = false;
    const QString name = QInputDialog::getText(this, tr("Edit router"), tr("Name:"), QLineEdit::Normal,
                                               e.name, &ok);
    if (!ok)
        return;
    const QString group = QInputDialog::getItem(this, tr("Edit router"), tr("Group / tag:"),
                                                QStringList{e.group} + m_fleet->groups(), 0, true, &ok);
    if (!ok)
        return;
    e.name = name.trimmed();
    e.group = group.trimmed();
    m_store.upsert(e);
    m_store.save();
    reloadSaved();
}

void LauncherWindow::removeEntry(const QString &id)
{
    const DeviceEntry *e = entryById(id);
    if (!e)
        return;
    if (QMessageBox::question(this, tr("Remove router"),
                              tr("Remove %1 from the list?").arg(e->name.isEmpty() ? e->address : e->name))
        != QMessageBox::Yes)
        return;
    m_store.remove(id);
    m_store.save();
    reloadSaved();
}

void LauncherWindow::showSavedMenu(const QPoint &pos)
{
    const QModelIndex idx = m_savedView->indexAt(pos);
    if (!idx.isValid())
        return;
    const QString id = idx.data(IdRole).toString();
    QMenu menu(this);
    menu.addAction(Icons::get(QStringLiteral("plug")), tr("Connect"), this, [this, id] {
        if (const DeviceEntry *e = entryById(id)) {
            fillForm(*e);
            connectToDevice();
        }
    });
    menu.addAction(Icons::get(QStringLiteral("edit")), tr("Edit…"), this, [this, id] { editEntry(id); });
    menu.addAction(Icons::get(QStringLiteral("archive")), tr("Back up…"), this, [this, id] { backupRouters({id}); });
    menu.addSeparator();
    menu.addAction(Icons::get(QStringLiteral("trash"), Theme::tokens().bad), tr("Remove"), this,
                   [this, id] { removeEntry(id); });
    menu.exec(m_savedView->viewport()->mapToGlobal(pos));
}

void LauncherWindow::backupRouters(const QStringList &ids)
{
    if (m_store.devices().isEmpty()) {
        setStatus(tr("Save a router first, then it can be backed up from here."), true);
        return;
    }
    BatchBackupDialog dlg(m_store.devices(), ids, this);
    connect(&dlg, &BatchBackupDialog::backupFinished, this, [this](int saved, int failed) {
        setStatus(failed == 0 ? tr("%n backup(s) saved.", nullptr, saved)
                              : tr("Backups: %1 saved, %2 failed").arg(saved).arg(failed),
                  failed > 0);
    });
    dlg.exec();
}

void LauncherWindow::startScan()
{
    if (m_scanner->isRunning()) {
        m_scanner->stop();
        return;
    }
    m_neighModel->clear();
    m_neighEmpty->setText(tr("Scanning local networks…"));
    updateCounts();
    m_scanBtn->setText(tr("Stop"));
    m_scanProgress->setValue(0);
    m_scanProgress->setVisible(true);
    setStatus(tr("Scanning local networks…"));
    m_scanner->start();
}

void LauncherWindow::onNeighbor(const Neighbor &n)
{
    auto *it = new QStandardItem;
    QStringList sub;
    if (!n.mac.isEmpty())
        sub << n.mac;
    if (!n.iface.isEmpty())
        sub << n.iface;
    it->setData(n.ip, TitleRole);
    it->setData(sub.join(QStringLiteral("  ·  ")), SubtitleRole);
    it->setData(n.isTeltonika() ? n.vendor : QString(), ChipRole);
    it->setData(n.web ? tr("Web UI") : QString(), MetaRole);
    it->setData(n.isTeltonika(), HighlightRole);
    it->setData(n.ip, IdRole);
    it->setData(n.isTeltonika() ? QStringLiteral("router") : QStringLiteral("network"), IconRole);
    it->setData(QStringList{n.ip, n.mac, n.vendor, n.iface}.join(u' '), FilterRole);
    it->setData(QStringLiteral("%1%2").arg(n.isTeltonika() ? 0 : 1).arg(QHostAddress(n.ip).toIPv4Address(), 10, 10, QChar(u'0')),
                SortRole);
    m_neighModel->appendRow(it);
    m_neighProxy->sort(0);
    updateCounts();
}
