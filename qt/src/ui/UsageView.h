#pragma once

#include <QJsonValue>
#include <QList>
#include <QString>
#include <QWidget>

class EmptyState;
class QComboBox;
class QLabel;
class QStackedWidget;
class QStandardItemModel;
class QTabBar;
class QTableView;
class RutosClient;
class UsageChart;
struct ApiResult;

// Mobile data usage (WebUI: Network > Mobile > Mobile, "Data usage"):
// day / week / month / total, all modems or one modem / SIM, as stacked RX / TX bars + table.
//   GET /api/data_usage/{day|week|month|total}/status
//   GET /api/data_usage/{interval}/modem/{modem}/status
//   GET /api/data_usage/{interval}/modem/{modem}/sim/{sim}/status
// Each entry: [timestamp, received bytes, sent bytes].
class UsageView : public QWidget
{
    Q_OBJECT
public:
    struct Entry {
        qint64 time = 0; // seconds since epoch
        double rx = 0;
        double tx = 0;
    };
    // [[t, rx, tx], ...] (timestamps in s or ms) -> entries sorted by time.
    static QList<Entry> parse(const QJsonValue &data);

    explicit UsageView(RutosClient *client, QWidget *parent = nullptr);

    void setInterval(const QString &interval); // day | week | month | total
    QString endpoint() const;
    QList<Entry> entries() const { return m_entries; }
    double totalRx() const;
    double totalTx() const;

public slots:
    void refresh();

signals:
    void loaded(int entries);

private:
    void onData(const ApiResult &r, int generation);
    void loadSources();
    QString label(qint64 time) const;

    RutosClient *m_client;
    QString m_interval = QStringLiteral("day");
    QList<Entry> m_entries;
    int m_generation = 0;

    QTabBar *m_tabs = nullptr;
    QComboBox *m_source = nullptr;
    QLabel *m_rxChip = nullptr;
    QLabel *m_txChip = nullptr;
    QLabel *m_totalChip = nullptr;
    QLabel *m_info = nullptr;
    QStackedWidget *m_stack = nullptr;
    EmptyState *m_empty = nullptr;
    UsageChart *m_chart = nullptr;
    QTableView *m_table = nullptr;
    QStandardItemModel *m_model = nullptr;
};

// Stacked bar chart: received (bottom) + sent (top) per entry, hover shows the values.
class UsageChart : public QWidget
{
    Q_OBJECT
public:
    explicit UsageChart(QWidget *parent = nullptr);
    void setData(const QList<UsageView::Entry> &entries, const QStringList &labels);
    QSize sizeHint() const override { return {640, 240}; }
    QSize minimumSizeHint() const override { return {240, 160}; }

protected:
    void paintEvent(QPaintEvent *) override;
    void mouseMoveEvent(QMouseEvent *e) override;
    void leaveEvent(QEvent *) override;

private:
    QRectF plotRect() const;
    int barAt(const QPointF &pos) const;

    QList<UsageView::Entry> m_entries;
    QStringList m_labels;
    int m_hover = -1;
};
