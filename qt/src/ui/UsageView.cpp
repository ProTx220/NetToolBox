#include "UsageView.h"
#include "Icons.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "api/RutosClient.h"
#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QComboBox>
#include <QDateTime>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QMenu>
#include <QMouseEvent>
#include <QPainter>
#include <QPainterPath>
#include <QSplitter>
#include <QStackedWidget>
#include <QStandardItemModel>
#include <QTabBar>
#include <QTableView>
#include <QTimer>
#include <QToolButton>
#include <QToolTip>
#include <QVBoxLayout>

#include <algorithm>
#include <cmath>

namespace {
constexpr int SortRole = Qt::UserRole + 1;

// 1, 2, 2.5, 5 × 10^n step (in the KB / MB / GB unit Format::bytes shows) so that ~4 grid lines
// cover `top` and the scale reads "5 MB, 10 MB, 15 MB" rather than "9.54 MB".
double niceStep(double top)
{
    if (top <= 0)
        return 1;
    double unit = 1;
    while (top / unit >= 1024)
        unit *= 1024;
    const double raw = top / unit / 4.0;
    const double mag = std::pow(10.0, std::floor(std::log10(raw)));
    for (double m : {1.0, 2.0, 2.5, 5.0, 10.0})
        if (raw <= m * mag)
            return m * mag * unit;
    return 10 * mag * unit;
}

} // namespace

// ---------------------------------------------------------------------------
// UsageChart
// ---------------------------------------------------------------------------

UsageChart::UsageChart(QWidget *parent)
    : QWidget(parent)
{
    setMouseTracking(true);
    setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
}

void UsageChart::setData(const QList<UsageView::Entry> &entries, const QStringList &labels)
{
    m_entries = entries;
    m_labels = labels;
    m_hover = -1;
    update();
}

QRectF UsageChart::plotRect() const
{
    return QRectF(rect()).adjusted(8, 26, -74, -24);
}

int UsageChart::barAt(const QPointF &pos) const
{
    const QRectF plot = plotRect();
    if (m_entries.isEmpty() || !plot.adjusted(0, -20, 0, 20).contains(pos))
        return -1;
    const double slot = plot.width() / m_entries.size();
    return qBound(0, int((pos.x() - plot.left()) / slot), int(m_entries.size()) - 1);
}

void UsageChart::mouseMoveEvent(QMouseEvent *e)
{
    const int bar = barAt(e->position());
    if (bar != m_hover) {
        m_hover = bar;
        update();
    }
    if (bar >= 0) {
        const auto &en = m_entries[bar];
        QToolTip::showText(e->globalPosition().toPoint(),
                           tr("<b>%1</b><br>Received: %2<br>Sent: %3<br>Total: %4")
                               .arg(m_labels.value(bar), Format::bytes(en.rx), Format::bytes(en.tx),
                                    Format::bytes(en.rx + en.tx)),
                           this);
    } else {
        QToolTip::hideText();
    }
}

void UsageChart::leaveEvent(QEvent *)
{
    m_hover = -1;
    update();
}

void UsageChart::paintEvent(QPaintEvent *)
{
    const ThemeTokens &t = Theme::tokens();
    QPainter p(this);
    p.setRenderHint(QPainter::Antialiasing);
    const QRectF plot = plotRect();
    QFont small = font();
    small.setPointSizeF(small.pointSizeF() - 1);
    p.setFont(small);
    const QFontMetrics fm(small);

    // Legend
    auto legend = [&](double x, const QColor &c, const QString &text) {
        p.setPen(Qt::NoPen);
        p.setBrush(c);
        p.drawRoundedRect(QRectF(x, 8, 10, 10), 2, 2);
        p.setPen(t.muted);
        p.drawText(QPointF(x + 15, 17), text);
        return x + 15 + fm.horizontalAdvance(text) + 16;
    };
    double lx = legend(plot.left(), t.chart1, tr("Received"));
    legend(lx, t.chart2, tr("Sent"));

    double top = 0;
    for (const auto &e : m_entries)
        top = std::max(top, e.rx + e.tx);
    const double step = niceStep(top);
    top = std::max(step, std::ceil(top / step) * step);

    // Grid + scale
    p.setBrush(Qt::NoBrush);
    for (double v = 0; v <= top + step / 2; v += step) {
        const double y = plot.bottom() - v / top * plot.height();
        QColor grid = t.border;
        if (v > 0)
            grid.setAlpha(110);
        p.setPen(QPen(grid, 1, v > 0 ? Qt::DashLine : Qt::SolidLine));
        p.drawLine(QPointF(plot.left(), y), QPointF(plot.right(), y));
        p.setPen(t.muted);
        p.drawText(QRectF(plot.right() + 6, y - 8, 70, 16), Qt::AlignLeft | Qt::AlignVCenter, Format::bytes(v));
    }

    if (m_entries.isEmpty())
        return;
    const double slot = plot.width() / m_entries.size();
    const double barW = std::max(2.0, std::min(slot * 0.68, 48.0));
    // Label every n-th bar so that they do not overlap.
    int widest = 1;
    for (const QString &l : std::as_const(m_labels))
        widest = std::max(widest, fm.horizontalAdvance(l) + 10);
    const int every = std::max(1, int(std::ceil(widest / slot)));

    for (int i = 0; i < m_entries.size(); ++i) {
        const auto &e = m_entries[i];
        const double cx = plot.left() + slot * (i + 0.5);
        const double hRx = e.rx / top * plot.height();
        const double hTx = e.tx / top * plot.height();
        QColor rx = t.chart1, tx = t.chart2;
        if (m_hover >= 0 && m_hover != i) {
            rx.setAlpha(120);
            tx.setAlpha(120);
        }
        const QRectF rxRect(cx - barW / 2, plot.bottom() - hRx, barW, hRx);
        const QRectF txRect(cx - barW / 2, plot.bottom() - hRx - hTx, barW, hTx);
        p.setPen(Qt::NoPen);
        p.setBrush(rx);
        p.drawRect(rxRect);
        p.setBrush(tx);
        if (hTx > 0) {
            // Rounded top on the stack.
            QPainterPath path;
            const double r = std::min({3.0, barW / 2, hTx});
            path.addRoundedRect(txRect, r, r);
            path.addRect(txRect.adjusted(0, r, 0, 0));
            p.drawPath(path.simplified());
        }
        if (i % every == 0 || i == m_hover) {
            p.setPen(i == m_hover ? t.text : t.muted);
            p.drawText(QRectF(cx - slot * every / 2 - 20, plot.bottom() + 4, slot * every + 40, 18),
                       Qt::AlignHCenter | Qt::AlignTop, m_labels.value(i));
        }
    }
}

// ---------------------------------------------------------------------------
// UsageView
// ---------------------------------------------------------------------------

QList<UsageView::Entry> UsageView::parse(const QJsonValue &data)
{
    QList<Entry> out;
    for (const QJsonValue &v : data.toArray()) {
        Entry e;
        if (v.isArray()) {
            const QJsonArray a = v.toArray();
            if (a.size() < 3)
                continue;
            e.time = qint64(JsonUtil::number(a.at(0)));
            e.rx = JsonUtil::number(a.at(1));
            e.tx = JsonUtil::number(a.at(2));
        } else if (v.isObject()) { // tolerate {time|timestamp, rx|received, tx|sent}
            const QJsonObject o = v.toObject();
            e.time = qint64(JsonUtil::number(JsonUtil::firstOf(o, {QStringLiteral("time"), QStringLiteral("timestamp"), QStringLiteral("date")})));
            e.rx = JsonUtil::number(JsonUtil::firstOf(o, {QStringLiteral("rx"), QStringLiteral("received"), QStringLiteral("rx_bytes")}));
            e.tx = JsonUtil::number(JsonUtil::firstOf(o, {QStringLiteral("tx"), QStringLiteral("sent"), QStringLiteral("tx_bytes")}));
        } else {
            continue;
        }
        if (e.time > 100000000000LL) // milliseconds
            e.time /= 1000;
        if (std::isnan(e.rx))
            e.rx = 0;
        if (std::isnan(e.tx))
            e.tx = 0;
        out << e;
    }
    std::stable_sort(out.begin(), out.end(), [](const Entry &a, const Entry &b) { return a.time < b.time; });
    return out;
}

UsageView::UsageView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 20);
    root->setSpacing(10);

    auto *bar = new QHBoxLayout;
    bar->setSpacing(6);
    auto *seg = new QFrame(this);
    seg->setObjectName(QStringLiteral("SegmentedFrame"));
    auto *segL = new QHBoxLayout(seg);
    segL->setContentsMargins(0, 0, 0, 0);
    m_tabs = new QTabBar(seg);
    m_tabs->setObjectName(QStringLiteral("Segmented"));
    m_tabs->setDrawBase(false);
    m_tabs->setExpanding(false);
    const QList<QPair<QString, QString>> intervals{{QStringLiteral("day"), tr("Day")},
                                                   {QStringLiteral("week"), tr("Week")},
                                                   {QStringLiteral("month"), tr("Month")},
                                                   {QStringLiteral("total"), tr("Total")}};
    for (const auto &[key, title] : intervals)
        m_tabs->setTabData(m_tabs->addTab(title), key);
    segL->addWidget(m_tabs);
    m_source = new QComboBox(this);
    m_source->addItem(Icons::get(QStringLiteral("signal")), tr("All modems"), QString());
    m_source->setMinimumWidth(180);
    auto *reloadBtn = new QToolButton(this);
    reloadBtn->setIcon(Icons::get(QStringLiteral("refresh")));
    reloadBtn->setToolTip(tr("Reload (F5)"));
    reloadBtn->setShortcut(QKeySequence::Refresh);
    bar->addWidget(seg);
    bar->addSpacing(8);
    bar->addWidget(m_source);
    bar->addStretch();
    bar->addWidget(reloadBtn);
    root->addLayout(bar);

    auto *chips = new QHBoxLayout;
    chips->setSpacing(8);
    m_rxChip = makeChip(QString(), t.chart1, this);
    m_txChip = makeChip(QString(), t.chart2, this);
    m_totalChip = makeChip(QString(), {}, this);
    m_info = makeLabel(QString(), QStringLiteral("Muted"), this);
    chips->addWidget(m_rxChip);
    chips->addWidget(m_txChip);
    chips->addWidget(m_totalChip);
    chips->addStretch();
    chips->addWidget(m_info);
    root->addLayout(chips);

    auto *split = new QSplitter(Qt::Vertical, this);
    split->setChildrenCollapsible(false);
    auto *chartCard = new Card(QString(), QString(), split);
    m_chart = new UsageChart(chartCard);
    m_empty = new EmptyState(chartCard);
    m_empty->set(QStringLiteral("refresh"), tr("Loading…"), QString());
    m_stack = new QStackedWidget(chartCard);
    m_stack->addWidget(m_chart);
    m_stack->addWidget(m_empty);
    m_stack->setCurrentWidget(m_empty);
    chartCard->body()->addWidget(m_stack);

    auto *tableCard = new QFrame(split);
    tableCard->setObjectName(QStringLiteral("Card"));
    auto *tl = new QVBoxLayout(tableCard);
    tl->setContentsMargins(1, 1, 1, 1);
    m_model = new QStandardItemModel(0, 4, this);
    m_model->setHorizontalHeaderLabels({tr("Time"), tr("Received"), tr("Sent"), tr("Total")});
    m_model->setSortRole(SortRole);
    m_table = new QTableView(tableCard);
    m_table->setModel(m_model);
    m_table->setSortingEnabled(true);
    m_table->setAlternatingRowColors(true);
    m_table->setShowGrid(false);
    m_table->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_table->setSelectionMode(QAbstractItemView::ExtendedSelection);
    m_table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_table->verticalHeader()->hide();
    m_table->verticalHeader()->setDefaultSectionSize(26);
    m_table->horizontalHeader()->setStretchLastSection(true);
    m_table->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_table->setColumnWidth(0, 170);
    m_table->setColumnWidth(1, 130);
    m_table->setColumnWidth(2, 130);
    m_table->setContextMenuPolicy(Qt::CustomContextMenu);
    TableTools::installCopyShortcut(m_table);
    connect(m_table, &QTableView::customContextMenuRequested, this, [this](const QPoint &pos) {
        QMenu menu(this);
        TableTools::addCopyActions(&menu, m_table, pos, QStringLiteral("data_usage_") + m_interval);
        menu.exec(m_table->viewport()->mapToGlobal(pos));
    });
    tl->addWidget(m_table);
    split->addWidget(chartCard);
    split->addWidget(tableCard);
    split->setStretchFactor(0, 3);
    split->setStretchFactor(1, 2);
    root->addWidget(split, 1);

    connect(m_tabs, &QTabBar::currentChanged, this, [this](int i) {
        m_interval = m_tabs->tabData(i).toString();
        refresh();
    });
    connect(m_source, &QComboBox::currentIndexChanged, this, &UsageView::refresh);
    connect(reloadBtn, &QToolButton::clicked, this, &UsageView::refresh);

    loadSources();
    QTimer::singleShot(0, this, &UsageView::refresh);
}

void UsageView::loadSources()
{
    // Per modem and per SIM slot, from the modem list.
    m_client->get(QString::fromLatin1(Endpoints::Modems), this, [this](const ApiResult &r) {
        if (!r.ok)
            return;
        const QJsonArray arr = r.data.toArray();
        const QSignalBlocker b(m_source);
        for (const QJsonValue &v : arr) {
            const QJsonObject m = v.toObject();
            const QString id = JsonUtil::text(m.value(QStringLiteral("id")));
            if (id.isEmpty())
                continue;
            QString name = JsonUtil::text(m.value(QStringLiteral("name")));
            if (name.isEmpty())
                name = tr("Modem %1").arg(id);
            m_source->addItem(Icons::get(QStringLiteral("signal")), name, QStringLiteral("modem/%1").arg(id));
            for (int sim = 1; sim <= 2; ++sim)
                m_source->addItem(Icons::get(QStringLiteral("sim")), QStringLiteral("    %1 · SIM %2").arg(name).arg(sim),
                                  QStringLiteral("modem/%1/sim/%2").arg(id).arg(sim));
        }
    });
}

void UsageView::setInterval(const QString &interval)
{
    for (int i = 0; i < m_tabs->count(); ++i)
        if (m_tabs->tabData(i).toString() == interval)
            m_tabs->setCurrentIndex(i);
}

QString UsageView::endpoint() const
{
    const QString src = m_source->currentData().toString();
    return QStringLiteral("/api/data_usage/%1/%2status").arg(m_interval, src.isEmpty() ? QString() : src + u'/');
}

double UsageView::totalRx() const
{
    double s = 0;
    for (const auto &e : m_entries)
        s += e.rx;
    return s;
}

double UsageView::totalTx() const
{
    double s = 0;
    for (const auto &e : m_entries)
        s += e.tx;
    return s;
}

void UsageView::refresh()
{
    if (!m_client)
        return;
    const int generation = ++m_generation;
    m_client->get(endpoint(), this, [this, generation](const ApiResult &r) { onData(r, generation); });
}

QString UsageView::label(qint64 time) const
{
    const QDateTime dt = QDateTime::fromSecsSinceEpoch(time);
    if (m_interval == QLatin1String("day"))
        return dt.toString(QStringLiteral("HH:mm"));
    if (m_interval == QLatin1String("total"))
        return dt.toString(QStringLiteral("MMM yyyy"));
    return dt.toString(QStringLiteral("ddd dd.MM"));
}

void UsageView::onData(const ApiResult &r, int generation)
{
    const ThemeTokens &t = Theme::tokens();
    if (generation != m_generation)
        return;
    if (!r.ok) {
        m_entries.clear();
        m_model->removeRows(0, m_model->rowCount());
        setChip(m_rxChip, tr("Received —"), t.chart1);
        setChip(m_txChip, tr("Sent —"), t.chart2);
        setChip(m_totalChip, tr("Total —"));
        if (r.errorCode == 122 || r.httpStatus == 404)
            m_empty->set(QStringLiteral("info"), tr("Not available"),
                         tr("No data usage for this selection (no modem / SIM, or firmware without /api/data_usage)."), t.warn);
        else
            m_empty->set(QStringLiteral("x"), tr("Could not load data usage"), r.error, t.bad);
        m_stack->setCurrentWidget(m_empty);
        m_info->clear();
        emit loaded(0);
        return;
    }
    m_entries = parse(r.data);
    QStringList labels;
    for (const auto &e : std::as_const(m_entries))
        labels << label(e.time);
    m_chart->setData(m_entries, labels);
    m_stack->setCurrentWidget(m_entries.isEmpty() ? static_cast<QWidget *>(m_empty) : m_chart);
    if (m_entries.isEmpty())
        m_empty->set(QStringLiteral("signal"), tr("No data used"), tr("Nothing was counted for this period."));

    const double rx = totalRx(), tx = totalTx();
    setChip(m_rxChip, tr("Received %1").arg(Format::bytes(rx)), t.chart1);
    setChip(m_txChip, tr("Sent %1").arg(Format::bytes(tx)), t.chart2);
    setChip(m_totalChip, tr("Total %1").arg(Format::bytes(rx + tx)));
    if (!m_entries.isEmpty()) {
        const QString fmt = m_interval == QLatin1String("day") ? QStringLiteral("dd.MM HH:mm") : QStringLiteral("dd.MM.yyyy");
        m_info->setText(tr("%1 – %2 · %3 ms")
                            .arg(QDateTime::fromSecsSinceEpoch(m_entries.first().time).toString(fmt),
                                 QDateTime::fromSecsSinceEpoch(m_entries.last().time).toString(fmt))
                            .arg(r.elapsedMs));
    } else {
        m_info->clear();
    }

    m_model->removeRows(0, m_model->rowCount());
    const QString fmt = m_interval == QLatin1String("day") ? QStringLiteral("yyyy-MM-dd HH:mm") : QStringLiteral("yyyy-MM-dd");
    for (int i = int(m_entries.size()) - 1; i >= 0; --i) { // newest first
        const Entry &e = m_entries[i];
        auto cell = [](const QString &text, const QVariant &sort, bool right) {
            auto *it = new QStandardItem(text);
            it->setData(sort, SortRole);
            Q_UNUSED(right);
            return it;
        };
        m_model->appendRow({cell(QDateTime::fromSecsSinceEpoch(e.time).toString(fmt), e.time, false),
                            cell(Format::bytes(e.rx), e.rx, true), cell(Format::bytes(e.tx), e.tx, true),
                            cell(Format::bytes(e.rx + e.tx), e.rx + e.tx, true)});
    }
    emit loaded(int(m_entries.size()));
}
