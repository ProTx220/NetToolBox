#pragma once

#include "core/Format.h"

#include <QHash>
#include <QJsonValue>
#include <QStringList>
#include <QWidget>

class EmptyState;
class QFrame;
class QStackedWidget;
struct ApiResult;
class QLabel;
class QLineEdit;
class QSortFilterProxyModel;
class QSpinBox;
class QStandardItem;
class QStandardItemModel;
class QTableView;
class QTimer;
class QToolButton;
class RutosClient;

// Generic live table for any RutOS endpoint.
//  - array of objects        -> one row per object, columns = union of keys
//  - object of objects       -> one row per member, first column = member name
//  - plain object            -> Property / Value
// Values are formatted by key (bytes, durations, booleans, states), so it works with
// unknown response shapes on every firmware.
class JsonTableView : public QWidget
{
    Q_OBJECT
public:
    // `endpoint` may be empty: then the view only shows what setData() gets.
    JsonTableView(RutosClient *client, const QString &endpoint, QWidget *parent = nullptr);

    void setData(const QJsonValue &data);
    void setAutoRefresh(int seconds); // 0 = off
    // Embedded = no outer margins / card, search only (inside another card).
    void setEmbedded(bool embedded);
    // Always show objects as flat "Property / Value" rows (nested device info, ...).
    void setPropertyMode(bool on) { m_propertyMode = on; }
    // The filter field, so a host card can place it in its own header.
    QLineEdit *filterEdit() const { return m_find; }
    // Where hidden columns are remembered (default: the endpoint path).
    void setSettingsKey(const QString &key);
    // Keys shown first and, until the user picks columns, the only ones shown (the rest of a
    // big status answer stays one click away in the header menu).
    void setPreferredColumns(const QStringList &keys) { m_preferred = keys; }
    QTableView *tableView() const { return m_view; }

public slots:
    void refresh();

    // Key of the row under the cursor (id / name / device ...), empty if none.
    QString currentRowKey() const;

signals:
    void dataLoaded(const QJsonValue &data);
    // Byte counters (rx_bytes, tx_bytes ...) turned into bit/s, per row, after each refresh.
    // Keys of `rates` are the counter column names; NaN when not yet known.
    void rowRates(const QString &rowKey, const QHash<QString, double> &rates);
    void currentRowChanged(const QString &rowKey);
    // "Ping <address>" / "Traceroute <address>" from the row menu (rows that hold an IP address).
    void toolRequested(const QString &tool, const QString &host);

private:
    using Row = QList<Format::Cell>;
    void apply(const QStringList &cols, const QList<Row> &rows);
    void addRateColumns(QStringList &cols, QList<Row> &rows);
    int keyColumn(const QStringList &cols) const;
    void setCell(QStandardItem *item, const Format::Cell &cell);
    void showError(const ApiResult &r);
    void updateEmptyState();
    void showRowMenu(const QPoint &pos);
    QString rowAddress(int viewRow) const;

    RutosClient *m_client;
    QString m_endpoint;
    QStringList m_preferred;
    bool m_inFlight = false;

    QWidget *m_toolbar = nullptr;
    QLabel *m_title = nullptr;
    QToolButton *m_refreshBtn = nullptr;
    QToolButton *m_live = nullptr;
    QSpinBox *m_interval = nullptr;
    QLineEdit *m_find = nullptr;
    QLabel *m_info = nullptr;
    QLabel *m_error = nullptr;
    QFrame *m_card = nullptr;
    QTableView *m_view = nullptr;
    QStackedWidget *m_stack = nullptr;
    EmptyState *m_empty = nullptr;
    bool m_loaded = false;
    bool m_propertyMode = false;
    QStandardItemModel *m_model = nullptr;
    QSortFilterProxyModel *m_proxy = nullptr;
    QTimer *m_timer = nullptr;
    QStringList m_cols;
    int m_keyCol = -1;
    QString m_settingsKey;

    struct Counter {
        double value;
        qint64 ms;
    };
    QHash<QString, Counter> m_counters; // "rowKey|column" -> last sample
};
