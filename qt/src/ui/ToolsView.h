#pragma once

#include <QList>
#include <QString>
#include <QWidget>

class QComboBox;
class QLabel;
class QPlainTextEdit;
class QPushButton;
class QSpinBox;
class QTabBar;
class QTimer;
class QToolButton;
class RutosClient;
class SignalGraph;
struct ApiResult;

// WinBox-style Tools: ping / traceroute / nslookup run *on the router*
// (POST /api/diagnostics/actions/{ping,traceroute,nslookup}).
// Ping can repeat every N seconds; replies are summed up (sent / received / loss / RTT) and drawn.
class ToolsView : public QWidget
{
    Q_OBJECT
public:
    enum Tool { Ping, Traceroute, Lookup };

    struct PingStats {
        int sent = -1;
        int received = -1;
        double min = -1, avg = -1, max = -1;
        QList<double> times; // ms, one per reply
    };
    static PingStats parsePing(const QString &output);
    static QString toolName(Tool tool);

    explicit ToolsView(RutosClient *client, QWidget *parent = nullptr);

    // Select the tool, fill in the host and start ("ping" / "traceroute" / "nslookup").
    void run(const QString &tool, const QString &host);
    QString output() const;
    bool isRunning() const { return m_inFlight; }

signals:
    void finished(bool ok);

private:
    void setTool(Tool tool);
    void start();
    void stop();
    void runOnce();
    void onResult(Tool tool, const QString &host, const ApiResult &r);
    void appendText(const QString &text, const QColor &color = {}, bool bold = false);
    void updateStats();
    void rememberHost(const QString &host);
    void updateButtons();

    RutosClient *m_client;
    Tool m_tool = Ping;
    bool m_inFlight = false;
    bool m_repeating = false;
    qint64 m_startedMs = 0;

    QTabBar *m_tabs = nullptr;
    QComboBox *m_host = nullptr;
    QComboBox *m_proto = nullptr;
    QToolButton *m_repeat = nullptr;
    QSpinBox *m_interval = nullptr;
    QPushButton *m_startBtn = nullptr;
    QLabel *m_status = nullptr;
    QWidget *m_statsRow = nullptr;
    QLabel *m_sentChip = nullptr;
    QLabel *m_lossChip = nullptr;
    QLabel *m_rttChip = nullptr;
    SignalGraph *m_graph = nullptr;
    QWidget *m_graphCard = nullptr;
    QPlainTextEdit *m_out = nullptr;
    QTimer *m_next = nullptr;
    QTimer *m_tick = nullptr;

    // Totals over all runs since Start.
    int m_sent = 0;
    int m_received = 0;
    double m_min = -1, m_max = -1, m_sum = 0;
    int m_runs = 0;
};
