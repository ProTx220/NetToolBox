#pragma once

#include <QJsonValue>
#include <QList>
#include <QWidget>

class QLabel;
class QLineEdit;
class QPushButton;
class QSortFilterProxyModel;
class QStandardItemModel;
class QTableView;
class QTimer;
class QToolButton;
class RutosClient;

// Devices on the router's networks, merged from DHCP leases, the ARP table and the
// topology scan. Right-click: ping / traceroute from the router, Wake on LAN, copy.
class ClientsView : public QWidget
{
    Q_OBJECT
public:
    enum Col { CState, CName, CIp, CMac, CVendor, CInterface, CSource, CLease, CCount };
    enum class Reach { Unknown, Reachable, Stale, Failed };

    struct Client {
        QString ip;
        QString mac;       // lower case, ':' separated
        QString hostname;
        QString vendor;
        QString interface;
        Reach reach = Reach::Unknown;
        qint64 leaseSeconds = -1; // DHCP lease left, -1 = no lease
        bool fromDhcp = false, fromArp = false, fromScan = false;
    };
    // One entry per MAC (or per IP without a MAC), sorted by IP.
    static QList<Client> merge(const QJsonValue &leases, const QJsonValue &neighbors, const QJsonValue &scan);
    static QString normalizeMac(const QString &mac);

    explicit ClientsView(RutosClient *client, QWidget *parent = nullptr);

    void refresh();
    void startScan();
    void wake(const QString &mac, const QString &name);
    int rowCount() const;
    QList<Client> clients() const { return m_clients; }
    QTableView *tableView() const { return m_view; }
    void setFilter(const QString &text);

signals:
    void loaded(int count);
    void scanFinished(bool ok, int found);
    void woke(bool ok, const QString &error);
    void toolRequested(const QString &tool, const QString &host);

protected:
    void showEvent(QShowEvent *e) override;
    void hideEvent(QHideEvent *e) override;

private:
    void rebuild();
    void pollScan();
    void showMenu(const QPoint &pos);

    RutosClient *m_client;
    QStandardItemModel *m_model = nullptr;
    QSortFilterProxyModel *m_proxy = nullptr;
    QTableView *m_view = nullptr;
    QLineEdit *m_search = nullptr;
    QLabel *m_summary = nullptr;
    QToolButton *m_scanBtn = nullptr;
    QTimer *m_auto = nullptr;
    QTimer *m_scanTimer = nullptr;
    int m_scanPolls = 0;
    QString m_scanStart; // "start" of the scan we asked for
    bool m_shown = false;

    QJsonValue m_leases, m_neighbors, m_scan;
    int m_pending = 0;
    QList<Client> m_clients;
};
