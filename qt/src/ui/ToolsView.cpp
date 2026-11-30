#include "ToolsView.h"
#include "Icons.h"
#include "SignalGraph.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/JsonUtil.h"

#include <QApplication>
#include <QClipboard>
#include <QComboBox>
#include <QDateTime>
#include <QFontDatabase>
#include <QHBoxLayout>
#include <QJsonObject>
#include <QKeyEvent>
#include <QLabel>
#include <QLineEdit>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QRegularExpression>
#include <QScrollBar>
#include <QSettings>
#include <QSpinBox>
#include <QTabBar>
#include <QTextCharFormat>
#include <QTextCursor>
#include <QTime>
#include <QTimer>
#include <QToolButton>
#include <QVBoxLayout>

#include <cmath>

namespace {
const char *kHistoryKey = "tools/hosts";
constexpr int kHistoryMax = 15;

QString endpointFor(ToolsView::Tool tool)
{
    return QStringLiteral("/api/diagnostics/actions/") + ToolsView::toolName(tool);
}
} // namespace

QString ToolsView::toolName(Tool tool)
{
    switch (tool) {
    case Ping:
        return QStringLiteral("ping");
    case Traceroute:
        return QStringLiteral("traceroute");
    case Lookup:
        return QStringLiteral("nslookup");
    }
    return {};
}

ToolsView::PingStats ToolsView::parsePing(const QString &output)
{
    PingStats s;
    static const QRegularExpression time(QStringLiteral(R"(time[=<]\s*([\d.]+)\s*ms)"));
    static const QRegularExpression counts(
        QStringLiteral(R"((\d+)\s+packets transmitted,\s*(\d+)\s+(?:packets\s+)?received)"));
    static const QRegularExpression rtt(QStringLiteral(R"(=\s*([\d.]+)/([\d.]+)/([\d.]+))"));
    for (auto it = time.globalMatch(output); it.hasNext();)
        s.times << it.next().captured(1).toDouble();
    if (const auto m = counts.match(output); m.hasMatch()) {
        s.sent = m.captured(1).toInt();
        s.received = m.captured(2).toInt();
    }
    if (const auto m = rtt.match(output); m.hasMatch()) {
        s.min = m.captured(1).toDouble();
        s.avg = m.captured(2).toDouble();
        s.max = m.captured(3).toDouble();
    } else if (!s.times.isEmpty()) {
        double sum = 0;
        s.min = s.max = s.times.first();
        for (double t : std::as_const(s.times)) {
            s.min = qMin(s.min, t);
            s.max = qMax(s.max, t);
            sum += t;
        }
        s.avg = sum / s.times.size();
    }
    if (s.sent < 0 && !s.times.isEmpty()) // no summary line (cut output): count the replies
        s.sent = s.received = int(s.times.size());
    return s;
}

ToolsView::ToolsView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 20);
    root->setSpacing(12);

    // --- Command card: tool · host · protocol · repeat · start
    auto *cmd = new Card(QString(), QString(), this);
    auto *seg = new QFrame(cmd);
    seg->setObjectName(QStringLiteral("SegmentedFrame"));
    auto *segL = new QHBoxLayout(seg);
    segL->setContentsMargins(0, 0, 0, 0);
    m_tabs = new QTabBar(seg);
    m_tabs->setObjectName(QStringLiteral("Segmented"));
    m_tabs->setDrawBase(false);
    m_tabs->setExpanding(false);
    m_tabs->addTab(Icons::get(QStringLiteral("activity"), t.muted), tr("Ping"));
    m_tabs->addTab(Icons::get(QStringLiteral("route"), t.muted), tr("Traceroute"));
    m_tabs->addTab(Icons::get(QStringLiteral("globe"), t.muted), tr("NS lookup"));
    segL->addWidget(m_tabs);
    auto *top = new QHBoxLayout;
    top->addWidget(seg);
    top->addStretch();
    auto *where = makeLabel(tr("Runs on the router"), QStringLiteral("Muted"), cmd);
    where->setToolTip(tr("The router sends the packets, so this shows what the router itself can reach."));
    top->addWidget(where);
    cmd->body()->addLayout(top);

    auto *row = new QHBoxLayout;
    row->setSpacing(8);
    m_host = new QComboBox(cmd);
    m_host->setEditable(true);
    m_host->setInsertPolicy(QComboBox::NoInsert);
    m_host->setMinimumWidth(220);
    m_host->lineEdit()->setPlaceholderText(tr("Address or host name, e.g. 8.8.8.8"));
    m_host->lineEdit()->setClearButtonEnabled(true);
    m_host->addItems(QSettings().value(QLatin1String(kHistoryKey)).toStringList());
    m_host->setCurrentIndex(-1);
    m_host->setEditText(QString());
    m_proto = new QComboBox(cmd);
    m_proto->addItem(QStringLiteral("IPv4"), QStringLiteral("ipv4"));
    m_proto->addItem(QStringLiteral("IPv6"), QStringLiteral("ipv6"));
    m_repeat = new QToolButton(cmd);
    m_repeat->setText(tr("Repeat"));
    m_repeat->setIcon(Icons::get(QStringLiteral("refresh")));
    m_repeat->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_repeat->setCheckable(true);
    m_repeat->setToolTip(tr("Keep pinging until Stop (like WinBox ping)"));
    m_interval = new QSpinBox(cmd);
    m_interval->setRange(1, 300);
    m_interval->setValue(2);
    m_interval->setSuffix(tr(" s"));
    m_interval->setToolTip(tr("Pause between runs"));
    m_interval->setFixedWidth(68);
    m_startBtn = new QPushButton(tr("Start"), cmd);
    m_startBtn->setObjectName(QStringLiteral("Primary"));
    m_startBtn->setIcon(Icons::get(QStringLiteral("send"), t.primaryText));
    m_startBtn->setDefault(true);
    row->addWidget(m_host, 1);
    row->addWidget(m_proto);
    row->addWidget(m_repeat);
    row->addWidget(m_interval);
    row->addWidget(m_startBtn);
    cmd->body()->addLayout(row);

    m_status = makeLabel(QString(), QStringLiteral("Muted"), cmd);
    cmd->body()->addWidget(m_status);
    root->addWidget(cmd);

    // --- Ping summary + reply time graph
    m_statsRow = new QWidget(this);
    auto *stats = new QHBoxLayout(m_statsRow);
    stats->setContentsMargins(0, 0, 0, 0);
    stats->setSpacing(8);
    m_sentChip = makeChip(QString(), {}, m_statsRow);
    m_lossChip = makeChip(QString(), {}, m_statsRow);
    m_rttChip = makeChip(QString(), {}, m_statsRow);
    stats->addWidget(m_sentChip);
    stats->addWidget(m_lossChip);
    stats->addWidget(m_rttChip);
    stats->addStretch();
    root->addWidget(m_statsRow);

    auto *graphCard = new Card(tr("Reply time"), QStringLiteral("activity"), this);
    m_graphCard = graphCard;
    m_graph = new SignalGraph(graphCard);
    m_graph->addSeries(tr("RTT"), t.chart1, 0, 100, QStringLiteral("ms"));
    m_graph->setAutoScale(true, 10);
    m_graph->setValueFormatter([](double v) { return QStringLiteral("%1 ms").arg(v, 0, 'f', v < 10 ? 1 : 0); });
    m_graph->setSampleInterval(1);
    m_graph->setFixedHeight(130); // the output below gets the rest of the window
    graphCard->body()->addWidget(m_graph);
    root->addWidget(graphCard);

    // --- Output
    auto *outCard = new Card(tr("Output"), QStringLiteral("terminal"), this);
    auto *copyBtn = new QToolButton(outCard);
    copyBtn->setIcon(Icons::get(QStringLiteral("copy")));
    copyBtn->setToolTip(tr("Copy the output"));
    auto *clearBtn = new QToolButton(outCard);
    clearBtn->setIcon(Icons::get(QStringLiteral("trash")));
    clearBtn->setToolTip(tr("Clear"));
    outCard->header()->addWidget(copyBtn);
    outCard->header()->addWidget(clearBtn);
    m_out = new QPlainTextEdit(outCard);
    m_out->setReadOnly(true);
    m_out->setFont(QFontDatabase::systemFont(QFontDatabase::FixedFont));
    m_out->setLineWrapMode(QPlainTextEdit::NoWrap);
    m_out->setPlaceholderText(tr("Enter an address and press Start."));
    m_out->setMaximumBlockCount(5000);
    outCard->body()->addWidget(m_out);
    root->addWidget(outCard, 1);

    m_next = new QTimer(this);
    m_next->setSingleShot(true);
    connect(m_next, &QTimer::timeout, this, &ToolsView::runOnce);
    m_tick = new QTimer(this);
    m_tick->setInterval(1000);
    connect(m_tick, &QTimer::timeout, this, [this] {
        if (m_inFlight)
            m_status->setText(tr("Running %1 %2…  %3 s")
                                  .arg(toolName(m_tool), m_host->currentText().trimmed())
                                  .arg((QDateTime::currentMSecsSinceEpoch() - m_startedMs) / 1000));
    });

    connect(m_tabs, &QTabBar::currentChanged, this, [this](int i) { setTool(Tool(i)); });
    connect(m_startBtn, &QPushButton::clicked, this, [this] {
        if (m_repeating)
            stop();
        else
            start();
    });
    connect(m_host->lineEdit(), &QLineEdit::returnPressed, this, [this] {
        if (!m_repeating)
            start();
    });
    connect(m_host, &QComboBox::editTextChanged, this, &ToolsView::updateButtons);
    connect(m_repeat, &QToolButton::toggled, this, [this](bool on) {
        m_interval->setEnabled(on);
        if (!on && m_repeating)
            stop();
    });
    connect(copyBtn, &QToolButton::clicked, this, [this] { QApplication::clipboard()->setText(m_out->toPlainText()); });
    connect(clearBtn, &QToolButton::clicked, m_out, &QPlainTextEdit::clear);

    m_interval->setEnabled(false);
    setTool(Ping);
    updateStats();
}

void ToolsView::setTool(Tool tool)
{
    if (m_repeating)
        stop();
    m_tool = tool;
    if (m_tabs->currentIndex() != int(tool)) {
        const QSignalBlocker b(m_tabs);
        m_tabs->setCurrentIndex(int(tool));
    }
    m_proto->setVisible(tool != Lookup);
    m_repeat->setVisible(tool == Ping);
    m_interval->setVisible(tool == Ping);
    m_statsRow->setVisible(tool == Ping);
    m_graphCard->setVisible(tool == Ping);
    m_status->clear();
    updateButtons();
}

void ToolsView::run(const QString &tool, const QString &host)
{
    const Tool t = tool == QLatin1String("traceroute") ? Traceroute
                   : tool == QLatin1String("nslookup") ? Lookup
                                                       : Ping;
    setTool(t);
    m_host->setEditText(host);
    start();
}

QString ToolsView::output() const
{
    return m_out->toPlainText();
}

void ToolsView::updateButtons()
{
    const bool hasHost = !m_host->currentText().trimmed().isEmpty();
    m_startBtn->setText(m_repeating ? tr("Stop") : tr("Start"));
    m_startBtn->setIcon(Icons::get(m_repeating ? QStringLiteral("stop") : QStringLiteral("send"),
                                   Theme::tokens().primaryText));
    m_startBtn->setEnabled(m_repeating || (hasHost && !m_inFlight));
    m_tabs->setEnabled(!m_inFlight || m_repeating);
}

void ToolsView::start()
{
    const QString host = m_host->currentText().trimmed();
    if (host.isEmpty() || m_inFlight)
        return;
    rememberHost(host);
    m_out->clear();
    m_graph->clear();
    m_sent = m_received = m_runs = 0;
    m_min = m_max = -1;
    m_sum = 0;
    m_repeating = m_tool == Ping && m_repeat->isChecked();
    updateStats();
    runOnce();
}

void ToolsView::stop()
{
    m_repeating = false;
    m_next->stop();
    if (!m_inFlight)
        m_status->setText(tr("Stopped"));
    updateButtons();
}

void ToolsView::runOnce()
{
    if (!m_client || m_inFlight)
        return;
    const QString host = m_host->currentText().trimmed();
    if (host.isEmpty())
        return;
    QJsonObject data{{QStringLiteral("host"), host}};
    if (m_tool != Lookup)
        data.insert(QStringLiteral("proto"), m_proto->currentData().toString());
    const Tool tool = m_tool;
    m_inFlight = true;
    m_startedMs = QDateTime::currentMSecsSinceEpoch();
    m_tick->start();
    m_status->setText(tr("Running %1 %2…").arg(toolName(tool), host));
    updateButtons();
    appendText(QStringLiteral("%1  %2 %3%4")
                   .arg(QTime::currentTime().toString(QStringLiteral("HH:mm:ss")), toolName(tool), host,
                        tool == Lookup ? QString() : QStringLiteral(" (%1)").arg(m_proto->currentText())),
               Theme::tokens().muted, true);
    m_client->post(endpointFor(tool), QJsonObject{{QStringLiteral("data"), data}}, this,
                   [this, tool, host](const ApiResult &r) { onResult(tool, host, r); });
}

void ToolsView::onResult(Tool tool, const QString &host, const ApiResult &r)
{
    const ThemeTokens &t = Theme::tokens();
    m_inFlight = false;
    m_tick->stop();
    const qint64 secs = (QDateTime::currentMSecsSinceEpoch() - m_startedMs) / 1000;

    if (!r.ok) {
        const QString why = (r.errorCode == 122 || r.httpStatus == 404)
                                ? tr("This router has no %1 endpoint (firmware without the diagnostics API).")
                                      .arg(endpointFor(tool))
                                : r.error;
        appendText(why, t.bad);
        m_status->setText(tr("Failed"));
        m_repeating = false;
        updateButtons();
        emit finished(false);
        return;
    }

    QString text;
    const QJsonValue d = r.data;
    if (d.isObject() && d.toObject().contains(QStringLiteral("response")))
        text = JsonUtil::text(d.toObject().value(QStringLiteral("response")));
    else if (d.isString())
        text = d.toString();
    else
        text = JsonUtil::pretty(d);
    text.replace(QLatin1String("\r\n"), QLatin1String("\n"));
    while (text.endsWith(u'\n'))
        text.chop(1);
    appendText(text.isEmpty() ? tr("(no output)") : text);

    ++m_runs;
    if (tool == Ping) {
        const PingStats s = parsePing(text);
        for (double ms : s.times) {
            m_graph->addSample({ms});
            m_min = m_min < 0 ? ms : qMin(m_min, ms);
            m_max = qMax(m_max, ms);
            m_sum += ms;
        }
        if (s.sent > 0) {
            for (int i = 0; i < s.sent - s.received; ++i)
                m_graph->addSample({std::nan("")}); // a gap for every lost packet
            m_sent += s.sent;
            m_received += s.received;
        }
        updateStats();
    }

    if (m_repeating) {
        m_status->setText(tr("Run %1 done · next in %2 s").arg(m_runs).arg(m_interval->value()));
        m_next->start(m_interval->value() * 1000);
    } else {
        m_status->setText(tr("Done in %1 s").arg(secs));
    }
    updateButtons();
    Q_UNUSED(host);
    emit finished(true);
}

void ToolsView::updateStats()
{
    const ThemeTokens &t = Theme::tokens();
    if (m_sent <= 0) {
        setChip(m_sentChip, tr("Sent —"));
        setChip(m_lossChip, tr("Loss —"));
        setChip(m_rttChip, tr("RTT —"));
        return;
    }
    const double loss = 100.0 * (m_sent - m_received) / m_sent;
    setChip(m_sentChip, tr("Sent %1 · received %2").arg(m_sent).arg(m_received));
    setChip(m_lossChip, tr("Loss %1%").arg(loss, 0, 'f', loss > 0 && loss < 10 ? 1 : 0),
            loss == 0 ? t.good : loss < 20 ? t.warn : t.bad);
    if (m_received > 0 && m_min >= 0) {
        const double avg = m_sum / qMax(1, m_received);
        setChip(m_rttChip, tr("RTT min %1 · avg %2 · max %3 ms")
                               .arg(m_min, 0, 'f', 1)
                               .arg(avg, 0, 'f', 1)
                               .arg(m_max, 0, 'f', 1),
                avg < 80 ? t.good : avg < 250 ? t.warn : t.bad);
    } else {
        setChip(m_rttChip, tr("No replies"), t.bad);
    }
}

void ToolsView::appendText(const QString &text, const QColor &color, bool bold)
{
    QTextCursor c(m_out->document());
    c.movePosition(QTextCursor::End);
    if (!m_out->document()->isEmpty())
        c.insertBlock();
    QTextCharFormat f;
    if (color.isValid())
        f.setForeground(color);
    f.setFontWeight(bold ? QFont::Medium : QFont::Normal);
    c.setBlockCharFormat(f);
    c.insertText(text, f);
    m_out->verticalScrollBar()->setValue(m_out->verticalScrollBar()->maximum());
}

void ToolsView::rememberHost(const QString &host)
{
    QSettings s;
    QStringList hist = s.value(QLatin1String(kHistoryKey)).toStringList();
    hist.removeAll(host);
    hist.prepend(host);
    while (hist.size() > kHistoryMax)
        hist.removeLast();
    s.setValue(QLatin1String(kHistoryKey), hist);
    const QSignalBlocker b(m_host);
    m_host->clear();
    m_host->addItems(hist);
    m_host->setCurrentIndex(0);
}
