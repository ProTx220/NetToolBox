#pragma once

#include <QJsonArray>
#include <QWidget>

class QComboBox;
class QLabel;
class QTimer;
class JsonTableView;
class MetricCard;
class RutosClient;
class SignalBars;
class SignalGraph;

// Mobile (modem) page: connection facts, signal metric tiles, history graph and modem table.
class MobileView : public QWidget
{
    Q_OBJECT
public:
    explicit MobileView(RutosClient *client, QWidget *parent = nullptr);

private:
    void poll();
    void onData(const QJsonValue &data);
    void showModem(const QJsonValue &modem);

    RutosClient *m_client;
    bool m_inFlight = false;
    QJsonArray m_modems;

    QComboBox *m_modemCombo = nullptr;
    QLabel *m_modemTitle = nullptr;
    QLabel *m_state = nullptr;
    QLabel *m_operator = nullptr;
    QLabel *m_netType = nullptr;
    QLabel *m_band = nullptr;
    QLabel *m_temp = nullptr;
    QLabel *m_error = nullptr;
    MetricCard *m_rsrp = nullptr;
    MetricCard *m_sinr = nullptr;
    MetricCard *m_rsrq = nullptr;
    MetricCard *m_rssi = nullptr;
    SignalBars *m_bars = nullptr;
    SignalGraph *m_graph = nullptr;
    JsonTableView *m_table = nullptr;
    QTimer *m_timer = nullptr;
};
