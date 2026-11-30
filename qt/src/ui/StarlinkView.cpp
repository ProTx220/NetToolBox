#include "StarlinkView.h"
#include "Icons.h"
#include "SignalGraph.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QCheckBox>
#include <QDateTime>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QLabel>
#include <QLineEdit>
#include <QMenu>
#include <QMessageBox>
#include <QPainter>
#include <QPainterPath>
#include <QPushButton>
#include <QScrollArea>
#include <QSpinBox>
#include <QStackedWidget>
#include <QTableWidget>
#include <QTimer>
#include <QVBoxLayout>

#include <cmath>

namespace {
const QString kStatus = QStringLiteral("/api/starlink/status");
const QString kHistory = QStringLiteral("/api/starlink/history");
const QString kMap = QStringLiteral("/api/starlink/obstruction_map");
const QString kEvents = QStringLiteral("/api/starlink/events");
const QString kActions = QStringLiteral("/api/starlink/actions/");
const QString kConfig = QStringLiteral("/api/starlink_c/config/main");
constexpr int StatusMs = 3000;
constexpr int SlowMs = 15000; // history + events; the map every 4th tick

double num(const QJsonObject &o, const char *key)
{
    bool ok = false;
    const double v = JsonUtil::number(o.value(QLatin1String(key)), &ok);
    return ok ? v : std::nan("");
}

QString seconds(double s)
{
    return std::isnan(s) || s < 0 ? QStringLiteral("—") : Format::duration(qint64(s));
}

QTableWidget *makeTable(int cols, const QStringList &headers, QWidget *parent)
{
    auto *t = new QTableWidget(0, cols, parent);
    t->setHorizontalHeaderLabels(headers);
    t->setEditTriggers(QAbstractItemView::NoEditTriggers);
    t->setSelectionBehavior(QAbstractItemView::SelectRows);
    t->setShowGrid(false);
    t->setWordWrap(false);
    t->setAlternatingRowColors(true);
    t->verticalHeader()->hide();
    t->verticalHeader()->setDefaultSectionSize(24);
    t->horizontalHeader()->setStretchLastSection(true);
    t->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    TableTools::installCopyShortcut(t);
    return t;
}

void setRow(QTableWidget *t, int row, const QStringList &cells, const QColor &color = {})
{
    if (t->rowCount() <= row)
        t->setRowCount(row + 1);
    for (int c = 0; c < cells.size(); ++c) {
        auto *it = new QTableWidgetItem(cells.at(c));
        if (color.isValid() && c == 1)
            it->setForeground(color);
        t->setItem(row, c, it);
    }
}
} // namespace

// ---------------------------------------------------------------------------
// ObstructionMap
// ---------------------------------------------------------------------------

ObstructionMap::ObstructionMap(QWidget *parent)
    : QWidget(parent)
{
    setMinimumSize(200, 200);
}

QColor ObstructionMap::colorFor(double snr)
{
    if (std::isnan(snr) || snr < 0)
        return {};
    const double v = qBound(0.0, snr, 1.0);
    const ThemeTokens &t = Theme::tokens();
    const QColor a = t.bad, b = t.good;
    return QColor::fromRgbF(a.redF() + (b.redF() - a.redF()) * v, a.greenF() + (b.greenF() - a.greenF()) * v,
                            a.blueF() + (b.blueF() - a.blueF()) * v);
}

void ObstructionMap::setMap(int rows, int cols, const QVector<float> &snr)
{
    m_rows = rows;
    m_cols = cols;
    m_image = QImage();
    if (rows > 0 && cols > 0 && snr.size() == rows * cols) {
        m_image = QImage(cols, rows, QImage::Format_ARGB32);
        m_image.fill(Qt::transparent);
        for (int r = 0; r < rows; ++r)
            for (int c = 0; c < cols; ++c) {
                const QColor col = colorFor(snr.at(r * cols + c));
                if (col.isValid())
                    m_image.setPixelColor(c, r, col);
            }
    }
    update();
}

void ObstructionMap::paintEvent(QPaintEvent *)
{
    const ThemeTokens &t = Theme::tokens();
    QPainter p(this);
    p.setRenderHint(QPainter::Antialiasing);
    const int side = qMin(width(), height()) - 2;
    const QRectF sky((width() - side) / 2.0, (height() - side) / 2.0, side, side);

    QPainterPath circle;
    circle.addEllipse(sky);
    p.fillPath(circle, t.surface2);
    if (!m_image.isNull()) {
        p.save();
        p.setClipPath(circle);
        p.setRenderHint(QPainter::SmoothPixmapTransform, false); // keep the grid crisp
        p.drawImage(sky, m_image);
        p.restore();
    }
    // elevation rings + crosshair
    p.setPen(QPen(t.border, 1));
    p.setBrush(Qt::NoBrush);
    for (double f : {1.0, 2.0 / 3.0, 1.0 / 3.0})
        p.drawEllipse(sky.center(), sky.width() / 2 * f, sky.height() / 2 * f);
    p.drawLine(QPointF(sky.center().x(), sky.top()), QPointF(sky.center().x(), sky.bottom()));
    p.drawLine(QPointF(sky.left(), sky.center().y()), QPointF(sky.right(), sky.center().y()));
    p.setPen(t.muted);
    p.drawText(QRectF(sky.center().x() - 10, sky.top() + 2, 20, 14), Qt::AlignCenter, QStringLiteral("N"));
    if (m_image.isNull())
        p.drawText(sky, Qt::AlignCenter, tr("no map yet"));
}

// ---------------------------------------------------------------------------
// StarlinkView
// ---------------------------------------------------------------------------

QString StarlinkView::detectEndpoint()
{
    return kConfig;
}

QString StarlinkView::stateText(const QJsonObject &status)
{
    static const QHash<QString, const char *> causes{
        {"CONNECTED", QT_TR_NOOP("Connected")},
        {"BOOTING", QT_TR_NOOP("Booting")},
        {"STOWED", QT_TR_NOOP("Stowed")},
        {"THERMAL_SHUTDOWN", QT_TR_NOOP("Thermal shutdown")},
        {"NO_SCHEDULE", QT_TR_NOOP("No satellite scheduled")},
        {"NO_SATS", QT_TR_NOOP("No satellites")},
        {"OBSTRUCTED", QT_TR_NOOP("Obstructed")},
        {"NO_DOWNLINK", QT_TR_NOOP("No downlink")},
        {"NO_PINGS", QT_TR_NOOP("No pings")},
        {"ACTUATOR_ACTIVITY", QT_TR_NOOP("Moving (actuators)")},
        {"CABLE_TEST", QT_TR_NOOP("Cable test")},
        {"SLEEPING", QT_TR_NOOP("Sleeping")},
        {"SKY_SEARCH", QT_TR_NOOP("Searching the sky")},
        {"INHIBIT_RF", QT_TR_NOOP("RF inhibited")},
    };
    const QString s = status.value(u"state").toString();
    if (s.isEmpty())
        return tr("Unknown");
    const auto it = causes.find(s);
    return it != causes.end() ? tr(*it) : Format::humanizeKey(s.toLower());
}

QString StarlinkView::alertText(const QString &alert)
{
    return Format::humanizeKey(alert);
}

StarlinkView::StarlinkView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    m_stack = new QStackedWidget(this);
    outer->addWidget(m_stack);

    // Page 0: dish unreachable / not answering
    m_empty = new EmptyState(m_stack);
    m_empty->set(QStringLiteral("satellite"), tr("Loading Starlink data…"), QString());
    m_stack->addWidget(m_empty);

    // Page 1: telemetry
    auto *scroll = new QScrollArea(m_stack);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    auto *content = new QWidget(scroll);
    content->setObjectName(QStringLiteral("Content"));
    auto *v = new QVBoxLayout(content);
    v->setContentsMargins(20, 16, 20, 20);
    v->setSpacing(12);
    scroll->setWidget(content);
    m_stack->addWidget(scroll);

    // Header: state + actions
    auto *head = new QHBoxLayout;
    m_state = makeChip(QStringLiteral("…"), {}, content);
    head->addWidget(m_state);
    m_stateSub = makeLabel(QString(), QStringLiteral("Muted"), content);
    head->addWidget(m_stateSub, 1);
    m_updated = makeLabel(QString(), QStringLiteral("Muted"), content);
    head->addWidget(m_updated);
    auto *refreshBtn = new QPushButton(Icons::get(QStringLiteral("refresh")), QString(), content);
    refreshBtn->setToolTip(tr("Refresh now"));
    head->addWidget(refreshBtn);
    auto *settingsBtn = new QPushButton(Icons::get(QStringLiteral("settings")), tr("Settings"), content);
    head->addWidget(settingsBtn);
    v->addLayout(head);

    m_alerts = makeLabel(QString(), QStringLiteral("Muted"), content);
    m_alerts->setWordWrap(true);
    v->addWidget(m_alerts);

    // Metric tiles
    auto *tiles = new QGridLayout;
    tiles->setSpacing(12);
    m_latency = new MetricCard(tr("PoP latency"), QStringLiteral("activity"), content);
    m_drop = new MetricCard(tr("Ping drop"), QStringLiteral("x"), content);
    m_down = new MetricCard(tr("Download"), QStringLiteral("download"), content);
    m_up = new MetricCard(tr("Upload"), QStringLiteral("upload"), content);
    m_obstructed = new MetricCard(tr("Obstructed"), QStringLiteral("eye"), content);
    m_uptime = new MetricCard(tr("Dish uptime"), QStringLiteral("clock"), content);
    m_gps = new MetricCard(tr("GPS"), QStringLiteral("pin"), content);
    m_pointing = new MetricCard(tr("Azimuth / elevation"), QStringLiteral("radar"), content);
    const QList<MetricCard *> cards{m_latency, m_drop, m_down, m_up, m_obstructed, m_uptime, m_gps, m_pointing};
    for (int i = 0; i < cards.size(); ++i) {
        cards.at(i)->setValue(QStringLiteral("—"));
        tiles->addWidget(cards.at(i), i / 4, i % 4);
    }
    v->addLayout(tiles);

    // Graphs (last 5 minutes from the dish's own 1 s history)
    auto *graphs = new QHBoxLayout;
    graphs->setSpacing(12);
    auto *latCard = new Card(tr("Latency, last 5 min"), QStringLiteral("activity"), content);
    m_latencyGraph = new SignalGraph(latCard);
    m_latencyGraph->addSeries(tr("Latency"), t.chart1, 0, 200, QStringLiteral("ms"));
    m_latencyGraph->setAutoScale(true, 50);
    m_latencyGraph->setValueFormatter([](double v) { return QStringLiteral("%1 ms").arg(v, 0, 'f', 0); });
    m_latencyGraph->setSampleInterval(1);
    m_latencyGraph->setCapacity(300);
    m_latencyGraph->setFixedHeight(150);
    latCard->body()->addWidget(m_latencyGraph);
    graphs->addWidget(latCard);
    auto *rateCard = new Card(tr("Throughput, last 5 min"), QStringLiteral("chart"), content);
    m_rateGraph = new SignalGraph(rateCard);
    m_rateGraph->addSeries(tr("Download"), t.chart2, 0, 100e6, QStringLiteral("bit/s"));
    m_rateGraph->addSeries(tr("Upload"), t.chart3, 0, 100e6, QStringLiteral("bit/s"));
    m_rateGraph->setAutoScale(true, 1e6);
    m_rateGraph->setValueFormatter([](double v) { return Format::bitrate(v); });
    m_rateGraph->setSampleInterval(1);
    m_rateGraph->setCapacity(300);
    m_rateGraph->setFixedHeight(150);
    rateCard->body()->addWidget(m_rateGraph);
    graphs->addWidget(rateCard);
    v->addLayout(graphs);

    // Obstruction map + device facts
    auto *row = new QHBoxLayout;
    row->setSpacing(12);
    auto *mapCard = new Card(tr("Obstruction map"), QStringLiteral("radar"), content);
    m_map = new ObstructionMap(mapCard);
    mapCard->body()->addWidget(m_map, 1);
    m_mapInfo = makeLabel(tr("Sky seen by the dish: zenith in the centre, horizon at the edge. "
                             "Green = clear, red = obstructed, grey = no data yet."),
                          QStringLiteral("Muted"), mapCard);
    m_mapInfo->setWordWrap(true);
    mapCard->body()->addWidget(m_mapInfo);
    row->addWidget(mapCard, 2);

    auto *devCard = new Card(tr("Dish"), QStringLiteral("router"), content);
    m_device = makeTable(2, {tr("Property"), tr("Value")}, devCard);
    m_device->horizontalHeader()->hide();
    m_device->setColumnWidth(0, 170);
    m_device->setMinimumHeight(260);
    devCard->body()->addWidget(m_device, 1);
    auto *actions = new QHBoxLayout;
    auto *rebootBtn = new QPushButton(Icons::get(QStringLiteral("power"), t.bad), tr("Reboot dish"), devCard);
    m_stowBtn = new QPushButton(Icons::get(QStringLiteral("download")), tr("Stow"), devCard);
    actions->addWidget(rebootBtn);
    actions->addWidget(m_stowBtn);
    actions->addStretch(1);
    devCard->body()->addLayout(actions);
    row->addWidget(devCard, 3);
    v->addLayout(row);

    // Events from the router-side monitor
    auto *evCard = new Card(tr("Events (router monitor)"), QStringLiteral("log"), content);
    m_eventsHint = makeLabel(QString(), QStringLiteral("Muted"), evCard);
    m_eventsHint->setWordWrap(true);
    evCard->body()->addWidget(m_eventsHint);
    m_events = makeTable(3, {tr("Time"), tr("Event"), tr("Detail")}, evCard);
    m_events->setColumnWidth(0, 150);
    m_events->setColumnWidth(1, 160);
    m_events->setMinimumHeight(180);
    m_events->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(m_events, &QTableWidget::customContextMenuRequested, this, [this](const QPoint &pos) {
        QMenu menu(this);
        TableTools::addCopyActions(&menu, m_events, pos, QStringLiteral("starlink-events"));
        menu.exec(m_events->viewport()->mapToGlobal(pos));
    });
    evCard->body()->addWidget(m_events);
    v->addWidget(evCard);
    v->addStretch(1);

    m_statusTimer = new QTimer(this);
    m_statusTimer->setInterval(StatusMs);
    connect(m_statusTimer, &QTimer::timeout, this, &StarlinkView::loadStatus);
    m_slowTimer = new QTimer(this);
    m_slowTimer->setInterval(SlowMs);
    connect(m_slowTimer, &QTimer::timeout, this, [this] {
        loadHistory();
        loadEvents();
        if (++m_slowTicks % 4 == 0) // the map changes slowly and is the biggest answer
            loadMap();
    });

    connect(refreshBtn, &QPushButton::clicked, this, &StarlinkView::refresh);
    connect(settingsBtn, &QPushButton::clicked, this, &StarlinkView::openSettings);
    connect(rebootBtn, &QPushButton::clicked, this, [this] { runAction(QStringLiteral("reboot")); });
    connect(m_stowBtn, &QPushButton::clicked, this, [this] {
        runAction(m_status.value(u"stow_requested").toBool() ? QStringLiteral("unstow") : QStringLiteral("stow"));
    });
}

void StarlinkView::showEvent(QShowEvent *e)
{
    QWidget::showEvent(e);
    if (!m_started) {
        m_started = true;
        refresh();
    }
    m_statusTimer->start();
    m_slowTimer->start();
}

void StarlinkView::hideEvent(QHideEvent *e)
{
    // Don't keep polling the dish while the window is minimised / hidden.
    m_statusTimer->stop();
    m_slowTimer->stop();
    QWidget::hideEvent(e);
}

void StarlinkView::refresh()
{
    loadStatus();
    loadHistory();
    loadMap();
    loadEvents();
}

QString StarlinkView::stateLabel() const
{
    return m_state->text();
}

int StarlinkView::eventCount() const
{
    return m_events->rowCount();
}

void StarlinkView::loadStatus()
{
    m_client->get(kStatus, this, [this](const ApiResult &r) {
        const QJsonObject d = r.data.toObject();
        if (!r.ok || !d.value(u"ok").toBool()) {
            const QString why = !r.ok ? r.error : d.value(u"error").toString();
            const QString dish = d.value(u"dish").toString();
            if (m_status.isEmpty()) {
                m_empty->set(QStringLiteral("satellite"), tr("Starlink dish not reachable"),
                             tr("The router could not query the dish%1: %2\n\nCheck the dish address in "
                                "Settings (default 192.168.100.1) and that the router has a route to it.")
                                 .arg(dish.isEmpty() ? QString() : QStringLiteral(" at ") + dish, why),
                             Theme::tokens().bad);
                m_stack->setCurrentIndex(0);
            } else {
                setChip(m_state, tr("Not reachable"), Theme::tokens().bad);
                m_stateSub->setText(why);
            }
            emit statusLoaded(false);
            return;
        }
        showStatus(d);
        m_stack->setCurrentIndex(1);
        emit statusLoaded(true);
    });
}

void StarlinkView::showStatus(const QJsonObject &s)
{
    const ThemeTokens &t = Theme::tokens();
    m_status = s;

    const QJsonObject outage = s.value(u"outage").toObject();
    const bool down = !outage.isEmpty();
    setChip(m_state, stateText(s), down ? t.bad : t.good);
    QString sub = s.value(u"dish").toString();
    if (down)
        sub = tr("for %1").arg(seconds(num(outage, "duration_s"))) + QStringLiteral("  ·  ") + sub;
    m_stateSub->setText(sub);
    const double age = num(s, "cached_age_s");
    m_updated->setText(std::isnan(age) ? tr("live") : tr("cached %1 s ago").arg(age, 0, 'f', 0));

    QStringList alerts;
    for (const QJsonValue &a : s.value(u"alerts").toArray())
        alerts << alertText(a.toString());
    m_alerts->setText(alerts.isEmpty() ? QString() : tr("Alerts: %1").arg(alerts.join(QStringLiteral(", "))));
    m_alerts->setStyleSheet(alerts.isEmpty() ? QString() : QStringLiteral("color:%1").arg(Theme::css(t.warn)));
    m_alerts->setVisible(!alerts.isEmpty());

    const double lat = num(s, "pop_ping_latency_ms");
    m_latency->setValue(std::isnan(lat) ? QStringLiteral("—") : QString::number(lat, 'f', 0), QStringLiteral("ms"),
                        lat > 100 ? t.warn : QColor());
    const double drop = num(s, "pop_ping_drop_rate") * 100;
    m_drop->setValue(QString::number(drop, 'f', drop < 10 ? 2 : 1), QStringLiteral("%"), drop > 2 ? t.warn : QColor());
    m_down->setValue(Format::bitrate(num(s, "downlink_throughput_bps")));
    m_up->setValue(Format::bitrate(num(s, "uplink_throughput_bps")));

    const QJsonObject ob = s.value(u"obstruction").toObject();
    const double frac = num(ob, "fraction_obstructed") * 100;
    m_obstructed->setValue(QString::number(frac, 'f', 2), QStringLiteral("%"), frac > 1 ? t.warn : QColor());
    m_obstructed->setSub(ob.value(u"currently_obstructed").toBool() ? tr("obstructed right now") : tr("clear now"),
                         ob.value(u"currently_obstructed").toBool() ? t.bad : t.muted);
    m_obstructed->setProgress(int(qBound(0.0, frac * 10, 100.0)), frac > 1 ? t.warn : t.good);

    m_uptime->setValue(seconds(num(s, "uptime_s")));
    const QJsonObject gps = s.value(u"gps").toObject();
    m_gps->setValue(gps.value(u"valid").toBool() ? QString::number(gps.value(u"sats").toInt()) : tr("no fix"),
                    gps.value(u"valid").toBool() ? tr("sats") : QString());
    m_pointing->setValue(QStringLiteral("%1° / %2°")
                             .arg(num(s, "boresight_azimuth_deg"), 0, 'f', 1)
                             .arg(num(s, "boresight_elevation_deg"), 0, 'f', 1));

    const QJsonObject dev = s.value(u"device").toObject();
    const QList<QPair<QString, QString>> rows{
        {tr("ID"), dev.value(u"id").toString()},
        {tr("Hardware"), dev.value(u"hardware_version").toString()},
        {tr("Software"), dev.value(u"software_version").toString()},
        {tr("Country"), dev.value(u"country_code").toString()},
        {tr("Boot count"), QString::number(dev.value(u"bootcount").toInt())},
        {tr("Ethernet"), s.value(u"eth_speed_mbps").toInt() ? tr("%1 Mbit/s").arg(s.value(u"eth_speed_mbps").toInt())
                                                              : QStringLiteral("—")},
        {tr("Service class"), Format::humanizeKey(s.value(u"class_of_service").toString().toLower())},
        {tr("Mobility"), Format::humanizeKey(s.value(u"mobility_class").toString().toLower())},
        {tr("Software update"), Format::humanizeKey(s.value(u"software_update_state").toString().toLower())},
        {tr("SNR above noise floor"), s.value(u"is_snr_above_noise_floor").toBool() ? tr("yes") : tr("no")},
        {tr("Stowed"), s.value(u"stow_requested").toBool() ? tr("yes") : tr("no")},
    };
    m_device->setRowCount(0);
    for (int i = 0; i < rows.size(); ++i)
        setRow(m_device, i, {rows.at(i).first, rows.at(i).second});
    m_stowBtn->setText(s.value(u"stow_requested").toBool() ? tr("Unstow") : tr("Stow"));
}

void StarlinkView::loadHistory()
{
    m_client->get(kHistory, this, [this](const ApiResult &r) {
        const QJsonObject d = r.data.toObject();
        if (!r.ok || !d.value(u"ok").toBool()) {
            emit historyLoaded(false);
            return;
        }
        const QJsonArray lat = d.value(u"pop_ping_latency_ms").toArray();
        const QJsonArray down = d.value(u"downlink_throughput_bps").toArray();
        const QJsonArray up = d.value(u"uplink_throughput_bps").toArray();
        const auto at = [](const QJsonArray &a, int i) {
            const QJsonValue v = a.at(i);
            return v.isDouble() ? v.toDouble() : std::nan("");
        };
        m_latencyGraph->clear();
        m_rateGraph->clear();
        for (int i = 0; i < lat.size(); ++i) {
            m_latencyGraph->addSample({at(lat, i)});
            m_rateGraph->addSample({at(down, i), at(up, i)});
        }
        m_historySamples = int(lat.size());
        emit historyLoaded(true);
    });
}

void StarlinkView::loadMap()
{
    m_client->get(kMap, this, [this](const ApiResult &r) {
        const QJsonObject d = r.data.toObject();
        if (!r.ok || !d.value(u"ok").toBool()) {
            emit mapLoaded(false);
            return;
        }
        const QJsonArray a = d.value(u"snr").toArray();
        QVector<float> snr;
        snr.reserve(a.size());
        for (const QJsonValue &v : a)
            snr.append(float(v.toDouble(-1)));
        m_map->setMap(d.value(u"rows").toInt(), d.value(u"cols").toInt(), snr);
        m_mapInfo->setText(tr("Sky seen by the dish: zenith in the centre, horizon at the edge "
                              "(min. elevation %1°). Green = clear, red = obstructed, grey = no data yet.")
                               .arg(num(d, "min_elevation_deg"), 0, 'f', 0));
        emit mapLoaded(true);
    });
}

void StarlinkView::loadEvents()
{
    m_client->get(kEvents, this, [this](const ApiResult &r) {
        if (!r.ok)
            return;
        const ThemeTokens &t = Theme::tokens();
        const QJsonObject d = r.data.toObject();
        const QJsonArray list = d.value(u"events").toArray();
        const bool monitor = d.value(u"monitor").toBool(true);
        m_eventsHint->setText(monitor ? QString()
                                      : tr("The monitor service on the router is off: enable it in Settings to "
                                           "record outages, alerts and reachability."));
        m_eventsHint->setVisible(!monitor);
        m_events->setRowCount(0);
        for (int i = 0; i < list.size(); ++i) {
            const QJsonObject e = list.at(i).toObject();
            const QString ev = e.value(u"event").toString();
            const QColor c = ev.contains(QLatin1String("unreachable")) || ev == QLatin1String("outage_start")
                                     || ev == QLatin1String("alert_on")
                                 ? t.bad
                             : ev.contains(QLatin1String("reachable")) || ev == QLatin1String("outage_end")
                                     || ev == QLatin1String("alert_off")
                                 ? t.good
                                 : QColor();
            setRow(m_events, i,
                   {QDateTime::fromSecsSinceEpoch(qint64(JsonUtil::number(e.value(u"ts"))))
                        .toString(QStringLiteral("yyyy-MM-dd HH:mm:ss")),
                    Format::humanizeKey(ev), e.value(u"detail").toString()},
                   c);
        }
        emit eventsLoaded(int(list.size()));
    });
}

void StarlinkView::runAction(const QString &action, bool confirm)
{
    if (confirm) {
        QString q;
        if (action == QLatin1String("reboot"))
            q = tr("Reboot the Starlink dish? The internet connection drops for a few minutes.");
        else if (action == QLatin1String("stow"))
            q = tr("Stow the dish (flat, for transport)? The internet connection stops until it is unstowed.");
        if (!q.isEmpty() && QMessageBox::question(this, tr("Starlink"), q) != QMessageBox::Yes)
            return;
    }
    m_client->post(kActions + action, QJsonObject{{"data", QJsonObject{}}}, this, [this, action](const ApiResult &r) {
        const QJsonObject d = r.data.toObject();
        const bool ok = r.ok && d.value(u"ok").toBool();
        const QString msg = !r.ok ? r.error : d.value(u"error").toString();
        emit actionFinished(action, ok, msg);
        if (!ok)
            QMessageBox::warning(this, tr("Starlink"), tr("%1 failed: %2").arg(action, msg));
        QTimer::singleShot(1500, this, &StarlinkView::loadStatus);
    });
}

void StarlinkView::openSettings()
{
    auto *dlg = new QDialog(this);
    dlg->setAttribute(Qt::WA_DeleteOnClose);
    dlg->setWindowTitle(tr("Starlink extension settings"));
    auto *form = new QFormLayout(dlg);
    auto *host = new QLineEdit(dlg);
    auto *port = new QSpinBox(dlg);
    port->setRange(1, 65535);
    auto *timeout = new QSpinBox(dlg);
    timeout->setRange(1, 30);
    timeout->setSuffix(tr(" s"));
    auto *web = new QCheckBox(tr("Use gRPC-Web (port 9201) instead of gRPC"), dlg);
    auto *monitor = new QCheckBox(tr("Background monitor on the router (event log)"), dlg);
    auto *interval = new QSpinBox(dlg);
    interval->setRange(2, 3600);
    interval->setSuffix(tr(" s"));
    auto *sms = new QLineEdit(dlg);
    sms->setPlaceholderText(tr("empty = no SMS"));
    auto *smsEvents = new QLineEdit(dlg);
    auto *hook = new QLineEdit(dlg);
    hook->setPlaceholderText(QStringLiteral("/root/starlink-hook.sh"));
    form->addRow(tr("Dish address"), host);
    form->addRow(tr("Port"), port);
    form->addRow(tr("Timeout"), timeout);
    form->addRow(QString(), web);
    form->addRow(QString(), monitor);
    form->addRow(tr("Poll interval"), interval);
    form->addRow(tr("SMS to"), sms);
    form->addRow(tr("SMS events"), smsEvents);
    form->addRow(tr("Hook script"), hook);
    auto *status = makeLabel(tr("Loading…"), QStringLiteral("Muted"), dlg);
    status->setWordWrap(true);
    form->addRow(status);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, dlg);
    buttons->button(QDialogButtonBox::Save)->setEnabled(false);
    form->addRow(buttons);
    connect(buttons, &QDialogButtonBox::rejected, dlg, &QDialog::reject);

    m_client->get(kConfig, dlg, [=](const ApiResult &r) {
        if (!r.ok) {
            status->setText(tr("Could not load the settings: %1").arg(r.error));
            return;
        }
        const QJsonObject c = r.data.toObject();
        host->setText(c.value(u"host").toString(QStringLiteral("192.168.100.1")));
        port->setValue(c.value(u"port").toString(QStringLiteral("9200")).toInt());
        timeout->setValue(c.value(u"timeout").toString(QStringLiteral("3")).toInt());
        web->setChecked(c.value(u"web").toString() == QLatin1String("1"));
        monitor->setChecked(c.value(u"monitor").toString(QStringLiteral("1")) != QLatin1String("0"));
        interval->setValue(c.value(u"interval").toString(QStringLiteral("10")).toInt());
        sms->setText(c.value(u"sms_number").toString());
        smsEvents->setText(c.value(u"sms_events").toString(QStringLiteral("outage_start dish_unreachable")));
        hook->setText(c.value(u"hook").toString());
        status->setText(tr("Stored in /etc/config/starlink on the router."));
        buttons->button(QDialogButtonBox::Save)->setEnabled(true);
    });
    connect(buttons, &QDialogButtonBox::accepted, dlg, [=] {
        const QJsonObject data{
            {"host", host->text().trimmed()},
            {"port", QString::number(port->value())},
            {"timeout", QString::number(timeout->value())},
            {"web", web->isChecked() ? "1" : "0"},
            {"monitor", monitor->isChecked() ? "1" : "0"},
            {"interval", QString::number(interval->value())},
            {"sms_number", sms->text().trimmed()},
            {"sms_events", smsEvents->text().trimmed()},
            {"hook", hook->text().trimmed()},
        };
        buttons->setEnabled(false);
        status->setText(tr("Saving…"));
        m_client->request("PUT", kConfig, QJsonObject{{"data", data}}, dlg, [=](const ApiResult &r) {
            buttons->setEnabled(true);
            if (!r.ok) {
                status->setText(tr("Not saved: %1").arg(r.error));
                return;
            }
            dlg->accept();
            refresh();
        });
    });
    dlg->open();
}
