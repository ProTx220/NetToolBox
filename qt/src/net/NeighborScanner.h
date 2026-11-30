#pragma once

#include <QHash>
#include <QHostAddress>
#include <QList>
#include <QObject>
#include <QStringList>

struct Neighbor {
    QString ip;
    QString mac;        // "00:1E:42:AA:BB:CC"
    QString vendor;     // "Teltonika" when OUI matches
    QString iface;      // local interface name
    bool web = false;   // TCP/80 answered
    bool isTeltonika() const { return !vendor.isEmpty(); }
};

// Finds hosts on directly connected IPv4 subnets:
// 1) TCP probe on port 80 for every host (also fills the OS ARP cache),
// 2) reads the ARP table (`arp -a`) to get MACs,
// 3) marks Teltonika devices by MAC OUI.
class NeighborScanner : public QObject
{
    Q_OBJECT
public:
    explicit NeighborScanner(QObject *parent = nullptr);

    bool isRunning() const { return m_running; }
    void start();
    void stop();

    static QString vendorForMac(const QString &mac);

signals:
    void progress(int done, int total);
    void found(const Neighbor &n);
    void finished(int count);

private:
    struct Target {
        QHostAddress addr;
        QString iface;
    };
    void pump();
    void probe(const Target &t);
    void probeDone();
    void readArp();

    QList<Target> m_queue;
    QHash<QString, Neighbor> m_hits; // by ip
    QHash<QString, QString> m_ifaceByIp;
    QList<QPair<quint32, quint32>> m_subnets; // network, mask
    int m_total = 0;
    int m_done = 0;
    int m_active = 0;
    bool m_running = false;
    quint64 m_generation = 0;
};
