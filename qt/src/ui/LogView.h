#pragma once

#include <QSet>
#include <QString>
#include <QWidget>

class EmptyState;
class QComboBox;
class QLabel;
class QLineEdit;
class QSortFilterProxyModel;
class QSpinBox;
class QStackedWidget;
class QStandardItemModel;
class QTabBar;
class QTableView;
class QTimer;
class QToolButton;
class RutosClient;
struct ApiResult;

// Router events log (System > Maintenance > Events Log in the WebUI), WinBox "Log" style:
// groups, search on the router, level filter, follow mode that highlights new entries.
// GET /api/events_log/config[/<system|events|connections|network>]?limit=&sortby=id&orderby=desc&search=
class LogView : public QWidget
{
    Q_OBJECT
public:
    explicit LogView(RutosClient *client, QWidget *parent = nullptr);

    enum Level { AnyLevel, WarningsAndErrors, ErrorsOnly };
    enum class Severity { Info, Warning, Error };
    // From the entry's type and text ("error", "failed", "lost" ... / "warning", "disconnected" ...).
    static Severity severityOf(const QString &type, const QString &text);

    void setGroup(const QString &group); // "" = all groups
    void setSearch(const QString &text);
    void setLevel(Level level);
    int rowCount() const;    // rows shown (after the level filter)
    int newRowCount() const { return m_newCount; }
    QTableView *tableView() const { return m_view; }

public slots:
    void refresh();

signals:
    void loaded(int rows);

private:
    void onData(const ApiResult &r, int generation);
    QString endpoint() const;

    RutosClient *m_client;
    QString m_group;
    bool m_inFlight = false;
    bool m_loaded = false;
    int m_generation = 0;
    int m_newCount = 0;
    QSet<QString> m_seen;

    QTabBar *m_groups = nullptr;
    QLineEdit *m_search = nullptr;
    QComboBox *m_level = nullptr;
    QSpinBox *m_limit = nullptr;
    QToolButton *m_follow = nullptr;
    QToolButton *m_refreshBtn = nullptr;
    QLabel *m_info = nullptr;
    QLabel *m_error = nullptr;
    QStackedWidget *m_stack = nullptr;
    EmptyState *m_empty = nullptr;
    QTableView *m_view = nullptr;
    QStandardItemModel *m_model = nullptr;
    QSortFilterProxyModel *m_proxy = nullptr;
    QTimer *m_timer = nullptr;
    QTimer *m_searchDelay = nullptr;
};
