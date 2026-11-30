#pragma once

#include <QImage>
#include <QJsonObject>
#include <QVector>
#include <QWidget>

class EmptyState;
class MetricCard;
class QLabel;
class QPushButton;
class QStackedWidget;
class QTableWidget;
class QTimer;
class RutosClient;
class SignalGraph;

// Sky obstruction grid of the dish (rows x cols, -1 = no data, 0..1 = clear).
class ObstructionMap : public QWidget
{
    Q_OBJECT
public:
    explicit ObstructionMap(QWidget *parent = nullptr);
    void setMap(int rows, int cols, const QVector<float> &snr);
    int rows() const { return m_rows; }
    int cols() const { return m_cols; }
    // 0 = blocked (red) .. 1 = clear (green); < 0 = no data (invalid colour).
    static QColor colorFor(double snr);
    QSize sizeHint() const override { return {240, 240}; }

protected:
    void paintEvent(QPaintEvent *) override;

private:
    int m_rows = 0;
    int m_cols = 0;
    QImage m_image;
};

// Starlink dish telemetry from the router's "starlink-telemetry" extension
// (rut260-sdk/packages/starlink-telemetry + vuci-app-starlink-api):
//   GET  /api/starlink/status | history | obstruction_map | events
//   POST /api/starlink/actions/{reboot,stow,unstow}
//   GET|PUT /api/starlink_c/config/main
class StarlinkView : public QWidget
{
    Q_OBJECT
public:
    explicit StarlinkView(RutosClient *client, QWidget *parent = nullptr);

    // Endpoint that exists only when the extension is installed (cheap: no dish call).
    static QString detectEndpoint();
    // "Connected", or a readable outage cause ("Obstructed", "No satellites", ...).
    static QString stateText(const QJsonObject &status);
    static QString alertText(const QString &alert);

    void refresh();
    // Runs reboot / stow / unstow. `confirm` = ask the user first.
    void runAction(const QString &action, bool confirm = true);

    // For tests
    bool hasStatus() const { return !m_status.isEmpty(); }
    QJsonObject status() const { return m_status; }
    QString stateLabel() const;
    int eventCount() const;
    int historySamples() const { return m_historySamples; }
    const ObstructionMap *map() const { return m_map; }

signals:
    void statusLoaded(bool ok);
    void historyLoaded(bool ok);
    void mapLoaded(bool ok);
    void eventsLoaded(int count);
    void actionFinished(const QString &action, bool ok, const QString &message);

protected:
    void showEvent(QShowEvent *e) override;
    void hideEvent(QHideEvent *e) override;

private:
    void loadStatus();
    void loadHistory();
    void loadMap();
    void loadEvents();
    void showStatus(const QJsonObject &s);
    void openSettings();

    RutosClient *m_client;
    QJsonObject m_status;
    int m_historySamples = 0;

    QStackedWidget *m_stack = nullptr;
    EmptyState *m_empty = nullptr;
    QLabel *m_state = nullptr;
    QLabel *m_stateSub = nullptr;
    QLabel *m_alerts = nullptr;
    QLabel *m_updated = nullptr;
    MetricCard *m_latency = nullptr;
    MetricCard *m_drop = nullptr;
    MetricCard *m_down = nullptr;
    MetricCard *m_up = nullptr;
    MetricCard *m_obstructed = nullptr;
    MetricCard *m_uptime = nullptr;
    MetricCard *m_gps = nullptr;
    MetricCard *m_pointing = nullptr;
    SignalGraph *m_latencyGraph = nullptr;
    SignalGraph *m_rateGraph = nullptr;
    ObstructionMap *m_map = nullptr;
    QLabel *m_mapInfo = nullptr;
    QTableWidget *m_device = nullptr;
    QTableWidget *m_events = nullptr;
    QLabel *m_eventsHint = nullptr;
    QPushButton *m_stowBtn = nullptr;
    QTimer *m_statusTimer = nullptr;
    QTimer *m_slowTimer = nullptr;
    bool m_started = false;
    int m_slowTicks = 0;
};
