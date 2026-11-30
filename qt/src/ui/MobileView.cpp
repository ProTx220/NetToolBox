#include "MobileView.h"
#include "Icons.h"
#include "JsonTableView.h"
#include "SignalGraph.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "api/RutosClient.h"
#include "core/JsonUtil.h"

#include <QComboBox>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QScrollArea>
#include <QSplitter>
#include <QTimer>
#include <QVBoxLayout>

#include <cmath>

namespace {
const QStringList kOperator = {"operator", "oper", "provider", "operator_name"};
const QStringList kNetType = {"conntype", "ntype", "net_mode", "network_type", "service_mode"};
const QStringList kBand = {"band", "lte_band", "active_band"};
const QStringList kState = {"state", "connstate", "conn_state", "status"};
const QStringList kRssi = {"rssi", "signal"};
const QStringList kRsrp = {"rsrp"};
const QStringList kRsrq = {"rsrq"};
const QStringList kSinr = {"sinr"};
const QStringList kTemp = {"temperature", "temp"};

double num(const QJsonValue &modem, const QStringList &keys)
{
    bool ok = false;
    const double v = JsonUtil::number(JsonUtil::findKey(modem, keys), &ok);
    return ok ? v : std::nan("");
}

QString str(const QJsonValue &modem, const QStringList &keys)
{
    const QString s = JsonUtil::text(JsonUtil::findKey(modem, keys));
    return s.isEmpty() ? QStringLiteral("—") : s;
}

QString fmt(double v)
{
    return std::isnan(v) ? QStringLiteral("—") : QString::number(qRound(v));
}

// A "Label / value" pair stacked vertically for the facts strip.
QLabel *addFact(QGridLayout *grid, int col, const QString &caption, QWidget *parent)
{
    grid->addWidget(makeLabel(caption, QStringLiteral("Caption"), parent), 0, col);
    auto *val = makeLabel(QStringLiteral("—"), QString(), parent);
    QFont f = val->font();
    f.setWeight(QFont::Medium);
    val->setFont(f);
    val->setTextInteractionFlags(Qt::TextSelectableByMouse);
    grid->addWidget(val, 1, col);
    return val;
}
} // namespace

MobileView::MobileView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 18, 20, 20);
    root->setSpacing(14);

    // Connection facts
    auto *facts = new Card(QString(), QString(), this);
    auto *fh = new QHBoxLayout;
    fh->setSpacing(14);
    auto *avatar = new QLabel(facts);
    avatar->setPixmap(Icons::badge(QStringLiteral("sim"), t.surface2, t.text, 40, 10));
    auto *names = new QVBoxLayout;
    names->setSpacing(2);
    m_modemTitle = makeLabel(tr("Modem"), QStringLiteral("H2"), facts);
    m_modemCombo = new QComboBox(facts);
    m_modemCombo->setMinimumWidth(180);
    m_modemCombo->hide();
    m_state = makeChip(QStringLiteral("—"), {}, facts);
    auto *titleRow = new QHBoxLayout;
    titleRow->setSpacing(8);
    titleRow->addWidget(m_modemTitle);
    titleRow->addWidget(m_state);
    titleRow->addStretch();
    names->addLayout(titleRow);
    names->addWidget(m_modemCombo);
    fh->addWidget(avatar, 0, Qt::AlignTop);
    fh->addLayout(names);
    fh->addStretch();

    auto *grid = new QGridLayout;
    grid->setHorizontalSpacing(28);
    grid->setVerticalSpacing(2);
    m_operator = addFact(grid, 0, tr("Operator"), facts);
    m_netType = addFact(grid, 1, tr("Network"), facts);
    m_band = addFact(grid, 2, tr("Band"), facts);
    m_temp = addFact(grid, 3, tr("Temperature"), facts);
    fh->addLayout(grid);
    facts->body()->addLayout(fh);
    root->addWidget(facts);

    m_error = makeLabel(QString(), QStringLiteral("Error"), this);
    m_error->setWordWrap(true);
    m_error->hide();
    root->addWidget(m_error);

    // Metric tiles
    auto *tiles = new QHBoxLayout;
    tiles->setSpacing(14);
    m_rsrp = new MetricCard(tr("RSRP"), QStringLiteral("signal"), this);
    m_bars = new SignalBars(m_rsrp);
    m_rsrp->setSideWidget(m_bars);
    m_sinr = new MetricCard(tr("SINR"), QStringLiteral("activity"), this);
    m_rsrq = new MetricCard(tr("RSRQ"), QStringLiteral("activity"), this);
    m_rssi = new MetricCard(tr("RSSI"), QStringLiteral("wifi"), this);
    for (MetricCard *c : {m_rsrp, m_sinr, m_rsrq, m_rssi})
        tiles->addWidget(c, 1);
    root->addLayout(tiles);

    // History + details
    auto *split = new QSplitter(Qt::Vertical, this);
    split->setChildrenCollapsible(false);
    split->setHandleWidth(14);

    auto *graphCard = new Card(tr("Signal history"), QStringLiteral("activity"), split);
    m_graph = new SignalGraph(graphCard);
    m_graph->addSeries(tr("RSRP"), t.chart1, -140, -44, QStringLiteral("dBm"));
    m_graph->addSeries(tr("SINR"), t.chart2, -20, 30, QStringLiteral("dB"));
    m_graph->addSeries(tr("RSSI"), t.chart3, -113, -51, QStringLiteral("dBm"));
    graphCard->body()->addWidget(m_graph);

    auto *detailsCard = new Card(tr("Modem details"), QStringLiteral("list"), split);
    m_table = new JsonTableView(client, QString(), detailsCard);
    m_table->setEmbedded(true);
    detailsCard->header()->addWidget(m_table->filterEdit());
    detailsCard->body()->addWidget(m_table);

    split->addWidget(graphCard);
    split->addWidget(detailsCard);
    graphCard->setMinimumHeight(230);
    detailsCard->setMinimumHeight(150);
    split->setStretchFactor(0, 3);
    split->setStretchFactor(1, 2);
    root->addWidget(split, 1);

    connect(m_modemCombo, &QComboBox::currentIndexChanged, this, [this](int i) {
        m_graph->clear();
        if (i >= 0 && i < m_modems.size())
            showModem(m_modems.at(i));
    });

    m_timer = new QTimer(this);
    connect(m_timer, &QTimer::timeout, this, &MobileView::poll);
    m_timer->start(2000);
    poll();
}

void MobileView::poll()
{
    if (m_inFlight)
        return;
    m_inFlight = true;
    m_client->get(Endpoints::Modems, this, [this](const ApiResult &r) {
        m_inFlight = false;
        if (!r.ok) {
            m_error->setText(tr("%1: %2").arg(QLatin1String(Endpoints::Modems), r.error));
            m_error->show();
            return;
        }
        m_error->hide();
        onData(r.data);
    });
}

void MobileView::onData(const QJsonValue &data)
{
    QJsonArray modems;
    if (data.isArray())
        modems = data.toArray();
    else if (data.isObject())
        modems.append(data);
    m_modems = modems;

    QStringList names;
    for (const QJsonValue &m : std::as_const(m_modems)) {
        const QString id = JsonUtil::text(JsonUtil::findKey(m, {"id"}, 0));
        const QString name = JsonUtil::text(JsonUtil::findKey(m, {"name", "model"}, 0));
        names << (name.isEmpty() ? id : (id.isEmpty() ? name : QStringLiteral("%1 (%2)").arg(name, id)));
    }
    QStringList current;
    for (int i = 0; i < m_modemCombo->count(); ++i)
        current << m_modemCombo->itemText(i);
    if (current != names) {
        m_modemCombo->blockSignals(true);
        m_modemCombo->clear();
        m_modemCombo->addItems(names);
        m_modemCombo->blockSignals(false);
    }
    m_modemCombo->setVisible(names.size() > 1);
    const int idx = qMax(0, m_modemCombo->currentIndex());
    if (idx < m_modems.size()) {
        m_modemTitle->setText(names.value(idx, tr("Modem")));
        showModem(m_modems.at(idx));
    }
}

void MobileView::showModem(const QJsonValue &modem)
{
    const ThemeTokens &t = Theme::tokens();
    const double rssi = num(modem, kRssi);
    const double rsrp = num(modem, kRsrp);
    const double rsrq = num(modem, kRsrq);
    const double sinr = num(modem, kSinr);
    const double temp = num(modem, kTemp);

    const QString state = str(modem, kState);
    const QString sl = state.toLower();
    setChip(m_state, state,
            sl.contains(QLatin1String("connect")) && !sl.contains(QLatin1String("dis")) ? t.good
            : sl == QLatin1String("—")                                                   ? t.muted
                                                                                         : t.warn);
    auto orDash = [](const QString &v) {
        const QString m = JsonUtil::meaningful(v);
        return m.isEmpty() ? QStringLiteral("—") : m;
    };
    m_operator->setText(orDash(str(modem, kOperator)));
    m_netType->setText(orDash(str(modem, kNetType)));
    m_band->setText(orDash(str(modem, kBand)));
    // No SIM: say so instead of a row of empty signal tiles.
    const bool noSim = str(modem, {"simstate", "pinstate"}).contains(QLatin1String("not inserted"), Qt::CaseInsensitive);
    if (noSim)
        setChip(m_state, tr("No SIM card"), t.bad);
    // Some firmwares report tenths of a degree (410 = 41.0 °C).
    m_temp->setText(std::isnan(temp) ? QStringLiteral("—")
                                     : QStringLiteral("%1 °C").arg(temp > 200 ? temp / 10 : temp, 0, 'f', 1));

    const auto qp = SignalQuality::rsrp(rsrp);
    m_rsrp->setValue(fmt(rsrp), QStringLiteral("dBm"), qp.color);
    m_rsrp->setSub(noSim ? tr("Insert a SIM card") : qp.text, noSim ? t.bad : qp.color);
    m_bars->setLevel(qp.level, qp.color);

    const auto qs = SignalQuality::sinr(sinr);
    m_sinr->setValue(fmt(sinr), QStringLiteral("dB"), qs.color);
    m_sinr->setSub(qs.text, qs.color);
    m_sinr->setProgress(std::isnan(sinr) ? -1 : qRound((sinr + 20) * 2), qs.color);

    m_rsrq->setValue(fmt(rsrq), QStringLiteral("dB"));
    m_rsrq->setSub(std::isnan(rsrq) ? QString() : (rsrq >= -10 ? tr("Good") : (rsrq >= -15 ? tr("Fair") : tr("Poor"))));
    m_rsrq->setProgress(std::isnan(rsrq) ? -1 : qRound((rsrq + 20) * 100 / 17.0));

    const auto qr = SignalQuality::rssi(rssi);
    m_rssi->setValue(fmt(rssi), QStringLiteral("dBm"), qr.color);
    m_rssi->setSub(qr.text, qr.color);
    m_rssi->setProgress(std::isnan(rssi) ? -1 : qRound((rssi + 113) * 100 / 62.0), qr.color);

    m_graph->addSample({rsrp, sinr, rssi});
    // One modem reads best as Property / Value.
    m_table->setData(modem);
}
