#pragma once

#include <QHash>
#include <QObject>
#include <QString>

class QTimer;

// Periodically checks whether saved routers answer on their web port (TCP connect),
// and how long the handshake takes. Cheap: one socket per router per round.
class ReachabilityProbe : public QObject
{
    Q_OBJECT
public:
    struct Target {
        QString host;
        quint16 port;
    };

    explicit ReachabilityProbe(QObject *parent = nullptr);

    // Replaces the watched set and probes it right away.
    void setTargets(const QHash<QString, Target> &targets);
    void probeNow();

signals:
    // latencyMs < 0 when unreachable
    void result(const QString &id, bool online, int latencyMs);

private:
    void probe(const QString &id, const Target &t);

    QHash<QString, Target> m_targets;
    QTimer *m_timer = nullptr;
    quint64 m_round = 0;
};
