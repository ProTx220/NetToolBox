#include "ApiExplorer.h"
#include "Icons.h"
#include "JsonTableView.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "api/RutosClient.h"

#include <QComboBox>
#include <QFontDatabase>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QRegularExpression>
#include <QShortcut>
#include <QTabBar>
#include <QSplitter>
#include <QSyntaxHighlighter>
#include <QTabWidget>
#include <QVBoxLayout>

namespace {
class JsonHighlighter : public QSyntaxHighlighter
{
public:
    explicit JsonHighlighter(QTextDocument *doc)
        : QSyntaxHighlighter(doc)
    {
        const ThemeTokens &t = Theme::tokens();
        m_key.setForeground(t.chart1);
        m_string.setForeground(t.good);
        m_number.setForeground(t.chart3);
        m_literal.setForeground(t.warn);
        m_punct.setForeground(t.muted);
    }

protected:
    void highlightBlock(const QString &text) override
    {
        static const QRegularExpression punct(QStringLiteral(R"([{}\[\],:])"));
        static const QRegularExpression number(QStringLiteral(R"(-?\b\d+(\.\d+)?([eE][+-]?\d+)?\b)"));
        static const QRegularExpression literal(QStringLiteral(R"(\b(true|false|null)\b)"));
        static const QRegularExpression string(QStringLiteral(R"("(?:[^"\\]|\\.)*")"));
        auto apply = [&](const QRegularExpression &re, const QTextCharFormat &f) {
            auto it = re.globalMatch(text);
            while (it.hasNext()) {
                const auto m = it.next();
                setFormat(int(m.capturedStart()), int(m.capturedLength()), f);
            }
        };
        apply(punct, m_punct);
        apply(number, m_number);
        apply(literal, m_literal);
        auto it = string.globalMatch(text);
        while (it.hasNext()) {
            const auto m = it.next();
            // A string followed by ':' is a key.
            qsizetype after = m.capturedEnd();
            while (after < text.size() && text.at(after).isSpace())
                ++after;
            const bool isKey = after < text.size() && text.at(after) == u':';
            setFormat(int(m.capturedStart()), int(m.capturedLength()), isKey ? m_key : m_string);
        }
    }

private:
    QTextCharFormat m_key, m_string, m_number, m_literal, m_punct;
};
} // namespace

ApiExplorer::ApiExplorer(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 18, 20, 20);
    root->setSpacing(12);

    // Request card
    auto *req = new Card(tr("Request"), QStringLiteral("code"), this);
    auto *line = new QHBoxLayout;
    line->setSpacing(8);
    m_method = new QComboBox(req);
    m_method->addItems({"GET", "POST", "PUT", "DELETE"});
    m_method->setFixedWidth(96);
    m_path = new QComboBox(req);
    m_path->setEditable(true);
    for (const char *ep : Endpoints::Known)
        m_path->addItem(QLatin1String(ep));
    m_path->setCurrentText(QLatin1String(Endpoints::DeviceStatus));
    m_send = new QPushButton(Icons::get(QStringLiteral("send"), t.primaryText), tr("Send"), req);
    m_send->setObjectName(QStringLiteral("Primary"));
    m_send->setDefault(true);
    line->addWidget(m_method);
    line->addWidget(m_path, 1);
    line->addWidget(m_send);
    req->body()->addLayout(line);

    const QFont mono = QFontDatabase::systemFont(QFontDatabase::FixedFont);
    m_body = new QPlainTextEdit(req);
    m_body->setFont(mono);
    m_body->setPlaceholderText(tr("JSON body for POST / PUT, e.g. {\"data\": {...}}"));
    m_body->setFixedHeight(80);
    m_body->setVisible(false);
    new JsonHighlighter(m_body->document());
    req->body()->addWidget(m_body);
    root->addWidget(req);

    // Response card
    auto *resp = new Card(tr("Response"), QStringLiteral("list"), this);
    m_statusChip = makeChip(QString(), {}, resp);
    m_statusChip->hide();
    m_status = makeLabel(tr("Pick an endpoint and press Send."), QStringLiteral("Muted"), resp);
    m_status->setTextInteractionFlags(Qt::TextSelectableByMouse);
    resp->header()->insertWidget(resp->header()->count() - 1, m_statusChip);
    resp->header()->addWidget(m_status);

    auto *tabs = new QTabWidget(resp);
    tabs->setDocumentMode(true);
    tabs->tabBar()->setExpanding(false);
    m_json = new QPlainTextEdit(tabs);
    m_json->setReadOnly(true);
    m_json->setPlaceholderText(tr("The response will appear here.\n\nTip: Ctrl+Enter sends the request."));
    m_json->setFont(mono);
    m_json->setFrameShape(QFrame::NoFrame);
    m_json->setStyleSheet(QStringLiteral("QPlainTextEdit { border: none; background: transparent; }"));
    new JsonHighlighter(m_json->document());
    m_table = new JsonTableView(client, QString(), tabs);
    m_table->setEmbedded(true);
    tabs->addTab(m_json, tr("JSON"));
    tabs->addTab(m_table, tr("Table"));
    resp->body()->addWidget(tabs);
    root->addWidget(resp, 1);

    connect(m_send, &QPushButton::clicked, this, &ApiExplorer::send);
    connect(m_path->lineEdit(), &QLineEdit::returnPressed, this, &ApiExplorer::send);
    connect(m_method, &QComboBox::currentTextChanged, this, &ApiExplorer::updateMethodColor);
    for (const char *seq : {"Ctrl+Return", "Ctrl+Enter"})
        connect(new QShortcut(QKeySequence(QLatin1String(seq)), this), &QShortcut::activated, this,
                &ApiExplorer::send);
    updateMethodColor();
}

void ApiExplorer::updateMethodColor()
{
    const ThemeTokens &t = Theme::tokens();
    const QString m = m_method->currentText();
    const QColor c = m == QLatin1String("GET")    ? t.chart1
                     : m == QLatin1String("POST") ? t.good
                     : m == QLatin1String("PUT")  ? t.warn
                                                  : t.bad;
    m_method->setStyleSheet(QStringLiteral("QComboBox { color: %1; font-weight: 700; }").arg(Theme::css(c)));
    m_body->setVisible(m != QLatin1String("GET"));
}

void ApiExplorer::send()
{
    const ThemeTokens &t = Theme::tokens();
    const QByteArray method = m_method->currentText().toLatin1();
    const QString path = m_path->currentText().trimmed();
    if (path.isEmpty())
        return;

    QJsonValue body;
    const QString text = m_body->toPlainText().trimmed();
    if (method != "GET" && !text.isEmpty()) {
        QJsonParseError pe{};
        const QJsonDocument doc = QJsonDocument::fromJson(text.toUtf8(), &pe);
        if (doc.isNull()) {
            m_status->setText(tr("Body is not valid JSON: %1").arg(pe.errorString()));
            return;
        }
        body = doc.isObject() ? QJsonValue(doc.object()) : QJsonValue(doc.array());
    }
    if (method != "GET"
        && QMessageBox::question(this, tr("Confirm"),
                                 tr("%1 %2 can change the router configuration. Send it?")
                                     .arg(QString::fromLatin1(method), path))
               != QMessageBox::Yes)
        return;

    m_send->setEnabled(false);
    m_status->setText(tr("Sending…"));
    m_client->request(method, path, body, this, [this, t](const ApiResult &r) {
        m_send->setEnabled(true);
        setChip(m_statusChip, QString::number(r.httpStatus), r.ok ? t.good : t.bad);
        m_statusChip->show();
        m_status->setText(r.ok ? tr("%1 ms").arg(r.elapsedMs) : tr("%1 ms · %2").arg(r.elapsedMs).arg(r.error));
        const QJsonDocument doc = QJsonDocument::fromJson(r.raw);
        m_json->setPlainText(doc.isNull() ? QString::fromUtf8(r.raw)
                                          : QString::fromUtf8(doc.toJson(QJsonDocument::Indented)));
        m_table->setData(r.data);
    });
}
