#pragma once

#include <QHash>
#include <QJsonValue>
#include <QWidget>

class QGridLayout;
class QLabel;
class QTimer;
class QVBoxLayout;
class JsonTableView;
class MetricCard;
class RutosClient;
class SignalBars;

// Overview page: metric tiles, device facts, interface summary and all raw properties.
class DashboardView : public QWidget
{
    Q_OBJECT
public:
    explicit DashboardView(RutosClient *client, QWidget *parent = nullptr);

private:
    void poll();
    void onStatus(const QJsonValue &data);
    void onUsage(const QJsonValue &data);
    void onModems(const QJsonValue &data);
    void onInterfaces(const QJsonValue &data);

    RutosClient *m_client;
    QTimer *m_timer = nullptr;
    QHash<QString, bool> m_inFlight;
    bool m_usageMissing = false;
    int m_cpuCount = 1;

    MetricCard *m_uptime = nullptr;
    MetricCard *m_cpu = nullptr;
    MetricCard *m_mem = nullptr;
    MetricCard *m_signal = nullptr;
    SignalBars *m_bars = nullptr;
    QHash<QString, QLabel *> m_facts;
    QVBoxLayout *m_ifaceRows = nullptr;
    QLabel *m_ifaceNote = nullptr;
    JsonTableView *m_props = nullptr;
};
