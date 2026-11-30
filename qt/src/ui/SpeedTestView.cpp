#include "SpeedTestView.h"
#include "Icons.h"
#include "SignalGraph.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QComboBox>
#include <QDateTime>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QLabel>
#include <QMenu>
#include <QPushButton>
#include <QShowEvent>
#include <QTableWidget>
#include <QTimer>
#include <QVBoxLayout>

#include <cmath>

namespace {
const QString kStatus = QStringLiteral("/api/speedtest/status");
const QString kOptions = QStringLiteral("/api/speedtest/options");
const QString kStart = QStringLiteral("/api/speedtest/actions/start");
constexpr int UrlRole = Qt::UserRole + 1;
constexpr int PollMs = 500;
constexpr qint64 TimeoutMs = 3 * 60 * 1000;

double numberOf(const QJsonObject &o, const char *key)
{
    return JsonUtil::number(o.value(QLatin1String(key)));
}
} // namespace

SpeedTestView::Phase SpeedTestView::phaseOf(const QString &state, double downloaded, double uploaded, bool wasRunning)
{
    const QString s = state.trimmed().toLower();
    if (s.contains(QLatin1String("error")) || s.contains(QLatin1String("fail")))
        return Failed;
    if (s.contains(QLatin1String("finish")) || s.contains(QLatin1String("done")) || s.contains(QLatin1String("complete"))
        || s.contains(QLatin1String("success")) || s.contains(QLatin1String("ended")))
        return Done;
    if (s.contains(QLatin1String("upload")))
        return Upload;
    if (s.contains(QLatin1String("download")))
        return Download;
    if (s.isEmpty() || s == QLatin1String("idle") || s == QLatin1String("none") || s == QLatin1String("stopped"))
        return wasRunning && (downloaded > 0 || uploaded > 0) ? Done : Idle;
    // Anything else ("connecting", "ping", "started", ...) counts as getting ready.
    return uploaded > 0 ? Upload : downloaded > 0 ? Download : Connecting;
}

int SpeedTestView::pickServer(const QJsonArray &servers)
{
    int best = -1;
    double bestDist = 1e18;
    for (int i = 0; i < servers.size(); ++i) {
        const QJsonObject o = servers.at(i).toObject();
        if (JsonUtil::number(o.value(u"preferred")) >= 1)
            return i;
        bool ok = false;
        const double d = JsonUtil::number(o.value(u"distance"), &ok);
        if (ok && d < bestDist) {
            bestDist = d;
            best = i;
        }
    }
    return best < 0 && !servers.isEmpty() ? 0 : best;
}

SpeedTestView::SpeedTestView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 16);
    root->setSpacing(12);

    auto *bar = new QHBoxLayout;
    bar->addWidget(makeLabel(tr("Server"), QStringLiteral("Caption"), this));
    m_server = new QComboBox(this);
    m_server->setMinimumWidth(320);
    m_server->addItem(tr("Nearest (chosen by the router)"), QString());
    auto *reload = new QPushButton(Icons::get(QStringLiteral("refresh")), QString(), this);
    reload->setToolTip(tr("Reload the server list"));
    m_startBtn = new QPushButton(Icons::get(QStringLiteral("gauge"), t.primaryText), tr("Start test"), this);
    m_startBtn->setObjectName(QStringLiteral("Primary"));
    bar->addWidget(m_server, 1);
    bar->addWidget(reload);
    bar->addSpacing(8);
    bar->addWidget(m_startBtn);
    root->addLayout(bar);

    m_status = makeLabel(tr("The test runs on the router and uses its WAN connection (mobile data counts)."),
                         QStringLiteral("Muted"), this);
    m_status->setWordWrap(true);
    root->addWidget(m_status);

    auto *tiles = new QHBoxLayout;
    tiles->setSpacing(12);
    m_downCard = new MetricCard(tr("Download"), QStringLiteral("download"), this);
    m_upCard = new MetricCard(tr("Upload"), QStringLiteral("upload"), this);
    m_downCard->setValue(QStringLiteral("—"));
    m_upCard->setValue(QStringLiteral("—"));
    tiles->addWidget(m_downCard);
    tiles->addWidget(m_upCard);
    root->addLayout(tiles);

    auto *graphCard = new Card(tr("Speed"), QStringLiteral("chart"), this);
    m_graph = new SignalGraph(graphCard);
    m_graph->addSeries(tr("Download"), t.chart1, 0, 100e6, QStringLiteral("bit/s"));
    m_graph->addSeries(tr("Upload"), t.chart2, 0, 100e6, QStringLiteral("bit/s"));
    m_graph->setAutoScale(true, 1e6);
    m_graph->setValueFormatter([](double v) { return Format::bitrate(v); });
    m_graph->setSampleInterval(PollMs / 1000.0);
    m_graph->setCapacity(40); // 20 s: a whole test fills the width
    m_graph->setFixedHeight(150);
    graphCard->body()->addWidget(m_graph);
    m_wan = makeLabel(QString(), QStringLiteral("Muted"), graphCard);
    m_wan->setTextInteractionFlags(Qt::TextSelectableByMouse);
    graphCard->body()->addWidget(m_wan);
    root->addWidget(graphCard);

    auto *resCard = new Card(tr("Results"), QStringLiteral("list"), this);
    m_results = new QTableWidget(0, 4, resCard);
    m_results->setHorizontalHeaderLabels({tr("Time"), tr("Server"), tr("Download"), tr("Upload")});
    m_results->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_results->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_results->setShowGrid(false);
    m_results->setWordWrap(false);
    m_results->setAlternatingRowColors(true);
    m_results->verticalHeader()->hide();
    m_results->verticalHeader()->setDefaultSectionSize(26);
    m_results->horizontalHeader()->setStretchLastSection(true);
    m_results->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_results->setColumnWidth(0, 90);
    m_results->setColumnWidth(1, 260);
    m_results->setColumnWidth(2, 120);
    m_results->setContextMenuPolicy(Qt::CustomContextMenu);
    TableTools::installCopyShortcut(m_results);
    connect(m_results, &QTableWidget::customContextMenuRequested, this, [this](const QPoint &pos) {
        QMenu menu(this);
        TableTools::addCopyActions(&menu, m_results, pos, QStringLiteral("speedtest"));
        menu.exec(m_results->viewport()->mapToGlobal(pos));
    });
    resCard->body()->addWidget(m_results);
    root->addWidget(resCard, 1);

    m_poll = new QTimer(this);
    m_poll->setInterval(PollMs);
    connect(m_poll, &QTimer::timeout, this, &SpeedTestView::poll);
    connect(reload, &QPushButton::clicked, this, &SpeedTestView::loadServers);
    connect(m_startBtn, &QPushButton::clicked, this, [this] { start(); });
}

void SpeedTestView::showEvent(QShowEvent *e)
{
    QWidget::showEvent(e);
    if (m_loaded)
        return;
    m_loaded = true;
    loadServers();
    // WAN / ISP facts are in the status answer even before any test.
    m_client->get(kStatus, this, [this](const ApiResult &r) {
        if (!r.ok || m_poll->isActive())
            return;
        const QJsonObject o = r.data.toObject();
        QStringList wan;
        if (!o.value(u"wan_name").toString().isEmpty())
            wan << tr("WAN %1 %2").arg(o.value(u"wan_name").toString(), o.value(u"wan_ip").toString()).trimmed();
        if (!o.value(u"isp").toString().isEmpty())
            wan << tr("ISP %1").arg(o.value(u"isp").toString());
        if (!o.value(u"external_ip").toString().isEmpty())
            wan << tr("public IP %1").arg(o.value(u"external_ip").toString());
        m_wan->setText(wan.join(QStringLiteral("  ·  ")));
    });
}

int SpeedTestView::serverCount() const
{
    return m_server->count() - 1;
}

QString SpeedTestView::selectedServerUrl() const
{
    return m_server->currentData(UrlRole).toString();
}

int SpeedTestView::resultCount() const
{
    return m_results->rowCount();
}

bool SpeedTestView::isRunning() const
{
    return m_poll->isActive();
}

void SpeedTestView::loadServers()
{
    m_client->get(kOptions, this, [this](const ApiResult &r) {
        const QString keep = selectedServerUrl();
        while (m_server->count() > 1)
            m_server->removeItem(1);
        if (!r.ok) {
            m_server->setToolTip(tr("Server list unavailable: %1").arg(r.error));
            emit serversLoaded(0);
            return;
        }
        const QJsonArray list = r.data.toArray();
        const int nearest = pickServer(list);
        for (int i = 0; i < list.size(); ++i) {
            const QJsonObject o = list.at(i).toObject();
            QString url = o.value(u"url").toString();
            if (url.isEmpty())
                url = o.value(u"host").toString();
            if (url.isEmpty())
                continue;
            const QString sponsor = o.value(u"sponsor").toString();
            const QString city = o.value(u"name").toString();
            const QString country = o.value(u"country").toString();
            bool okDist = false;
            const double dist = JsonUtil::number(o.value(u"distance"), &okDist);
            QString label = sponsor.isEmpty() ? url : sponsor;
            if (!city.isEmpty())
                label += QStringLiteral(" — %1").arg(country.isEmpty() ? city : city + QStringLiteral(", ") + country);
            if (okDist)
                label += QStringLiteral(" (%1 km)").arg(qRound(dist));
            if (i == nearest)
                label += QLatin1Char(' ') + tr("· nearest");
            m_server->addItem(label, url);
            m_server->setItemData(m_server->count() - 1, url, UrlRole);
            m_server->setItemData(m_server->count() - 1, url, Qt::ToolTipRole);
        }
        const int again = keep.isEmpty() ? -1 : m_server->findData(keep, UrlRole);
        m_server->setCurrentIndex(again > 0 ? again : 0);
        emit serversLoaded(serverCount());
    });
}

void SpeedTestView::start(const QString &url)
{
    if (isRunning())
        return;
    QString target = url.isEmpty() ? selectedServerUrl() : url;
    if (target.isEmpty() && serverCount() > 0) {
        // "Nearest": the entry marked by pickServer (the list keeps the router's order).
        for (int i = 1; i < m_server->count(); ++i)
            if (m_server->itemText(i).endsWith(tr("· nearest"))) {
                target = m_server->itemData(i, UrlRole).toString();
                break;
            }
    }
    m_serverName = target.isEmpty() ? tr("nearest") : target;
    for (int i = 1; i < m_server->count(); ++i)
        if (m_server->itemData(i, UrlRole).toString() == target)
            m_serverName = m_server->itemText(i).section(QStringLiteral(" ("), 0, 0).remove(tr(" · nearest"));

    setPhase(Connecting, tr("Starting the test on the router…"));
    m_startBtn->setEnabled(false);
    m_server->setEnabled(false);

    QJsonObject data;
    if (!target.isEmpty())
        data.insert(QStringLiteral("url"), target);
    m_client->post(kStart, QJsonObject{{QStringLiteral("data"), data}}, this, [this](const ApiResult &r) {
        if (!r.ok) {
            setPhase(Failed, tr("Could not start: %1").arg(r.error));
            m_startBtn->setEnabled(true);
            m_server->setEnabled(true);
            emit finished(false, 0, 0);
            return;
        }
        // Clear the previous run only once the router has accepted the new one.
        m_down = m_up = 0;
        m_sawRunning = false;
        m_graph->clear();
        m_downCard->setValue(QStringLiteral("—"));
        m_downCard->setSub(QString());
        m_upCard->setValue(QStringLiteral("—"));
        m_upCard->setSub(QString());
        m_startedMs = QDateTime::currentMSecsSinceEpoch();
        m_poll->start();
    });
}

void SpeedTestView::poll()
{
    if (QDateTime::currentMSecsSinceEpoch() - m_startedMs > TimeoutMs) {
        m_poll->stop();
        setPhase(Failed, tr("The test did not finish within 3 minutes."));
        m_startBtn->setEnabled(true);
        m_server->setEnabled(true);
        emit finished(false, m_down, m_up);
        return;
    }
    m_client->get(kStatus, this, [this](const ApiResult &r) {
        if (!m_poll->isActive() || !r.ok)
            return;
        const ThemeTokens &t = Theme::tokens();
        const QJsonObject o = r.data.toObject();
        const double downloaded = numberOf(o, "downloaded");
        const double uploaded = numberOf(o, "uploaded");
        const double down = numberOf(o, "avgDownloadSpeed") * 8.0;
        const double up = numberOf(o, "avgUploadSpeed") * 8.0;
        const Phase p = phaseOf(o.value(u"state").toString(), downloaded, uploaded, m_sawRunning);
        if (p == Connecting || p == Download || p == Upload)
            m_sawRunning = true;
        if (down > 0)
            m_down = down;
        if (up > 0)
            m_up = up;

        if (m_down > 0) {
            m_downCard->setValue(Format::bitrate(m_down), QString(), p == Download ? t.accent : QColor());
            if (downloaded > 0)
                m_downCard->setSub(tr("%1 received").arg(Format::bytes(downloaded)));
        }
        if (m_up > 0) {
            m_upCard->setValue(Format::bitrate(m_up), QString(), p == Upload ? t.accent : QColor());
            if (uploaded > 0)
                m_upCard->setSub(tr("%1 sent").arg(Format::bytes(uploaded)));
        }
        const double nan = std::nan("");
        m_graph->addSample({p == Download ? down : nan, p == Upload ? up : nan});

        if (!o.value(u"isp").toString().isEmpty() || !o.value(u"serverURL").toString().isEmpty()) {
            QStringList wan;
            if (!o.value(u"wan_name").toString().isEmpty())
                wan << tr("WAN %1 %2").arg(o.value(u"wan_name").toString(), o.value(u"wan_ip").toString()).trimmed();
            if (!o.value(u"isp").toString().isEmpty())
                wan << tr("ISP %1").arg(o.value(u"isp").toString());
            if (!o.value(u"serverURL").toString().isEmpty())
                wan << tr("server %1").arg(o.value(u"serverURL").toString());
            m_wan->setText(wan.join(QStringLiteral("  ·  ")));
        }

        switch (p) {
        case Connecting: setPhase(p, tr("Connecting to the server…")); break;
        case Download: setPhase(p, tr("Measuring download…")); break;
        case Upload: setPhase(p, tr("Measuring upload…")); break;
        case Idle: break; // not started yet on the router
        case Done:
        case Failed:
            m_poll->stop();
            m_startBtn->setEnabled(true);
            m_server->setEnabled(true);
            if (p == Done) {
                setPhase(Done, tr("Done: %1 down, %2 up.").arg(Format::bitrate(m_down), Format::bitrate(m_up)));
                m_downCard->setValue(Format::bitrate(m_down));
                m_upCard->setValue(Format::bitrate(m_up));
                addResult();
            } else {
                setPhase(Failed, tr("The test failed: %1").arg(o.value(u"state").toString()));
            }
            emit finished(p == Done, m_down, m_up);
            break;
        }
    });
}

void SpeedTestView::setPhase(Phase p, const QString &text)
{
    const ThemeTokens &t = Theme::tokens();
    m_phase = p;
    if (text.isEmpty())
        return;
    m_status->setText(text);
    m_status->setStyleSheet(p == Failed ? QStringLiteral("color: %1;").arg(t.bad.name())
                            : p == Done ? QStringLiteral("color: %1;").arg(t.good.name())
                                        : QString());
}

void SpeedTestView::addResult()
{
    m_results->insertRow(0);
    const QStringList cells{QTime::currentTime().toString(QStringLiteral("HH:mm:ss")), m_serverName,
                            Format::bitrate(m_down), Format::bitrate(m_up)};
    for (int c = 0; c < cells.size(); ++c)
        m_results->setItem(0, c, new QTableWidgetItem(cells.at(c)));
}
