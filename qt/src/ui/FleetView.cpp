#include "FleetView.h"
#include "Icons.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Fleet.h"
#include "api/FleetAlerts.h"
#include "BulkDialog.h"
#include "FleetScheduler.h"

#include <QFileDialog>
#include <QTimeEdit>
#include <QLineEdit>
#include <QDir>

#include <QCheckBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QDoubleSpinBox>
#include <QFormLayout>
#include <QPushButton>
#include <QSpinBox>
#include <QTabWidget>
#include <QTableWidget>
#include "core/Format.h"

#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QMenu>
#include <QSortFilterProxyModel>
#include <QItemSelectionModel>
#include <QSignalBlocker>
#include <QDate>
#include <QStandardPaths>
#include <QFile>
#include <QComboBox>
#include <QStandardItemModel>
#include <QTableView>
#include <QToolButton>
#include <QVBoxLayout>

#include <cmath>

namespace {
constexpr int IdRole = Qt::UserRole + 1;
constexpr int GroupRole = Qt::UserRole + 3;

// Text filter over all columns + one group.
class FleetProxy : public QSortFilterProxyModel
{
public:
    using QSortFilterProxyModel::QSortFilterProxyModel;
    void setGroup(const QString &g)
    {
        beginFilterChange();
        m_group = g;
        endFilterChange(QSortFilterProxyModel::Direction::Rows);
    }

protected:
    bool filterAcceptsRow(int row, const QModelIndex &parent) const override
    {
        if (!m_group.isEmpty()
            && sourceModel()->index(row, 0, parent).data(GroupRole).toString().compare(m_group, Qt::CaseInsensitive) != 0)
            return false;
        return QSortFilterProxyModel::filterAcceptsRow(row, parent);
    }

private:
    QString m_group;
};

QString csvCell(QString s)
{
    if (s.contains(u',') || s.contains(u'"') || s.contains(u'\n') || s.contains(u';')) {
        s.replace(QLatin1String("\""), QLatin1String("\"\""));
        s = u'"' + s + u'"';
    }
    return s;
}
constexpr int SortRole = Qt::UserRole + 2;
constexpr int RefreshSeconds = 60;

QString stateText(const FleetInfo &i)
{
    switch (i.state) {
    case FleetInfo::Unknown: return QObject::tr("—");
    case FleetInfo::Checking: return QObject::tr("checking…");
    case FleetInfo::Online: return QObject::tr("%1 ms").arg(i.latencyMs);
    case FleetInfo::NoPassword: return QObject::tr("no saved password");
    case FleetInfo::AuthFailed: return QObject::tr("login failed");
    case FleetInfo::Offline: return QObject::tr("offline");
    case FleetInfo::Error: return QObject::tr("error");
    }
    return {};
}
} // namespace

FleetView::FleetView(QWidget *parent)
    : QWidget(parent)
{
    const ThemeTokens &t = Theme::tokens();
    m_monitor = new FleetMonitor(this);

    auto *v = new QVBoxLayout(this);
    v->setContentsMargins(0, 0, 0, 0);
    v->setSpacing(8);
    auto *bar = new QHBoxLayout;
    m_summary = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_refresh = new QToolButton(this);
    m_refresh->setIcon(Icons::get(QStringLiteral("refresh")));
    m_refresh->setText(tr("Refresh"));
    m_refresh->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_refresh->setToolTip(tr("Ask every router now (also every %1 s while this tab is open)").arg(RefreshSeconds));
    m_alertsBtn = new QToolButton(this);
    m_alertsBtn->setIcon(Icons::get(QStringLiteral("info")));
    m_alertsBtn->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_alertsBtn->setToolTip(tr("Events of the fleet (offline, weak signal, reboots, new firmware) and their rules"));
    m_groupBox = new QComboBox(this);
    m_groupBox->setMinimumWidth(140);
    m_groupBox->setToolTip(tr("Show one group of routers"));
    auto *exportBtn = new QToolButton(this);
    exportBtn->setIcon(Icons::get(QStringLiteral("download")));
    exportBtn->setText(tr("Export…"));
    exportBtn->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    exportBtn->setToolTip(tr("Inventory of all routers as CSV: model, serial, MAC, firmware, IMEI, ICCID, operator, …"));
    bar->addWidget(m_summary, 1);
    bar->addWidget(m_groupBox);
    bar->addWidget(exportBtn);
    bar->addWidget(m_alertsBtn);
    bar->addWidget(m_refresh);
    v->addLayout(bar);

    m_model = new QStandardItemModel(0, CCount, this);
    const QStringList headers{tr("Router"), tr("Address"), tr("Group"), tr("Model"), tr("Firmware"), tr("Update"),
                              tr("Uptime"), tr("Load"), tr("RAM"), tr("Signal"), tr("Operator"), tr("Serial"),
                              tr("MAC"), tr("IMEI"), tr("ICCID"), tr("Checked")};
    m_model->setHorizontalHeaderLabels(headers);
    m_proxy = new FleetProxy(this);
    m_proxy->setSourceModel(m_model);
    m_proxy->setFilterKeyColumn(-1);
    m_proxy->setFilterCaseSensitivity(Qt::CaseInsensitive);
    m_proxy->setSortRole(SortRole);

    m_view = new QTableView(this);
    m_view->setModel(m_proxy);
    m_view->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_view->setSelectionMode(QAbstractItemView::ExtendedSelection);
    m_view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_view->setShowGrid(false);
    m_view->setAlternatingRowColors(true);
    m_view->setSortingEnabled(true);
    m_view->setWordWrap(false);
    m_view->verticalHeader()->hide();
    m_view->verticalHeader()->setDefaultSectionSize(30);
    m_view->horizontalHeader()->setStretchLastSection(true);
    m_view->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_view->setContextMenuPolicy(Qt::CustomContextMenu);
    m_view->sortByColumn(CRouter, Qt::AscendingOrder);
    v->addWidget(m_view, 1);
    TableTools::installCopyShortcut(m_view);
    // Inventory columns start hidden (header menu shows them); Export has them all.
    QStringList visible = headers;
    for (int c : {CSerial, CMac, CImei, CIccid})
        visible.removeAll(headers.at(c));
    TableTools::setDefaultVisibleColumns(QStringLiteral("fleet"), visible);
    TableTools::installColumnChooser(m_view, QStringLiteral("fleet"));
    connect(m_groupBox, &QComboBox::currentIndexChanged, this,
            [this] { setGroupFilter(m_groupBox->currentData().toString()); });
    connect(exportBtn, &QToolButton::clicked, this, [this] {
        const QString path = QFileDialog::getSaveFileName(
            this, tr("Export inventory"),
            QDir(QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation))
                .filePath(QStringLiteral("teltobox-inventory-%1.csv").arg(QDate::currentDate().toString(Qt::ISODate))),
            tr("CSV (*.csv)"));
        if (!path.isEmpty() && !exportInventory(path))
            m_summary->setText(tr("Could not write %1").arg(QDir::toNativeSeparators(path)));
    });
    Q_UNUSED(t);

    m_alerts = new AlertEngine(this);
    connect(m_alerts, &AlertEngine::alert, this, &FleetView::alertRaised);
    connect(m_alerts, &AlertEngine::changed, this, [this] {
        updateAlertsButton();
        for (const DeviceEntry &e : std::as_const(m_devices))
            updateRow(e.id);
    });
    connect(m_monitor, &FleetMonitor::updated, this, [this](const QString &id) {
        for (const DeviceEntry &e : std::as_const(m_devices))
            if (e.id == id)
                m_alerts->update(id, e.name.isEmpty() ? e.host() : e.name, m_monitor->info(id));
    });
    connect(m_alertsBtn, &QToolButton::clicked, this, [this] { showAlerts(0); });

    // Daily backups / snapshots (started by the launcher), reported like the other events.
    m_scheduler = new FleetScheduler(this);
    connect(m_scheduler, &FleetScheduler::configChanged, this, [this](const QString &id, const QString &name, int n, int pages) {
        m_alerts->report(Alert::ConfigChanged, id, name,
                         tr("configuration changed since the last snapshot: %n change(s)", nullptr, n)
                             + tr(" on %n page(s)", nullptr, pages));
    });
    connect(m_scheduler, &FleetScheduler::jobFinished, this,
            [this](FleetScheduler::Job job, int ok, int failed, const QStringList &errors) {
                const QString what = job == FleetScheduler::Backups ? tr("Scheduled backups") : tr("Scheduled snapshots");
                if (failed > 0)
                    m_alerts->report(Alert::JobFailed, QString(), what,
                                     tr("%1 done, %2 failed: %3").arg(ok).arg(failed).arg(errors.join(QStringLiteral("; "))));
                else
                    m_alerts->report(Alert::JobDone, QString(), what, tr("%n router(s) done", nullptr, ok));
            });
    updateAlertsButton();
    connect(m_refresh, &QToolButton::clicked, this, &FleetView::refresh);
    connect(m_monitor, &FleetMonitor::updated, this, &FleetView::updateRow);
    connect(m_monitor, &FleetMonitor::roundFinished, this, [this](int online) {
        m_refresh->setEnabled(true);
        updateSummary();
        // Columns were sized while empty: fit them to the first real answers, once
        // (later rounds keep whatever widths the user set).
        if (online > 0 && !m_view->property("fitted").toBool()) {
            m_view->setProperty("fitted", true);
            m_view->resizeColumnsToContents();
            m_view->setColumnWidth(CRouter, qMax(170, m_view->columnWidth(CRouter) + 8));
        }
    });
    connect(m_view, &QTableView::doubleClicked, this, [this](const QModelIndex &idx) {
        emit connectRequested(idx.siblingAtColumn(CRouter).data(IdRole).toString(), {});
    });
    connect(m_view, &QTableView::customContextMenuRequested, this, &FleetView::showMenu);
}

void FleetView::setDevices(const QList<DeviceEntry> &devices)
{
    m_devices = devices;
    if (m_scheduler)
        m_scheduler->setDevices(devices);
    m_monitor->setDevices(devices);
    rebuild();
}

void FleetView::setFilter(const QString &text)
{
    m_proxy->setFilterFixedString(text);
    emit countsChanged();
}

int FleetView::visibleRows() const
{
    return m_proxy->rowCount();
}

void FleetView::refresh()
{
    m_refresh->setEnabled(false);
    m_monitor->refresh();
    if (!m_monitor->isBusy())
        m_refresh->setEnabled(true);
}

void FleetView::setActive(bool active)
{
    if (m_active == active)
        return;
    m_active = active;
    m_monitor->setAutoRefresh(active ? RefreshSeconds : 0);
    if (active)
        refresh();
}

void FleetView::rebuild()
{
    m_view->setSortingEnabled(false);
    m_model->removeRows(0, m_model->rowCount());
    for (const DeviceEntry &e : std::as_const(m_devices)) {
        QList<QStandardItem *> row;
        for (int c = 0; c < CCount; ++c) {
            auto *it = new QStandardItem;
            it->setData(e.id, IdRole);
            row << it;
        }
        const QString name = e.name.isEmpty() ? e.host() : e.name;
        row[CRouter]->setText(name);
        row[CRouter]->setData(name.toLower(), SortRole);
        row[CAddress]->setText(e.address);
        row[CAddress]->setData(e.address, SortRole);
        row[CRouter]->setData(e.group, GroupRole);
        row[CGroup]->setText(e.group);
        row[CGroup]->setData(e.group.toLower(), SortRole);
        m_model->appendRow(row);
        updateRow(e.id);
    }
    m_view->setSortingEnabled(true);
    m_view->resizeColumnsToContents();
    m_view->setColumnWidth(CRouter, qMax(170, m_view->columnWidth(CRouter)));
    fillGroups();
    updateSummary();
    emit countsChanged();
}

int FleetView::rowOf(const QString &id) const
{
    for (int r = 0; r < m_model->rowCount(); ++r)
        if (m_model->item(r, CRouter)->data(IdRole).toString() == id)
            return r;
    return -1;
}

QString FleetView::cellText(const QString &id, Col col) const
{
    const int r = rowOf(id);
    return r < 0 ? QString() : m_model->item(r, col)->text();
}

void FleetView::updateRow(const QString &id)
{
    const int r = rowOf(id);
    if (r < 0)
        return;
    const ThemeTokens &t = Theme::tokens();
    const FleetInfo i = m_monitor->info(id);
    auto set = [&](Col c, const QString &text, const QVariant &sort = {}, const QColor &color = {}) {
        QStandardItem *it = m_model->item(r, c);
        it->setText(text);
        it->setData(sort.isValid() ? sort : QVariant(text.toLower()), SortRole);
        it->setForeground(color.isValid() ? QBrush(color) : QBrush());
    };
    const bool online = i.state == FleetInfo::Online;
    const bool troubled = m_alerts && m_alerts->troubled().contains(id);
    const QColor dot = online && troubled ? t.warn
                       : online ? t.good
                       : i.state == FleetInfo::Checking || i.state == FleetInfo::Unknown ? t.muted
                       : i.state == FleetInfo::NoPassword ? t.muted
                                                          : t.bad;
    QStandardItem *name = m_model->item(r, CRouter);
    name->setIcon(Icons::get(QStringLiteral("router"), dot));
    name->setToolTip(i.error.isEmpty() ? stateText(i) : QStringLiteral("%1\n%2").arg(stateText(i), i.error));
    m_model->item(r, CAddress)->setToolTip(stateText(i));

    set(CModel, i.model);
    set(CFirmware, i.firmware);
    if (i.updateAvailable())
        set(CUpdate, i.update, QStringLiteral("0") + i.update, t.accent);
    else if (!i.update.isEmpty())
        set(CUpdate, tr("up to date"), QStringLiteral("1"), t.muted);
    else
        set(CUpdate, QString(), QStringLiteral("2"));
    set(CUptime, online && i.uptime >= 0 ? Format::duration(i.uptime) : QString(), double(online ? i.uptime : -1));
    set(CLoad, online && i.load >= 0 ? QString::number(i.load, 'f', 2) : QString(), online ? i.load : -1.0,
        i.load >= 2.0 ? t.warn : QColor());
    set(CRam, online && i.ramPercent >= 0 ? QStringLiteral("%1 %").arg(qRound(i.ramPercent)) : QString(),
        online ? i.ramPercent : -1.0, i.ramPercent >= 90 ? t.warn : QColor());
    if (online && (!std::isnan(i.rsrp) || !std::isnan(i.rssi))) {
        const auto q = !std::isnan(i.rsrp) ? SignalQuality::rsrp(i.rsrp) : SignalQuality::rssi(i.rssi);
        const double shown = !std::isnan(i.rsrp) ? i.rsrp : i.rssi;
        set(CSignal, QStringLiteral("%1 dBm · %2").arg(qRound(shown)).arg(q.text), shown, q.color);
    } else {
        set(CSignal, QString(), -1000.0);
    }
    const QString op = i.network.isEmpty() ? i.operatorName : QStringLiteral("%1 · %2").arg(i.operatorName, i.network);
    set(COperator, online ? op : QString());
    set(CSerial, i.serial);
    set(CMac, i.mac);
    set(CImei, i.imei);
    set(CIccid, i.iccid);
    if (online)
        set(CChecked, i.checked.toString(QStringLiteral("HH:mm:ss")), i.checked);
    else
        set(CChecked, stateText(i), i.checked, i.state == FleetInfo::Checking || i.state == FleetInfo::NoPassword ? t.muted : t.bad);
    if (i.state != FleetInfo::Checking)
        updateSummary();
}

void FleetView::fillGroups()
{
    const QString keep = m_groupBox->currentData().toString();
    const QSignalBlocker block(m_groupBox);
    m_groupBox->clear();
    m_groupBox->addItem(tr("All groups"), QString());
    for (const QString &g : groups())
        m_groupBox->addItem(g, g);
    const int i = m_groupBox->findData(keep);
    m_groupBox->setCurrentIndex(i < 0 ? 0 : i);
    m_groupBox->setVisible(m_groupBox->count() > 1);
    if (i < 0 && !keep.isEmpty())
        setGroupFilter(QString());
}

QStringList FleetView::groups() const
{
    QStringList out;
    for (const DeviceEntry &e : std::as_const(m_devices))
        if (!e.group.isEmpty() && !out.contains(e.group, Qt::CaseInsensitive))
            out << e.group;
    out.sort(Qt::CaseInsensitive);
    return out;
}

void FleetView::setGroupFilter(const QString &group)
{
    static_cast<FleetProxy *>(m_proxy)->setGroup(group);
    const int i = m_groupBox->findData(group);
    if (i >= 0 && m_groupBox->currentIndex() != i) {
        const QSignalBlocker block(m_groupBox);
        m_groupBox->setCurrentIndex(i);
    }
    emit countsChanged();
}

void FleetView::selectGroup(const QString &group)
{
    m_view->clearSelection();
    for (int r = 0; r < m_proxy->rowCount(); ++r)
        if (m_proxy->index(r, CRouter).data(GroupRole).toString().compare(group, Qt::CaseInsensitive) == 0)
            m_view->selectionModel()->select(m_proxy->index(r, 0), QItemSelectionModel::Select | QItemSelectionModel::Rows);
}

QString FleetView::inventoryCsv() const
{
    QStringList lines;
    lines << QStringList{tr("Router"), tr("Address"), tr("Group"), tr("Model"), tr("Serial"), tr("MAC"), tr("Firmware"),
                         tr("Firmware on server"), tr("IMEI"), tr("ICCID"), tr("Operator"), tr("Uptime (s)"),
                         tr("State"), tr("Checked")}
                 .join(u',');
    for (const DeviceEntry &e : std::as_const(m_devices)) {
        const FleetInfo i = m_monitor->info(e.id);
        QString state;
        switch (i.state) {
        case FleetInfo::Online: state = QStringLiteral("online"); break;
        case FleetInfo::Offline: state = QStringLiteral("offline"); break;
        case FleetInfo::AuthFailed: state = QStringLiteral("login failed"); break;
        case FleetInfo::NoPassword: state = QStringLiteral("no saved password"); break;
        case FleetInfo::Error: state = QStringLiteral("error"); break;
        default: state = QStringLiteral("unknown"); break;
        }
        const QStringList cells{e.name.isEmpty() ? e.host() : e.name, e.address, e.group,
                                i.model.isEmpty() ? e.model : i.model, i.serial, i.mac, i.firmware,
                                i.updateAvailable() ? i.update : QString(), i.imei, i.iccid, i.operatorName,
                                i.uptime >= 0 ? QString::number(i.uptime) : QString(), state,
                                i.checked.isValid() ? i.checked.toString(Qt::ISODate) : QString()};
        QStringList row;
        for (const QString &c : cells)
            row << csvCell(c);
        lines << row.join(u',');
    }
    return lines.join(QStringLiteral("\r\n")) + QStringLiteral("\r\n");
}

bool FleetView::exportInventory(const QString &path) const
{
    QFile f(path);
    if (!f.open(QIODevice::WriteOnly | QIODevice::Truncate))
        return false;
    f.write("\xEF\xBB\xBF"); // UTF-8 BOM: Excel reads Cyrillic names right
    f.write(inventoryCsv().toUtf8());
    return true;
}

void FleetView::runBulk(int action, const QStringList &ids)
{
    QList<DeviceEntry> picked;
    for (const DeviceEntry &e : std::as_const(m_devices))
        if (ids.contains(e.id))
            picked << e;
    if (picked.isEmpty())
        return;
    BulkDialog dlg(picked, BulkJob::Action(action), this);
    connect(&dlg, &BulkDialog::routerDone, this, [this](const QString &id) { m_monitor->refreshOne(id); });
    dlg.exec();
}

void FleetView::updateAlertsButton()
{
    const int n = m_alerts->unseen();
    m_alertsBtn->setText(n > 0 ? tr("Alerts %1").arg(n) : tr("Alerts"));
    m_alertsBtn->setIcon(Icons::get(QStringLiteral("info"), n > 0 ? Theme::tokens().warn : QColor()));
}

void FleetView::showAlerts(int tab)
{
    const ThemeTokens &t = Theme::tokens();
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Fleet alerts"));
    dlg.resize(760, 480);
    auto *v = new QVBoxLayout(&dlg);
    auto *tabs = new QTabWidget(&dlg);

    // Events
    auto *events = new QWidget(tabs);
    auto *ev = new QVBoxLayout(events);
    auto *table = new QTableWidget(0, 3, events);
    table->setHorizontalHeaderLabels({tr("Time"), tr("Router"), tr("Event")});
    table->verticalHeader()->hide();
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setShowGrid(false);
    table->setAlternatingRowColors(true);
    table->setWordWrap(false);
    table->horizontalHeader()->setStretchLastSection(true);
    table->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    const QList<Alert> history = m_alerts->history();
    table->setRowCount(int(history.size()));
    for (int r = 0; r < history.size(); ++r) {
        const Alert &a = history.at(r);
        auto *when = new QTableWidgetItem(a.when.toString(QStringLiteral("yyyy-MM-dd HH:mm:ss")));
        auto *router = new QTableWidgetItem(a.router);
        auto *text = new QTableWidgetItem(a.text);
        text->setForeground(a.kind == Alert::FirmwareAvailable || a.kind == Alert::JobDone ? t.accent
                            : a.kind == Alert::ConfigChanged                             ? t.warn
                            : a.problem()                                                ? t.bad
                                                                                         : t.good);
        table->setItem(r, 0, when);
        table->setItem(r, 1, router);
        table->setItem(r, 2, text);
    }
    table->resizeColumnToContents(0);
    table->setColumnWidth(1, 180);
    ev->addWidget(history.isEmpty() ? static_cast<QWidget *>(makeLabel(tr("No events yet. They appear while the fleet is watched (Fleet tab open, or in the background)."), QStringLiteral("Muted"), events))
                                    : table);
    auto *clearBtn = new QPushButton(Icons::get(QStringLiteral("trash")), tr("Clear"), events);
    auto *evButtons = new QHBoxLayout;
    evButtons->addStretch();
    evButtons->addWidget(clearBtn);
    ev->addLayout(evButtons);
    connect(clearBtn, &QPushButton::clicked, &dlg, [this, table] {
        m_alerts->clear();
        table->setRowCount(0);
    });
    tabs->addTab(events, Icons::get(QStringLiteral("list"), t.muted), tr("Events"));

    // Rules
    AlertRules r = m_alerts->rules();
    auto *rules = new QWidget(tabs);
    auto *form = new QFormLayout(rules);
    auto row = [&](const QString &text, bool on, QWidget *value) {
        auto *box = new QCheckBox(text, rules);
        box->setChecked(on);
        if (value) {
            value->setEnabled(on);
            connect(box, &QCheckBox::toggled, value, &QWidget::setEnabled);
        }
        form->addRow(box, value ? value : new QWidget(rules));
        return box;
    };
    auto *minutes = new QSpinBox(rules);
    minutes->setRange(1, 240);
    minutes->setSuffix(tr(" min"));
    minutes->setValue(r.offlineMinutes);
    auto *rsrp = new QDoubleSpinBox(rules);
    rsrp->setRange(-140, -60);
    rsrp->setDecimals(0);
    rsrp->setSuffix(tr(" dBm"));
    rsrp->setValue(r.rsrpBelow);
    auto *load = new QDoubleSpinBox(rules);
    load->setRange(0.1, 50);
    load->setSingleStep(0.5);
    load->setValue(r.loadAbove);
    auto *ram = new QSpinBox(rules);
    ram->setRange(10, 100);
    ram->setSuffix(tr(" %"));
    ram->setValue(int(r.ramAbove));
    QCheckBox *offBox = row(tr("Not answering for longer than"), r.offline, minutes);
    QCheckBox *sigBox = row(tr("Mobile signal (RSRP) below"), r.signal, rsrp);
    QCheckBox *loadBox = row(tr("CPU load average above"), r.load, load);
    QCheckBox *ramBox = row(tr("Memory used above"), r.ram, ram);
    QCheckBox *rebootBox = row(tr("Router restarted"), r.reboot, nullptr);
    QCheckBox *fwBox = row(tr("New firmware on Teltonika's server"), r.firmware, nullptr);
    auto *bg = new QCheckBox(tr("Watch the routers in the background (every minute), not only while the Fleet tab is open"), rules);
    bg->setChecked(r.background);
    form->addRow(bg);
    auto *note = makeLabel(tr("Events show here and as desktop notifications. Routers need a saved password."),
                           QStringLiteral("Muted"), rules);
    note->setWordWrap(true);
    form->addRow(note);
    tabs->addTab(rules, Icons::get(QStringLiteral("settings"), t.muted), tr("Rules"));

    // Schedule
    ScheduleSettings sch = m_scheduler->settings();
    auto *schedule = new QWidget(tabs);
    auto *sf = new QFormLayout(schedule);
    auto timeEdit = [schedule](const QTime &tm) {
        auto *e = new QTimeEdit(tm, schedule);
        e->setDisplayFormat(QStringLiteral("HH:mm"));
        return e;
    };
    auto *backupBox = new QCheckBox(tr("Back up every router daily at"), schedule);
    backupBox->setChecked(sch.backup);
    auto *backupAt = timeEdit(sch.backupAt);
    sf->addRow(backupBox, backupAt);
    auto *keepB = new QSpinBox(schedule);
    keepB->setRange(1, 365);
    keepB->setValue(sch.keepBackups);
    keepB->setSuffix(tr(" backups per router"));
    sf->addRow(tr("Keep the newest"), keepB);
    auto *dirRow = new QHBoxLayout;
    auto *dir = new QLineEdit(QDir::toNativeSeparators(sch.backupFolder()), schedule);
    auto *browse = new QPushButton(tr("Browse…"), schedule);
    dirRow->addWidget(dir, 1);
    dirRow->addWidget(browse);
    sf->addRow(tr("Folder"), dirRow);
    connect(browse, &QPushButton::clicked, &dlg, [&dlg, dir] {
        const QString d = QFileDialog::getExistingDirectory(&dlg, tr("Folder for backups"), dir->text());
        if (!d.isEmpty())
            dir->setText(QDir::toNativeSeparators(d));
    });
    auto *snapBox = new QCheckBox(tr("Take a configuration snapshot of every router daily at"), schedule);
    snapBox->setChecked(sch.snapshot);
    auto *snapAt = timeEdit(sch.snapshotAt);
    sf->addRow(snapBox, snapAt);
    auto *keepS = new QSpinBox(schedule);
    keepS->setRange(2, 365);
    keepS->setValue(sch.keepSnapshots);
    keepS->setSuffix(tr(" snapshots per router"));
    sf->addRow(tr("Keep the newest"), keepS);
    auto *schNote = makeLabel(tr("A snapshot that differs from the one before raises \"configuration changed\" (see "
                                 "Snapshots to look at the differences). Jobs run while TeltoBox is running; if the PC was "
                                 "off at that time they run when TeltoBox starts later that day."),
                              QStringLiteral("Muted"), schedule);
    schNote->setWordWrap(true);
    sf->addRow(schNote);
    auto lastText = [this](FleetScheduler::Job j) {
        const QDateTime last = m_scheduler->lastRun(j);
        return last.isValid() ? last.toString(QStringLiteral("yyyy-MM-dd HH:mm")) : tr("never");
    };
    auto *last = makeLabel(tr("Last backups: %1 · last snapshots: %2").arg(lastText(FleetScheduler::Backups),
                                                                           lastText(FleetScheduler::Snapshots)),
                           QStringLiteral("Muted"), schedule);
    sf->addRow(last);
    auto *runRow = new QHBoxLayout;
    auto *runBackups = new QPushButton(Icons::get(QStringLiteral("archive")), tr("Back up all now"), schedule);
    auto *runSnaps = new QPushButton(Icons::get(QStringLiteral("clock")), tr("Snapshot all now"), schedule);
    runRow->addWidget(runBackups);
    runRow->addWidget(runSnaps);
    runRow->addStretch();
    sf->addRow(runRow);
    auto applySchedule = [=, this] {
        ScheduleSettings s = m_scheduler->settings();
        s.backup = backupBox->isChecked();
        s.backupAt = backupAt->time();
        s.keepBackups = keepB->value();
        s.backupDir = QDir::fromNativeSeparators(dir->text().trimmed());
        s.snapshot = snapBox->isChecked();
        s.snapshotAt = snapAt->time();
        s.keepSnapshots = keepS->value();
        s.save();
        m_scheduler->setSettings(s);
    };
    connect(runBackups, &QPushButton::clicked, &dlg, [=, this] {
        applySchedule();
        m_scheduler->run(FleetScheduler::Backups);
        last->setText(tr("Backing up all routers… the result shows in Events."));
    });
    connect(runSnaps, &QPushButton::clicked, &dlg, [=, this] {
        applySchedule();
        m_scheduler->run(FleetScheduler::Snapshots);
        last->setText(tr("Taking snapshots… the result shows in Events."));
    });
    tabs->addTab(schedule, Icons::get(QStringLiteral("clock"), t.muted), tr("Schedule"));
    tabs->setCurrentIndex(tab);
    v->addWidget(tabs, 1);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel, &dlg);
    connect(buttons, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    v->addWidget(buttons);
    m_alerts->markSeen();
    if (dlg.exec() != QDialog::Accepted)
        return;
    r.offline = offBox->isChecked();
    r.offlineMinutes = minutes->value();
    r.signal = sigBox->isChecked();
    r.rsrpBelow = rsrp->value();
    r.load = loadBox->isChecked();
    r.loadAbove = load->value();
    r.ram = ramBox->isChecked();
    r.ramAbove = ram->value();
    r.reboot = rebootBox->isChecked();
    r.firmware = fwBox->isChecked();
    r.background = bg->isChecked();
    r.save();
    applySchedule();
    m_alerts->setRules(r);
    emit rulesChanged();
}

QString FleetView::summary() const
{
    return m_summary->text();
}

void FleetView::updateSummary()
{
    int online = 0, offline = 0, updates = 0;
    for (const DeviceEntry &e : std::as_const(m_devices)) {
        const FleetInfo i = m_monitor->info(e.id);
        online += i.state == FleetInfo::Online;
        offline += i.state == FleetInfo::Offline || i.state == FleetInfo::AuthFailed || i.state == FleetInfo::Error;
        updates += i.updateAvailable();
    }
    QStringList parts{tr("%n router(s)", nullptr, int(m_devices.size()))};
    if (online)
        parts << tr("%1 online").arg(online);
    if (offline)
        parts << tr("%1 not answering").arg(offline);
    if (updates)
        parts << tr("%n firmware update(s) available", nullptr, updates);
    m_summary->setText(parts.join(QStringLiteral("  ·  ")));
}

QStringList FleetView::selectedIds() const
{
    QStringList ids;
    for (const QModelIndex &idx : m_view->selectionModel()->selectedRows(CRouter))
        ids << idx.data(IdRole).toString();
    return ids;
}

void FleetView::showMenu(const QPoint &pos)
{
    const QModelIndex idx = m_view->indexAt(pos);
    if (!idx.isValid())
        return;
    if (!m_view->selectionModel()->isRowSelected(idx.row(), {}))
        m_view->selectRow(idx.row());
    const QString id = idx.siblingAtColumn(CRouter).data(IdRole).toString();
    const QStringList ids = selectedIds();
    QMenu menu(this);
    menu.addAction(Icons::get(QStringLiteral("plug")), tr("Connect"), this, [this, id] { emit connectRequested(id, {}); });
    menu.addAction(Icons::get(QStringLiteral("chip")), tr("Open firmware page"), this,
                   [this, id] { emit connectRequested(id, {QStringLiteral("firmware")}); });
    menu.addAction(Icons::get(QStringLiteral("archive")), tr("Back up…"), this, [this, ids] { emit backupRequested(ids); });
    menu.addSeparator();
    const QString n = ids.size() > 1 ? tr(" (%1 routers)").arg(ids.size()) : QString();
    menu.addAction(Icons::get(QStringLiteral("chip")), tr("Update firmware…") + n, this,
                   [this, ids] { runBulk(BulkJob::Firmware, ids); });
    menu.addAction(Icons::get(QStringLiteral("clock")), tr("Take snapshot") + n, this,
                   [this, ids] { runBulk(BulkJob::Snapshot, ids); });
    menu.addAction(Icons::get(QStringLiteral("power"), Theme::tokens().bad), tr("Reboot…") + n, this,
                   [this, ids] { runBulk(BulkJob::Reboot, ids); });
    menu.addSeparator();
    menu.addAction(Icons::get(QStringLiteral("refresh")), tr("Check again"), this, [this, ids] {
        for (const QString &one : ids)
            m_monitor->refreshOne(one);
    });
    menu.addSeparator();
    menu.addAction(Icons::get(QStringLiteral("bookmark")), tr("Set group…") + n, this, [this, ids] { emit groupRequested(ids); });
    const QString group = idx.siblingAtColumn(CRouter).data(GroupRole).toString();
    if (!group.isEmpty())
        menu.addAction(Icons::get(QStringLiteral("list")), tr("Select group \"%1\"").arg(group), this,
                       [this, group] { selectGroup(group); });
    menu.addSeparator();
    TableTools::addCopyActions(&menu, m_view, pos, QStringLiteral("fleet"));
    menu.exec(m_view->viewport()->mapToGlobal(pos));
}
