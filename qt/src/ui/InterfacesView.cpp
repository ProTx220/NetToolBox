#include "InterfacesView.h"
#include "JsonTableView.h"
#include "SignalGraph.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "core/Format.h"

#include <QLabel>
#include <QSplitter>
#include <QVBoxLayout>

#include <cmath>

namespace {
constexpr int kHistory = 150;

// rx/tx counters may be named rx_bytes, rx, statistics.rx_bytes ... pick by prefix.
double pick(const QHash<QString, double> &rates, const QString &prefix)
{
    for (auto it = rates.begin(); it != rates.end(); ++it)
        if (it.key().section(u'.', -1).toLower().startsWith(prefix))
            return it.value();
    return std::nan("");
}
} // namespace

InterfacesView::InterfacesView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(0, 0, 0, 0);

    auto *split = new QSplitter(Qt::Vertical, this);
    split->setChildrenCollapsible(false);
    split->setHandleWidth(6);

    m_table = new JsonTableView(client, QLatin1String(Endpoints::Interfaces), split);
    m_table->setAutoRefresh(kRefreshSec);
    m_table->setPreferredColumns({QStringLiteral("id"), QStringLiteral("is_up"), QStringLiteral("proto"),
                                  QStringLiteral("ipaddrs"), QStringLiteral("rx_rate"), QStringLiteral("tx_rate"),
                                  QStringLiteral("rx_bytes"), QStringLiteral("tx_bytes"), QStringLiteral("uptime"),
                                  QStringLiteral("device"), QStringLiteral("typename"), QStringLiteral("area_type")});

    auto *bottom = new QWidget(split);
    auto *bl = new QVBoxLayout(bottom);
    bl->setContentsMargins(20, 0, 20, 20);
    m_graphCard = new Card(tr("Traffic"), QStringLiteral("activity"), bottom);
    m_graph = new SignalGraph(m_graphCard);
    m_graph->addSeries(tr("RX"), t.chart1, 0, 1, QString());
    m_graph->addSeries(tr("TX"), t.chart2, 0, 1, QString());
    m_graph->setAutoScale(true, 8000); // at least 8 kbit/s on the axis
    m_graph->setValueFormatter([](double v) { return Format::bitrate(v); });
    m_graph->setSampleInterval(kRefreshSec);
    m_graphCard->body()->addWidget(m_graph);
    m_graphCard->setMinimumHeight(220);
    bl->addWidget(m_graphCard);

    split->addWidget(m_table);
    split->addWidget(bottom);
    split->setStretchFactor(0, 1);
    split->setStretchFactor(1, 1);
    root->addWidget(split);

    connect(m_table, &JsonTableView::rowRates, this, &InterfacesView::onRates);
    connect(m_table, &JsonTableView::currentRowChanged, this, &InterfacesView::select);
}

void InterfacesView::onRates(const QString &rowKey, const QHash<QString, double> &rates)
{
    auto &h = m_history[rowKey];
    const double rx = pick(rates, QStringLiteral("rx"));
    const double tx = pick(rates, QStringLiteral("tx"));
    h.append({rx, tx});
    if (h.size() > kHistory)
        h.removeFirst();

    // Until the user picks a row, follow the first interface that actually moves traffic.
    if (m_selected.isEmpty() && ((!std::isnan(rx) && rx > 0) || (!std::isnan(tx) && tx > 0)))
        select(rowKey);
    if (rowKey == m_selected)
        m_graph->addSample({rx, tx});
}

void InterfacesView::select(const QString &rowKey)
{
    if (rowKey.isEmpty() || rowKey == m_selected)
        return;
    m_selected = rowKey;
    m_graphCard->titleLabel()->setText(tr("Traffic · %1").arg(rowKey));
    m_graph->clear();
    for (const auto &[rx, tx] : m_history.value(rowKey))
        m_graph->addSample({rx, tx});
}
