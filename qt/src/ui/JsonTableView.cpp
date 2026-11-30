#include "JsonTableView.h"
#include "api/Endpoints.h"
#include "Icons.h"
#include "Theme.h"
#include "TableTools.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/JsonUtil.h"

#include <QFrame>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMenu>
#include <QMetaMethod>
#include <QRegularExpression>
#include <QSortFilterProxyModel>
#include <QSpinBox>
#include <QStackedWidget>
#include <QStandardItemModel>
#include <QStyle>
#include <QTableView>
#include <QTimer>
#include <QToolButton>
#include <QVBoxLayout>

#include <QDateTime>

#include <algorithm>
#include <cmath>

namespace {
constexpr int SortRole = Qt::UserRole + 1;

using Row = QList<Format::Cell>;

void rowsFromObjects(const QList<QPair<QString, QJsonObject>> &objs, bool withKey, QStringList &cols,
                     QList<Row> &rows)
{
    QList<QList<QPair<QString, QJsonValue>>> flat;
    if (withKey)
        cols << QStringLiteral("name");
    for (const auto &[key, obj] : objs) {
        QList<QPair<QString, QJsonValue>> f;
        JsonUtil::flatten(obj, QString(), f, 2);
        for (const auto &[k, v] : f)
            if (!cols.contains(k))
                cols << k;
        flat << f;
    }
    for (int i = 0; i < flat.size(); ++i) {
        Row row(cols.size());
        for (int c = 0; c < cols.size(); ++c)
            row[c] = Format::cell(cols[c], QJsonValue(QJsonValue::Null));
        if (withKey)
            row[0] = Format::cell(QStringLiteral("name"), objs[i].first);
        for (const auto &[k, v] : flat[i])
            row[cols.indexOf(k)] = Format::cell(k, v);
        rows << row;
    }
}

QColor toneColor(Format::Tone tone)
{
    const ThemeTokens &t = Theme::tokens();
    switch (tone) {
    case Format::Tone::Good:
        return t.good;
    case Format::Tone::Muted:
        return t.muted;
    case Format::Tone::Bad:
        return t.bad;
    case Format::Tone::Warn:
        return t.warn;
    case Format::Tone::Normal:
        break;
    }
    return {};
}
} // namespace

JsonTableView::JsonTableView(RutosClient *client, const QString &endpoint, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
    , m_endpoint(endpoint)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 20);
    root->setSpacing(10);

    // Toolbar: endpoint · count · live · interval · refresh · search
    m_toolbar = new QWidget(this);
    auto *bar = new QHBoxLayout(m_toolbar);
    bar->setContentsMargins(0, 0, 0, 0);
    bar->setSpacing(6);
    m_title = makeLabel(endpoint, QStringLiteral("Muted"), m_toolbar);
    m_title->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_title->setToolTip(endpoint);
    // Path and counters give way first when the window gets narrow.
    m_title->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    m_title->setMinimumWidth(40);
    m_info = makeLabel(QString(), QStringLiteral("Muted"), m_toolbar);
    m_info->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);

    m_live = new QToolButton(m_toolbar);
    m_live->setIcon(Icons::get(QStringLiteral("activity")));
    m_live->setText(tr("Live"));
    m_live->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_live->setCheckable(true);
    m_live->setToolTip(tr("Refresh automatically"));
    m_interval = new QSpinBox(m_toolbar);
    m_interval->setRange(1, 600);
    m_interval->setValue(5);
    m_interval->setSuffix(tr(" s"));
    m_interval->setFixedWidth(70);
    m_refreshBtn = new QToolButton(m_toolbar);
    m_refreshBtn->setIcon(Icons::get(QStringLiteral("refresh")));
    m_refreshBtn->setToolTip(tr("Refresh now"));
    m_find = new QLineEdit(m_toolbar);
    m_find->setPlaceholderText(tr("Filter"));
    m_find->setClearButtonEnabled(true);
    m_find->setMinimumWidth(110);
    m_find->setMaximumWidth(220);
    m_find->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);

    bar->addWidget(m_title, 3);
    bar->addWidget(m_info, 2);
    bar->addWidget(m_live);
    bar->addWidget(m_interval);
    bar->addWidget(m_refreshBtn);
    bar->addSpacing(6);
    bar->addWidget(m_find);
    root->addWidget(m_toolbar);

    m_error = makeLabel(QString(), QStringLiteral("Error"), this);
    m_error->setWordWrap(true);
    m_error->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_error->hide();
    root->addWidget(m_error);

    m_card = new QFrame(this);
    m_card->setObjectName(QStringLiteral("Card"));
    auto *cardL = new QVBoxLayout(m_card);
    cardL->setContentsMargins(1, 1, 1, 1);

    m_model = new QStandardItemModel(this);
    m_proxy = new QSortFilterProxyModel(this);
    m_proxy->setSourceModel(m_model);
    m_proxy->setFilterKeyColumn(-1);
    m_proxy->setFilterCaseSensitivity(Qt::CaseInsensitive);
    m_proxy->setSortRole(SortRole);
    m_view = new QTableView(m_card);
    m_view->setModel(m_proxy);
    m_view->setSortingEnabled(true);
    m_view->setAlternatingRowColors(true);
    m_view->setShowGrid(false);
    m_view->setWordWrap(false);
    m_view->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_view->setHorizontalScrollMode(QAbstractItemView::ScrollPerPixel);
    m_view->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
    m_view->verticalHeader()->hide();
    m_view->verticalHeader()->setDefaultSectionSize(28);
    m_view->horizontalHeader()->setStretchLastSection(true);
    m_view->horizontalHeader()->setHighlightSections(false);
    m_view->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_view->horizontalHeader()->setSortIndicator(-1, Qt::AscendingOrder);
    m_view->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(m_view, &QTableView::customContextMenuRequested, this, &JsonTableView::showRowMenu);
    TableTools::installCopyShortcut(m_view);
    m_settingsKey = endpoint;
    TableTools::installColumnChooser(m_view, m_settingsKey);
    // Big status answers: what matters first, the rest one click away in the header menu.
    if (endpoint == QLatin1String(Endpoints::Wireless))
        m_preferred = {QStringLiteral("ifname"), QStringLiteral("ssid"), QStringLiteral("up"), QStringLiteral("mode"),
                       QStringLiteral("band"), QStringLiteral("encryption"), QStringLiteral("num_assoc"),
                       QStringLiteral("frequency"), QStringLiteral("signal"), QStringLiteral("txpower")};
    m_empty = new EmptyState(m_card);
    m_empty->set(QStringLiteral("refresh"), tr("Loading…"), QString());
    m_stack = new QStackedWidget(m_card);
    m_stack->addWidget(m_view);
    m_stack->addWidget(m_empty);
    m_stack->setCurrentWidget(endpoint.isEmpty() ? static_cast<QWidget *>(m_view) : m_empty);
    cardL->addWidget(m_stack);
    root->addWidget(m_card, 1);

    m_timer = new QTimer(this);
    connect(m_timer, &QTimer::timeout, this, &JsonTableView::refresh);
    connect(m_refreshBtn, &QToolButton::clicked, this, &JsonTableView::refresh);
    connect(m_live, &QToolButton::toggled, this, [this](bool on) {
        m_interval->setEnabled(on);
        if (on)
            m_timer->start(m_interval->value() * 1000);
        else
            m_timer->stop();
    });
    connect(m_interval, &QSpinBox::valueChanged, this, [this](int s) {
        if (m_timer->isActive())
            m_timer->start(s * 1000);
    });
    connect(m_find, &QLineEdit::textChanged, m_proxy, &QSortFilterProxyModel::setFilterFixedString);
    connect(m_view->selectionModel(), &QItemSelectionModel::currentRowChanged, this,
            [this] { emit currentRowChanged(currentRowKey()); });
    m_interval->setEnabled(false);

    if (m_endpoint.isEmpty()) {
        m_title->hide();
        m_live->hide();
        m_interval->hide();
        m_refreshBtn->hide();
    } else {
        QTimer::singleShot(0, this, &JsonTableView::refresh);
    }
}

void JsonTableView::setEmbedded(bool embedded)
{
    layout()->setContentsMargins(embedded ? QMargins() : QMargins(20, 16, 20, 20));
    m_card->setObjectName(embedded ? QStringLiteral("Plain") : QStringLiteral("Card"));
    m_card->style()->unpolish(m_card);
    m_card->style()->polish(m_card);
    m_card->layout()->setContentsMargins(embedded ? QMargins() : QMargins(1, 1, 1, 1));
    // Embedded views without an endpoint have only the filter in the toolbar:
    // the host decides where (or whether) to show it.
    if (m_endpoint.isEmpty())
        m_toolbar->setVisible(!embedded);
}

void JsonTableView::setSettingsKey(const QString &key)
{
    m_settingsKey = key;
    TableTools::installColumnChooser(m_view, key);
}

QString JsonTableView::rowAddress(int viewRow) const
{
    // First cell of the row that is an IPv4 address (lease, neighbour, interface address ...).
    static const QRegularExpression ip(QStringLiteral(R"(^(\d{1,3}(?:\.\d{1,3}){3})(?:/\d+)?$)"));
    for (int c = 0; c < m_proxy->columnCount(); ++c) {
        const auto m = ip.match(m_proxy->index(viewRow, c).data().toString().trimmed());
        if (m.hasMatch() && m.captured(1) != QLatin1String("0.0.0.0"))
            return m.captured(1);
    }
    return {};
}

void JsonTableView::showRowMenu(const QPoint &pos)
{
    QMenu menu(this);
    const QModelIndex idx = m_view->indexAt(pos);
    if (idx.isValid()) {
        const QString host = rowAddress(idx.row());
        if (!host.isEmpty() && isSignalConnected(QMetaMethod::fromSignal(&JsonTableView::toolRequested))) {
            menu.addAction(Icons::get(QStringLiteral("activity")), tr("Ping %1").arg(host), this,
                           [this, host] { emit toolRequested(QStringLiteral("ping"), host); });
            menu.addAction(Icons::get(QStringLiteral("radar")), tr("Traceroute %1").arg(host), this,
                           [this, host] { emit toolRequested(QStringLiteral("traceroute"), host); });
            menu.addSeparator();
        }
    }
    QString name = m_endpoint.section(u'/', 2, -1);
    name.replace(u'/', u'_');
    TableTools::addCopyActions(&menu, m_view, pos, name.isEmpty() ? QStringLiteral("table") : name);
    menu.exec(m_view->viewport()->mapToGlobal(pos));
}

void JsonTableView::setAutoRefresh(int seconds)
{
    if (seconds > 0)
        m_interval->setValue(seconds);
    m_live->setChecked(seconds > 0);
}

void JsonTableView::refresh()
{
    if (m_endpoint.isEmpty() || !m_client || m_inFlight)
        return;
    m_inFlight = true;
    m_client->get(m_endpoint, this, [this](const ApiResult &r) {
        m_inFlight = false;
        if (!r.ok) {
            showError(r);
            return;
        }
        m_error->hide();
        m_loaded = true;
        setData(r.data);
        m_info->setText(tr("·  %1 rows  ·  %2 ms").arg(m_model->rowCount()).arg(r.elapsedMs));
        emit dataLoaded(r.data);
    });
}

void JsonTableView::showError(const ApiResult &r)
{
    const ThemeTokens &t = Theme::tokens();
    if (m_loaded && m_model->rowCount() > 0) {
        // Keep the last good data on screen; just flag the failed refresh.
        m_error->setText(tr("Refresh failed: %1").arg(r.error));
        m_error->show();
        return;
    }
    m_info->clear();
    if (r.errorCode == 122 || r.httpStatus == 404) {
        m_empty->set(QStringLiteral("info"), tr("Not available on this router"),
                     tr("This firmware has no %1 endpoint. The model may lack the feature, or the path "
                        "differs: check it in the API Explorer.")
                         .arg(m_endpoint),
                     t.warn);
        m_live->setChecked(false); // no point polling an endpoint that does not exist
    } else {
        m_empty->set(QStringLiteral("x"), tr("Request failed"), QStringLiteral("%1\n%2").arg(m_endpoint, r.error), t.bad);
    }
    m_stack->setCurrentWidget(m_empty);
}

void JsonTableView::updateEmptyState()
{
    if (m_model->rowCount() > 0) {
        m_stack->setCurrentWidget(m_view);
        return;
    }
    m_empty->set(QStringLiteral("list"), tr("No entries"),
                 m_endpoint.isEmpty() ? QString() : tr("%1 returned an empty list.").arg(m_endpoint));
    m_stack->setCurrentWidget(m_empty);
}

void JsonTableView::setData(const QJsonValue &data)
{
    QStringList cols;
    QList<Row> rows;

    if (data.isArray()) {
        const QJsonArray arr = data.toArray();
        const bool objects = !arr.isEmpty()
                             && std::all_of(arr.begin(), arr.end(),
                                            [](const QJsonValue &v) { return v.isObject(); });
        if (objects) {
            QList<QPair<QString, QJsonObject>> objs;
            for (const QJsonValue &v : arr)
                objs.append({QString(), v.toObject()});
            rowsFromObjects(objs, false, cols, rows);
            addRateColumns(cols, rows);
        } else {
            cols << QStringLiteral("value");
            for (const QJsonValue &v : arr)
                rows << Row{Format::cell(QStringLiteral("value"), v)};
        }
    } else if (data.isObject()) {
        const QJsonObject obj = data.toObject();
        const bool mapOfObjects = !m_propertyMode && obj.size() > 1
                                  && std::all_of(obj.begin(), obj.end(),
                                                 [](const QJsonValue &v) { return v.isObject(); });
        if (mapOfObjects) {
            QList<QPair<QString, QJsonObject>> objs;
            for (auto it = obj.begin(); it != obj.end(); ++it)
                objs.append({it.key(), it.value().toObject()});
            rowsFromObjects(objs, true, cols, rows);
            addRateColumns(cols, rows);
        } else {
            cols << QStringLiteral("property") << QStringLiteral("value");
            QList<QPair<QString, QJsonValue>> flat;
            JsonUtil::flatten(obj, QString(), flat, m_propertyMode ? 6 : 4);
            for (const auto &[k, v] : flat) {
                Format::Cell key;
                key.text = Format::humanizeKey(k);
                key.sort = k;
                key.tone = Format::Tone::Muted;
                Format::Cell val = Format::cell(k, v);
                val.align = Qt::AlignLeft | Qt::AlignVCenter;
                rows << Row{key, val};
            }
        }
    } else if (!data.isUndefined() && !data.isNull()) {
        cols << QStringLiteral("value");
        rows << Row{Format::cell(QStringLiteral("value"), data)};
    }
    apply(cols, rows);
    updateEmptyState();
}

int JsonTableView::keyColumn(const QStringList &cols) const
{
    static const QStringList preferred{"id", "name", "ifname", "interface", "device", "hostname", "ipaddr", "macaddr"};
    for (const QString &p : preferred)
        for (int c = 0; c < cols.size(); ++c)
            if (cols[c].compare(p, Qt::CaseInsensitive) == 0)
                return c;
    return 0;
}

QString JsonTableView::currentRowKey() const
{
    const QModelIndex idx = m_view->currentIndex();
    if (!idx.isValid() || m_keyCol < 0)
        return {};
    const QModelIndex src = m_proxy->mapToSource(idx);
    const QStandardItem *it = m_model->item(src.row(), m_keyCol);
    return it ? it->text() : QString();
}

void JsonTableView::addRateColumns(QStringList &cols, QList<Row> &rows)
{
    // Only live views can turn byte counters into rates.
    if (m_endpoint.isEmpty() || rows.isEmpty())
        return;
    QList<int> counters;
    for (int c = 0; c < cols.size(); ++c)
        if (cols[c].section(u'.', -1).toLower().contains(QLatin1String("bytes")))
            counters << c;
    if (counters.isEmpty())
        return;

    const int keyCol = keyColumn(cols);
    const qint64 now = QDateTime::currentMSecsSinceEpoch();
    QStringList keys;
    QList<QHash<QString, double>> rates(rows.size());
    for (int r = 0; r < rows.size(); ++r) {
        keys << rows[r][keyCol].text;
        for (int c : std::as_const(counters)) {
            const QVariant &sort = rows[r][c].sort;
            double rate = std::nan("");            if (sort.typeId() == QMetaType::Double) {
                const double v = sort.toDouble();
                const QString ck = keys[r] + u'|' + cols[c];
                const auto prev = m_counters.constFind(ck);
                // A counter that went down was reset (reboot, interface restart): skip one sample.
                if (prev != m_counters.constEnd() && now > prev->ms && v >= prev->value)
                    rate = (v - prev->value) * 8.0 * 1000.0 / double(now - prev->ms);
                m_counters.insert(ck, {v, now});
            }
            rates[r].insert(cols[c], rate);
        }
    }

    // Insert "<x>_rate" right after each "<x>_bytes" column (back to front keeps indexes valid).
    for (qsizetype i = counters.size() - 1; i >= 0; --i) {
        const int c = counters[i];
        const QString counterKey = cols[c];
        QString rateKey = counterKey;
        rateKey.replace(QLatin1String("bytes"), QLatin1String("rate"), Qt::CaseInsensitive);
        cols.insert(c + 1, rateKey);
        for (int r = 0; r < rows.size(); ++r) {
            const double rate = rates[r].value(counterKey);
            Format::Cell cell;
            cell.text = std::isnan(rate) ? QStringLiteral("—") : Format::bitrate(rate);
            cell.sort = std::isnan(rate) ? -1.0 : rate;
            cell.align = Qt::AlignRight | Qt::AlignVCenter;
            cell.tone = (std::isnan(rate) || rate == 0) ? Format::Tone::Muted : Format::Tone::Normal;
            rows[r].insert(c + 1, cell);
        }
    }

    for (int r = 0; r < rows.size(); ++r)
        emit rowRates(keys[r], rates[r]);
}

void JsonTableView::setCell(QStandardItem *item, const Format::Cell &cell)
{
    if (item->text() != cell.text)
        item->setText(cell.text);
    item->setData(cell.sort, SortRole);
    item->setData(cell.align.toInt(), Qt::TextAlignmentRole);
    const QColor c = toneColor(cell.tone);
    item->setData(c.isValid() ? QVariant(c) : QVariant(), Qt::ForegroundRole);
}

void JsonTableView::apply(const QStringList &cols, const QList<Row> &rows)
{
    // Same shape -> update cells in place (keeps selection, scroll and sorting).
    if (cols == m_cols && rows.size() == m_model->rowCount()) {
        for (int r = 0; r < rows.size(); ++r)
            for (int c = 0; c < cols.size(); ++c)
                setCell(m_model->item(r, c), rows[r][c]);
        return;
    }

    const bool shapeChanged = cols != m_cols;
    m_cols = cols;
    m_keyCol = keyColumn(cols);
    m_model->removeRows(0, m_model->rowCount());
    m_model->setColumnCount(cols.size());
    QStringList headers;
    for (const QString &c : cols)
        headers << Format::humanizeKey(c);
    m_model->setHorizontalHeaderLabels(headers);
    for (const Row &row : rows) {
        QList<QStandardItem *> items;
        for (const Format::Cell &cell : row) {
            auto *it = new QStandardItem;
            setCell(it, cell);
            items << it;
        }
        m_model->appendRow(items);
    }
    if (shapeChanged) {
        m_view->resizeColumnsToContents();
        for (int c = 0; c < cols.size(); ++c)
            m_view->setColumnWidth(c, std::clamp(m_view->columnWidth(c) + 16, 70, 380));
        if (!m_preferred.isEmpty()) {
            QHeaderView *h = m_view->horizontalHeader();
            QStringList visible;
            int pos = 0;
            for (const QString &key : std::as_const(m_preferred)) {
                const int c = int(cols.indexOf(key));
                if (c < 0)
                    continue;
                visible << headers.at(c);
                h->moveSection(h->visualIndex(c), pos++);
            }
            if (!visible.isEmpty()) {
                TableTools::setDefaultVisibleColumns(m_settingsKey, visible);
                TableTools::applyHiddenColumns(m_view, m_settingsKey);
            }
        }
    }
}
