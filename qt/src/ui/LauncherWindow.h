#pragma once

#include "core/DeviceStore.h"

#include <QHash>
#include <QMainWindow>
#include <QPair>

class QCheckBox;
class QComboBox;
class QLabel;
class QLineEdit;
class QListView;
class QProgressBar;
class QPushButton;
class QStackedWidget;
class QStandardItemModel;
class QTabBar;
class QToolButton;
class ListFilterModel;
class FleetView;
class NeighborScanner;
class QStandardItem;
class ReachabilityProbe;
class DeviceWindow;
class QVBoxLayout;
struct Neighbor;

// The one TeltoBox window (like WinBox). Home screen: connect panel on the left, saved /
// discovered / fleet routers on the right. A connected router replaces the home screen in the
// same window; several routers can stay connected and the home screen switches between them.
class LauncherWindow : public QMainWindow
{
    Q_OBJECT
public:
    explicit LauncherWindow(QWidget *parent = nullptr);
    ~LauncherWindow() override;

    // Router session on screen (nullptr: the home screen).
    DeviceWindow *currentSession() const;
    QList<DeviceWindow *> sessions() const { return m_sessions; }

public slots:
    void showHome();
    // Brings the session that contains `w` (a DeviceWindow or any widget inside one) on screen.
    void showSession(QWidget *w);

    // Like `winbox.exe <address> <user> <password>`: fill the form and connect.
    void quickConnect(const QString &address, const QString &user, const QString &password, bool https,
                      const QStringList &openPages = {});

protected:
    void closeEvent(QCloseEvent *e) override;
    bool eventFilter(QObject *watched, QEvent *e) override;

private:
    QWidget *buildConnectPanel();
    QWidget *buildListsPanel();
    QListView *makeList();
    void reloadSaved();
    void updateCounts();
    DeviceEntry entryFromForm() const;
    void fillForm(const DeviceEntry &e);
    void connectToDevice();
    void saveCurrent();
    void editEntry(const QString &id);
    void removeEntry(const QString &id);
    void showSavedMenu(const QPoint &pos);
    void startScan();
    // Batch backup dialog; `ids` = routers to tick (empty: all with a saved password).
    void backupRouters(const QStringList &ids);
    void onNeighbor(const Neighbor &n);
    void setBusy(bool busy);
    void onReachability(const QString &id, bool online, int ms);
    void applyReachability(QStandardItem *it, bool online, int ms);
    void setStatus(const QString &text, bool error = false);
    const DeviceEntry *entryById(const QString &id) const;
    DeviceWindow *sessionFor(const DeviceEntry &e) const;
    void addSession(DeviceWindow *w);
    void updateSessions();
    void updateTitle();
    void fitForSession();
    QString currentSavedId() const;

    DeviceStore m_store;
    QStringList m_openPages; // pages to open in the next device window

    QComboBox *m_address = nullptr;
    QLineEdit *m_login = nullptr;
    QLineEdit *m_password = nullptr;
    QCheckBox *m_https = nullptr;
    QCheckBox *m_ignoreSsl = nullptr;
    QCheckBox *m_keepPassword = nullptr;
    QPushButton *m_connectBtn = nullptr;
    QLabel *m_status = nullptr;

    QTabBar *m_tabs = nullptr;
    QStackedWidget *m_pages = nullptr;
    QLineEdit *m_search = nullptr;
    QToolButton *m_scanBtn = nullptr;
    QToolButton *m_backupBtn = nullptr;
    FleetView *m_fleet = nullptr;
    QToolButton *m_onlyTeltonika = nullptr;
    QProgressBar *m_scanProgress = nullptr;

    QStandardItemModel *m_savedModel = nullptr;
    ListFilterModel *m_savedProxy = nullptr;
    QListView *m_savedView = nullptr;
    QStackedWidget *m_savedStack = nullptr;

    QStandardItemModel *m_neighModel = nullptr;
    ListFilterModel *m_neighProxy = nullptr;
    QListView *m_neighView = nullptr;
    QStackedWidget *m_neighStack = nullptr;
    QLabel *m_neighEmpty = nullptr;

    NeighborScanner *m_scanner = nullptr;
    ReachabilityProbe *m_probe = nullptr;
    QHash<QString, QPair<bool, int>> m_reach; // device id -> (online, latency ms)

    QStackedWidget *m_screens = nullptr; // home screen + one page per connected router
    QWidget *m_home = nullptr;
    QList<DeviceWindow *> m_sessions;
    QWidget *m_sessionsBox = nullptr;    // "Connected" buttons on the home screen
    QVBoxLayout *m_sessionsLayout = nullptr;
};
