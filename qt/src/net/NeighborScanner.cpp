#include "NeighborScanner.h"

#include <QNetworkInterface>
#include <QProcess>
#include <QRegularExpression>
#include <QTcpSocket>
#include <QTimer>

#include <memory>

namespace {
constexpr int kMaxParallel = 96;
constexpr int kProbeTimeoutMs = 700;
constexpr int kMaxHostsPerSubnet = 1022; // never scan more than a /22

// MAC prefixes registered to Teltonika. Extend if a router shows up as "unknown".
const QStringList kTeltonikaOui = {QStringLiteral("001E42")};
} // namespace

NeighborScanner::NeighborScanner(QObject *parent)
    : QObject(parent)
{
}

QString NeighborScanner::vendorForMac(const QString &mac)
{
    QString hex = mac.toUpper();
    hex.remove(u':').remove(u'-');
    for (const QString &oui : kTeltonikaOui)
        if (hex.startsWith(oui))
            return QStringLiteral("Teltonika");
    return {};
}

void NeighborScanner::start()
{
    if (m_running)
        return;
    m_queue.clear();
    m_hits.clear();
    m_ifaceByIp.clear();
    m_subnets.clear();
    m_done = m_active = 0;
    ++m_generation;

    const auto ifaces = QNetworkInterface::allInterfaces();
    for (const QNetworkInterface &ni : ifaces) {
        const auto flags = ni.flags();
        if (!(flags & QNetworkInterface::IsUp) || !(flags & QNetworkInterface::IsRunning)
            || (flags & QNetworkInterface::IsLoopBack))
            continue;
        for (const QNetworkAddressEntry &ae : ni.addressEntries()) {
            const QHostAddress ip = ae.ip();
            if (ip.protocol() != QAbstractSocket::IPv4Protocol || ip.isLinkLocal())
                continue;
            int prefix = ae.prefixLength();
            if (prefix < 22)
                prefix = 24; // big networks: only our own /24
            if (prefix > 30)
                continue;
            const quint32 mask = prefix == 0 ? 0 : (0xFFFFFFFFu << (32 - prefix));
            const quint32 self = ip.toIPv4Address();
            const quint32 net = self & mask;
            const quint32 bcast = net | ~mask;
            m_subnets.append({net, mask});
            int count = 0;
            for (quint32 a = net + 1; a < bcast && count < kMaxHostsPerSubnet; ++a, ++count) {
                if (a == self)
                    continue;
                const QHostAddress host(a);
                m_queue.append({host, ni.humanReadableName()});
                m_ifaceByIp.insert(host.toString(), ni.humanReadableName());
            }
        }
    }

    m_total = int(m_queue.size());
    m_running = true;
    emit progress(0, m_total);
    if (m_total == 0) {
        readArp();
        return;
    }
    pump();
}

void NeighborScanner::stop()
{
    if (!m_running)
        return;
    m_queue.clear();
    ++m_generation; // pending probes become no-ops
    m_running = false;
    readArp();
}

void NeighborScanner::pump()
{
    while (m_running && m_active < kMaxParallel && !m_queue.isEmpty())
        probe(m_queue.takeFirst());
}

void NeighborScanner::probe(const Target &t)
{
    ++m_active;
    auto *sock = new QTcpSocket(this);
    const quint64 gen = m_generation;
    auto doneOnce = std::make_shared<bool>(false);

    auto finish = [this, sock, gen, doneOnce, t](bool alive, bool web) {
        if (*doneOnce)
            return;
        *doneOnce = true;
        sock->abort();
        sock->deleteLater();
        if (gen != m_generation)
            return;
        if (alive) {
            Neighbor &n = m_hits[t.addr.toString()];
            n.ip = t.addr.toString();
            n.iface = t.iface;
            n.web = n.web || web;
        }
        probeDone();
    };

    connect(sock, &QTcpSocket::connected, this, [finish] { finish(true, true); });
    connect(sock, &QTcpSocket::errorOccurred, this, [finish](QAbstractSocket::SocketError e) {
        // RST means the host exists but port 80 is closed.
        finish(e == QAbstractSocket::ConnectionRefusedError, false);
    });
    QTimer::singleShot(kProbeTimeoutMs, sock, [finish] { finish(false, false); });
    sock->connectToHost(t.addr, 80);
}

void NeighborScanner::probeDone()
{
    --m_active;
    ++m_done;
    if (m_done % 16 == 0 || m_done == m_total)
        emit progress(m_done, m_total);
    if (m_queue.isEmpty() && m_active == 0) {
        m_running = false;
        readArp();
        return;
    }
    pump();
}

void NeighborScanner::readArp()
{
    auto *proc = new QProcess(this);
    connect(proc, &QProcess::finished, this, [this, proc] {
        proc->deleteLater();
        // Rows look like "  192.168.1.1   00-1e-42-12-34-56   dynamic" (OS language does not matter).
        static const QRegularExpression row(
            QStringLiteral(R"((\d{1,3}(?:\.\d{1,3}){3})\s+([0-9a-fA-F]{2}(?:[-:][0-9a-fA-F]{2}){5}))"));
        const QString out = QString::fromLocal8Bit(proc->readAllStandardOutput());
        auto it = row.globalMatch(out);
        while (it.hasNext()) {
            const auto m = it.next();
            const QString ip = m.captured(1);
            QString mac = m.captured(2).toUpper().replace(u'-', u':');
            if (mac == QLatin1String("FF:FF:FF:FF:FF:FF") || mac.startsWith(QLatin1String("01:00:5E")))
                continue;
            const quint32 a = QHostAddress(ip).toIPv4Address();
            bool inScope = false;
            for (const auto &[net, mask] : std::as_const(m_subnets))
                if ((a & mask) == net && a != (net | ~mask))
                    inScope = true;
            if (!inScope)
                continue;
            Neighbor &n = m_hits[ip];
            n.ip = ip;
            n.mac = mac;
            n.vendor = vendorForMac(mac);
            if (n.iface.isEmpty())
                n.iface = m_ifaceByIp.value(ip);
        }
        for (const Neighbor &n : std::as_const(m_hits))
            emit found(n);
        emit progress(m_total, m_total);
        emit finished(int(m_hits.size()));
    });
#ifdef Q_OS_WIN
    proc->start(QStringLiteral("arp"), {QStringLiteral("-a")});
#else
    proc->start(QStringLiteral("ip"), {QStringLiteral("neigh")});
#endif
}
