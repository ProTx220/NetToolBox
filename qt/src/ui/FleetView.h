#pragma once

#include "core/DeviceStore.h"

#include <QWidget>

class AlertEngine;
class FleetScheduler;
class FleetMonitor;
struct Alert;
class QComboBox;
class QLabel;
class QSortFilterProxyModel;
class QStandardItemModel;
class QTableView;
class QToolButton;

// Launcher "Fleet" tab: one row per saved router with its live state (online, model, firmware,
// update available, uptime, load, memory, mobile signal), polled with the saved credentials.
class FleetView : public QWidget
{
    Q_OBJECT
public:
    enum Col { CRouter, CAddress, CGroup, CModel, CFirmware, CUpdate, CUptime, CLoad, CRam, CSignal, COperator,
               CSerial, CMac, CImei, CIccid, CChecked, CCount };

    explicit FleetView(QWidget *parent = nullptr);

    void setDevices(const QList<DeviceEntry> &devices);
    void setFilter(const QString &text);
    // "" = all groups.
    void setGroupFilter(const QString &group);
    QStringList groups() const;
    // Selects every visible router of a group.
    void selectGroup(const QString &group);
    QStringList selectedRouterIds() const { return selectedIds(); }
    // Inventory of all routers (CSV with a header row, also what Export writes).
    QString inventoryCsv() const;
    bool exportInventory(const QString &path) const;
    void refresh();
    // Polls only while the tab is on screen.
    void setActive(bool active);
    FleetMonitor *monitor() const { return m_monitor; }
    AlertEngine *alerts() const { return m_alerts; }
    FleetScheduler *scheduler() const { return m_scheduler; }
    void showAlerts(int tab = 0); // 0 events, 1 rules
    // Reboot / firmware update / snapshot of several routers (selected rows), in a dialog.
    void runBulk(int action, const QStringList &ids);
    QTableView *tableView() const { return m_view; }
    int rowOf(const QString &id) const; // source model row
    QString cellText(const QString &id, Col col) const;
    QString summary() const;
    int visibleRows() const;

signals:
    void connectRequested(const QString &id, const QStringList &pages);
    void backupRequested(const QStringList &ids);
    // "Set group…" on these routers: the launcher owns the address book.
    void groupRequested(const QStringList &ids);
    void countsChanged();
    // A rule fired (for the tray); also in alerts()->history().
    void alertRaised(const Alert &alert);
    // Rules changed: background watching may be on / off now.
    void rulesChanged();

private:
    void rebuild();
    void updateRow(const QString &id);
    void updateSummary();
    void showMenu(const QPoint &pos);
    QStringList selectedIds() const;

    FleetMonitor *m_monitor = nullptr;
    QStandardItemModel *m_model = nullptr;
    QSortFilterProxyModel *m_proxy = nullptr;
    QTableView *m_view = nullptr;
    QLabel *m_summary = nullptr;
    QToolButton *m_refresh = nullptr;
    QToolButton *m_alertsBtn = nullptr;
    QComboBox *m_groupBox = nullptr;
    void fillGroups();
    AlertEngine *m_alerts = nullptr;
    FleetScheduler *m_scheduler = nullptr;
    void updateAlertsButton();
    QList<DeviceEntry> m_devices;
    bool m_active = false;
};
