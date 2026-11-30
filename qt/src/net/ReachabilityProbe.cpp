#include "ReachabilityProbe.h"

#include <QElapsedTimer>
#include <QNetworkProxy>
#include <QTcpSocket>
#include <QTimer>

#include <memory>

namespace {
constexpr int kIntervalMs = 15000;
constexpr int kTimeoutMs = 2500;
} // namespace

ReachabilityProbe::ReachabilityProbe(QObject *parent)
    : QObject(parent)
{
    m_timer = new QTimer(this);
    m_timer->setInterval(kIntervalMs);
    connect(m_timer, &QTimer::timeout, this, &ReachabilityProbe::probeNow);
}

void ReachabilityProbe::setTargets(const QHash<QString, Target> &targets)
{
    m_targets = targets;
    probeNow();
    m_timer->start();
}

void ReachabilityProbe::probeNow()
{
    ++m_round;
    for (auto it = m_targets.begin(); it != m_targets.end(); ++it)
        probe(it.key(), it.value());
}

void ReachabilityProbe::probe(const QString &id, const Target &t)
{
    auto *sock = new QTcpSocket(this);
    sock->setProxy(QNetworkProxy::NoProxy);
    auto done = std::make_shared<bool>(false);
    auto timer = std::make_shared<QElapsedTimer>();
    timer->start();
    const quint64 round = m_round;

    auto finish = [this, sock, done, timer, id, round](bool online) {
        if (*done)
            return;
        *done = true;
        const int ms = online ? int(timer->elapsed()) : -1;
        sock->abort();
        sock->deleteLater();
        // Ignore stale answers from an earlier round or a removed target.
        if (round == m_round && m_targets.contains(id))
            emit result(id, online, ms);
    };
    connect(sock, &QTcpSocket::connected, this, [finish] { finish(true); });
    connect(sock, &QTcpSocket::errorOccurred, this, [finish] { finish(false); });
    QTimer::singleShot(kTimeoutMs, sock, [finish] { finish(false); });
    sock->connectToHost(t.host, t.port);
}
