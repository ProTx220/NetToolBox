#pragma once

#include <QJsonObject>
#include <QWidget>

class MetricCard;
class QComboBox;
class QLabel;
class QPushButton;
class QTableWidget;
class QTimer;
class RutosClient;
class SignalGraph;

// Speed test run *by the router* (/api/speedtest): server choice, live download / upload
// speed, WAN / ISP facts, and the results of this session.
class SpeedTestView : public QWidget
{
    Q_OBJECT
public:
    enum Phase { Idle, Connecting, Download, Upload, Done, Failed };

    explicit SpeedTestView(RutosClient *client, QWidget *parent = nullptr);

    void loadServers();
    // `url` empty = the server picked in the list (or the router's nearest one).
    void start(const QString &url = {});
    bool isRunning() const;
    int serverCount() const;
    QString selectedServerUrl() const;
    double downloadBps() const { return m_down; } // bit/s
    double uploadBps() const { return m_up; }
    int resultCount() const;

    // State string from the router (values aren't documented) -> phase.
    static Phase phaseOf(const QString &state, double downloaded, double uploaded, bool wasRunning);
    // Nearest server: "preferred" first, then the smallest "distance".
    static int pickServer(const QJsonArray &servers);

signals:
    void serversLoaded(int count);
    void finished(bool ok, double downBps, double upBps);

protected:
    void showEvent(QShowEvent *e) override;

private:
    void poll();
    void setPhase(Phase p, const QString &text = {});
    void addResult();

    RutosClient *m_client;
    bool m_loaded = false;
    QComboBox *m_server = nullptr;
    QPushButton *m_startBtn = nullptr;
    QLabel *m_status = nullptr;
    QLabel *m_wan = nullptr;
    MetricCard *m_downCard = nullptr;
    MetricCard *m_upCard = nullptr;
    SignalGraph *m_graph = nullptr;
    QTableWidget *m_results = nullptr;
    QTimer *m_poll = nullptr;
    Phase m_phase = Idle;
    bool m_sawRunning = false;
    qint64 m_startedMs = 0;
    double m_down = 0, m_up = 0;
    QString m_serverName;
};
