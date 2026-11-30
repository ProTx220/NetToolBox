#include "MessagesView.h"
#include "Icons.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Endpoints.h"
#include "api/RutosClient.h"
#include "core/JsonUtil.h"

#include <QApplication>
#include <QClipboard>
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMenu>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPushButton>
#include <QRegularExpression>
#include <QRegularExpressionValidator>
#include <QSortFilterProxyModel>
#include <QSplitter>
#include <QStackedWidget>
#include <QStandardItemModel>
#include <QTableView>
#include <QTextBrowser>
#include <QTimer>
#include <QToolButton>
#include <QUrl>
#include <QVBoxLayout>

#include <algorithm>
#include <memory>

namespace {
constexpr int ModemRole = Qt::UserRole + 1;
constexpr int IdRole = Qt::UserRole + 2;
constexpr int SortRole = Qt::UserRole + 3;
enum Col { ColDate, ColFrom, ColModem, ColStatus, ColText, ColCount };

const QString kGsmBasic = QStringLiteral(
    "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨ"
    "ΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡"
    "ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà");
const QString kGsmExt = QStringLiteral("^{}\\[~]|€\f");

// "New message" dialog: modem · number · text with a live SMS counter.
class ComposeDialog : public QDialog
{
public:
    ComposeDialog(RutosClient *client, MessagesView *view, const QString &number, const QString &modem, QWidget *parent)
        : QDialog(parent)
        , m_view(view)
    {
        setWindowTitle(tr("New message"));
        setMinimumWidth(440);
        auto *v = new QVBoxLayout(this);
        auto *form = new QFormLayout;
        m_modem = new QComboBox(this);
        m_modem->addItem(modem.isEmpty() ? tr("Loading modems…") : modem, modem);
        m_number = new QLineEdit(number, this);
        m_number->setPlaceholderText(tr("+380501234567"));
        m_number->setValidator(new QRegularExpressionValidator(QRegularExpression(QStringLiteral(R"(\+?[0-9]{0,20})")), m_number));
        m_text = new QPlainTextEdit(this);
        m_text->setPlaceholderText(tr("Message"));
        m_text->setMinimumHeight(120);
        m_counter = makeLabel(QString(), QStringLiteral("Muted"), this);
        m_error = makeLabel(QString(), QStringLiteral("Error"), this);
        m_error->setWordWrap(true);
        m_error->hide();
        form->addRow(tr("Modem"), m_modem);
        form->addRow(tr("Number"), m_number);
        form->addRow(tr("Message"), m_text);
        v->addLayout(form);
        v->addWidget(m_counter);
        v->addWidget(m_error);
        auto *buttons = new QDialogButtonBox(this);
        m_send = buttons->addButton(tr("Send"), QDialogButtonBox::AcceptRole);
        m_send->setObjectName(QStringLiteral("Primary"));
        m_send->setIcon(Icons::get(QStringLiteral("send"), Theme::tokens().primaryText));
        buttons->addButton(QDialogButtonBox::Cancel);
        v->addWidget(buttons);

        connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
        connect(m_send, &QPushButton::clicked, this, &ComposeDialog::doSend);
        connect(m_text, &QPlainTextEdit::textChanged, this, &ComposeDialog::update);
        connect(m_number, &QLineEdit::textChanged, this, &ComposeDialog::update);
        connect(view, &MessagesView::sent, this, [this](bool ok, const QString &error, int) {
            if (!m_waiting)
                return;
            m_waiting = false;
            if (ok) {
                accept();
                return;
            }
            m_error->setText(error);
            m_error->show();
            update();
        });

        // Modems of this router (internal, external, second modem ...).
        QPointer<ComposeDialog> self(this);
        client->get(QString::fromLatin1(Endpoints::Modems), this, [self, modem](const ApiResult &r) {
            if (!self)
                return;
            const QJsonArray arr = r.data.toArray();
            if (!r.ok || arr.isEmpty()) {
                if (modem.isEmpty()) {
                    self->m_modem->setItemText(0, QStringLiteral("1-1"));
                    self->m_modem->setItemData(0, QStringLiteral("1-1"));
                }
                return;
            }
            self->m_modem->clear();
            for (const QJsonValue &v : arr) {
                const QJsonObject m = v.toObject();
                const QString id = JsonUtil::text(m.value(QStringLiteral("id")));
                QString label = id;
                const QString name = JsonUtil::text(m.value(QStringLiteral("name")));
                const QString op = JsonUtil::text(m.value(QStringLiteral("operator")));
                if (!name.isEmpty())
                    label += QStringLiteral(" · ") + name;
                if (!op.isEmpty())
                    label += QStringLiteral(" · ") + op;
                self->m_modem->addItem(Icons::get(QStringLiteral("sim")), label, id);
            }
            const int i = self->m_modem->findData(modem);
            self->m_modem->setCurrentIndex(i >= 0 ? i : 0);
        });
        update();
        (number.isEmpty() ? static_cast<QWidget *>(m_number) : m_text)->setFocus();
    }

private:
    void update()
    {
        const MessagesView::Parts p = MessagesView::smsParts(m_text->toPlainText());
        const int left = p.parts * (p.parts > 1 ? (p.unicode ? 67 : 153) : p.perPart) - p.chars;
        m_counter->setText(tr("%1 characters · %2 SMS · %3 left in this part%4")
                               .arg(p.chars)
                               .arg(p.parts)
                               .arg(qMax(0, left))
                               .arg(p.unicode ? tr(" · Unicode (70 per SMS)") : QString()));
        m_send->setEnabled(!m_waiting && m_number->text().size() >= 3 && !m_text->toPlainText().trimmed().isEmpty());
    }

    void doSend()
    {
        m_error->hide();
        m_waiting = true;
        update();
        m_view->send(m_modem->currentData().toString(), m_number->text(), m_text->toPlainText());
    }

    MessagesView *m_view;
    QComboBox *m_modem = nullptr;
    QLineEdit *m_number = nullptr;
    QPlainTextEdit *m_text = nullptr;
    QLabel *m_counter = nullptr;
    QLabel *m_error = nullptr;
    QPushButton *m_send = nullptr;
    bool m_waiting = false;
};
} // namespace

MessagesView::Parts MessagesView::smsParts(const QString &text)
{
    Parts p;
    for (const QChar c : text) {
        if (kGsmBasic.contains(c)) {
            p.chars += 1;
        } else if (kGsmExt.contains(c)) {
            p.chars += 2;
        } else {
            p.unicode = true;
            break;
        }
    }
    if (p.unicode) {
        p.chars = int(text.size());
        p.perPart = 70;
        p.parts = p.chars == 0 ? 0 : p.chars <= 70 ? 1 : (p.chars + 66) / 67;
    } else {
        p.perPart = 160;
        p.parts = p.chars == 0 ? 0 : p.chars <= 160 ? 1 : (p.chars + 152) / 153;
    }
    return p;
}

bool MessagesView::isUnread(const QString &status)
{
    const QString s = status.toLower();
    return s.contains(QLatin1String("unread")) || s == QLatin1String("new") || s.contains(QLatin1String("not read"));
}

MessagesView::MessagesView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 20);
    root->setSpacing(10);

    auto *bar = new QHBoxLayout;
    bar->setSpacing(6);
    m_newBtn = new QPushButton(Icons::get(QStringLiteral("edit"), t.primaryText), tr("New message"), this);
    m_newBtn->setObjectName(QStringLiteral("Primary"));
    m_newBtn->setShortcut(QKeySequence::New);
    m_deleteBtn = new QToolButton(this);
    m_deleteBtn->setIcon(Icons::get(QStringLiteral("trash"), t.bad));
    m_deleteBtn->setToolTip(tr("Delete selected (Del)"));
    m_refreshBtn = new QToolButton(this);
    m_refreshBtn->setIcon(Icons::get(QStringLiteral("refresh")));
    m_refreshBtn->setToolTip(tr("Reload (F5)"));
    m_refreshBtn->setShortcut(QKeySequence::Refresh);
    m_find = new QLineEdit(this);
    m_find->setPlaceholderText(tr("Filter"));
    m_find->setClearButtonEnabled(true);
    m_find->setMaximumWidth(240);
    m_find->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    m_storage = makeChip(QString(), {}, this);
    m_storage->hide();
    bar->addWidget(m_newBtn);
    bar->addWidget(m_deleteBtn);
    bar->addWidget(m_refreshBtn);
    bar->addSpacing(6);
    bar->addWidget(m_storage);
    bar->addStretch();
    bar->addWidget(m_find);
    root->addLayout(bar);

    m_info = makeLabel(QString(), QStringLiteral("Muted"), this);
    root->addWidget(m_info);
    m_error = makeLabel(QString(), QStringLiteral("Error"), this);
    m_error->setWordWrap(true);
    m_error->hide();
    root->addWidget(m_error);

    auto *split = new QSplitter(Qt::Vertical, this);
    split->setChildrenCollapsible(false);

    auto *card = new QFrame(split);
    card->setObjectName(QStringLiteral("Card"));
    auto *cardL = new QVBoxLayout(card);
    cardL->setContentsMargins(1, 1, 1, 1);
    m_model = new QStandardItemModel(0, ColCount, this);
    m_model->setHorizontalHeaderLabels({tr("Date"), tr("From"), tr("Modem"), tr("Status"), tr("Message")});
    m_proxy = new QSortFilterProxyModel(this);
    m_proxy->setSourceModel(m_model);
    m_proxy->setFilterKeyColumn(-1);
    m_proxy->setFilterCaseSensitivity(Qt::CaseInsensitive);
    m_proxy->setSortRole(SortRole);
    m_view = new QTableView(card);
    m_view->setModel(m_proxy);
    m_view->setSortingEnabled(true);
    m_view->sortByColumn(ColDate, Qt::DescendingOrder);
    m_view->setAlternatingRowColors(true);
    m_view->setShowGrid(false);
    m_view->setWordWrap(false);
    m_view->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_view->setSelectionMode(QAbstractItemView::ExtendedSelection);
    m_view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_view->verticalHeader()->hide();
    m_view->verticalHeader()->setDefaultSectionSize(28);
    m_view->horizontalHeader()->setStretchLastSection(true);
    m_view->horizontalHeader()->setHighlightSections(false);
    m_view->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_view->setColumnWidth(ColDate, 150);
    m_view->setColumnWidth(ColFrom, 150);
    m_view->setColumnWidth(ColModem, 70);
    m_view->setColumnWidth(ColStatus, 80);
    m_view->setContextMenuPolicy(Qt::CustomContextMenu);
    TableTools::installCopyShortcut(m_view);
    TableTools::installColumnChooser(m_view, QStringLiteral("messages"));
    m_empty = new EmptyState(card);
    m_empty->set(QStringLiteral("refresh"), tr("Loading…"), QString());
    m_stack = new QStackedWidget(card);
    m_stack->addWidget(m_view);
    m_stack->addWidget(m_empty);
    m_stack->setCurrentWidget(m_empty);
    cardL->addWidget(m_stack);

    // Reading pane
    auto *detail = new Card(QString(), QString(), split);
    m_detail = detail;
    auto *head = new QHBoxLayout;
    auto *who = new QVBoxLayout;
    who->setSpacing(2);
    m_detailFrom = new QLabel(detail);
    QFont f = m_detailFrom->font();
    f.setPointSizeF(f.pointSizeF() + 1.5);
    f.setWeight(QFont::Medium);
    m_detailFrom->setFont(f);
    m_detailFrom->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_detailMeta = makeLabel(QString(), QStringLiteral("Muted"), detail);
    who->addWidget(m_detailFrom);
    who->addWidget(m_detailMeta);
    head->addLayout(who, 1);
    m_replyBtn = new QPushButton(Icons::get(QStringLiteral("send")), tr("Reply"), detail);
    auto *copyBtn = new QToolButton(detail);
    copyBtn->setIcon(Icons::get(QStringLiteral("copy")));
    copyBtn->setToolTip(tr("Copy the text"));
    auto *delBtn = new QToolButton(detail);
    delBtn->setIcon(Icons::get(QStringLiteral("trash"), t.bad));
    delBtn->setToolTip(tr("Delete"));
    head->addWidget(m_replyBtn);
    head->addWidget(copyBtn);
    head->addWidget(delBtn);
    detail->body()->addLayout(head);
    m_detailText = new QTextBrowser(detail);
    m_detailText->setOpenExternalLinks(false);
    m_detailText->setFrameShape(QFrame::NoFrame);
    m_detailText->setStyleSheet(QStringLiteral("QTextBrowser { background: transparent; }"));
    detail->body()->addWidget(m_detailText, 1);
    split->addWidget(card);
    split->addWidget(detail);
    split->setStretchFactor(0, 3);
    split->setStretchFactor(1, 2);
    root->addWidget(split, 1);
    m_detail->setEnabled(false);

    m_timer = new QTimer(this);
    m_timer->setInterval(15000);
    connect(m_timer, &QTimer::timeout, this, &MessagesView::refresh);
    connect(m_refreshBtn, &QToolButton::clicked, this, &MessagesView::refresh);
    connect(m_newBtn, &QPushButton::clicked, this, [this] { compose(); });
    connect(m_deleteBtn, &QToolButton::clicked, this, &MessagesView::removeSelected);
    connect(delBtn, &QToolButton::clicked, this, &MessagesView::removeSelected);
    connect(copyBtn, &QToolButton::clicked, this, [this] { QApplication::clipboard()->setText(detailText()); });
    connect(m_replyBtn, &QPushButton::clicked, this, [this] {
        const QModelIndex i = m_view->currentIndex();
        if (i.isValid())
            compose(m_proxy->index(i.row(), ColFrom).data().toString(),
                    m_proxy->index(i.row(), ColDate).data(ModemRole).toString());
    });
    connect(m_find, &QLineEdit::textChanged, m_proxy, &QSortFilterProxyModel::setFilterFixedString);
    connect(m_view->selectionModel(), &QItemSelectionModel::currentRowChanged, this, &MessagesView::showCurrent);
    connect(m_view->selectionModel(), &QItemSelectionModel::selectionChanged, this,
            [this] { m_deleteBtn->setEnabled(!selectedMessages().isEmpty()); });
    connect(m_view, &QTableView::doubleClicked, this, [this] { m_replyBtn->click(); });
    connect(m_view, &QTableView::customContextMenuRequested, this, [this](const QPoint &pos) {
        QMenu menu(this);
        if (m_view->indexAt(pos).isValid()) {
            menu.addAction(Icons::get(QStringLiteral("send")), tr("Reply"), this, [this] { m_replyBtn->click(); });
            menu.addAction(Icons::get(QStringLiteral("trash"), Theme::tokens().bad), tr("Delete"), this,
                           &MessagesView::removeSelected);
            menu.addSeparator();
        }
        TableTools::addCopyActions(&menu, m_view, pos, QStringLiteral("sms"));
        menu.exec(m_view->viewport()->mapToGlobal(pos));
    });
    auto *del = new QAction(this);
    del->setShortcut(QKeySequence::Delete);
    del->setShortcutContext(Qt::WidgetShortcut);
    connect(del, &QAction::triggered, this, &MessagesView::removeSelected);
    m_view->addAction(del);
    m_deleteBtn->setEnabled(false);

    m_timer->start();
    QTimer::singleShot(0, this, &MessagesView::refresh);
}

int MessagesView::rowCount() const
{
    return m_proxy->rowCount();
}

QString MessagesView::detailText() const
{
    return m_detailText->toPlainText();
}

void MessagesView::refresh()
{
    if (!m_client || m_inFlight)
        return;
    m_inFlight = true;
    m_client->get(QStringLiteral("/api/messages/status"), this, [this](const ApiResult &r) {
        m_inFlight = false;
        onData(r);
    });
    loadStorage();
}

void MessagesView::loadStorage()
{
    m_client->get(QStringLiteral("/api/messages/storage/status"), this, [this](const ApiResult &r) {
        const QJsonArray arr = r.data.toArray();
        if (!r.ok || arr.isEmpty()) {
            m_storage->hide();
            return;
        }
        QStringList parts;
        bool full = false;
        for (const QJsonValue &v : arr) {
            const QJsonObject s = v.toObject();
            const int used = JsonUtil::text(s.value(QStringLiteral("used"))).toInt();
            const int total = JsonUtil::text(s.value(QStringLiteral("total"))).toInt();
            if (total <= 0)
                continue;
            full |= used >= total;
            parts << (arr.size() > 1 ? JsonUtil::text(s.value(QStringLiteral("modem_id"))) + QStringLiteral(": ") : QString())
                         + QStringLiteral("%1 / %2").arg(used).arg(total);
        }
        if (parts.isEmpty()) {
            m_storage->hide();
            return;
        }
        setChip(m_storage, tr("SIM storage %1").arg(parts.join(QStringLiteral(", "))),
                full ? Theme::tokens().bad : QColor());
        m_storage->setToolTip(full ? tr("The SIM storage is full: new messages may be lost. Delete old ones.")
                                   : tr("Messages kept on the SIM card"));
        m_storage->show();
    });
}

void MessagesView::onData(const ApiResult &r)
{
    const ThemeTokens &t = Theme::tokens();
    if (!r.ok) {
        if (m_loaded && m_model->rowCount() > 0) {
            m_error->setText(tr("Reload failed: %1").arg(r.error));
            m_error->show();
            return;
        }
        if (r.errorCode == 122 || r.httpStatus == 404) {
            m_empty->set(QStringLiteral("info"), tr("Not available on this router"),
                         tr("This router has no SMS API (no modem, or firmware without /api/messages)."), t.warn);
            m_timer->stop();
            m_newBtn->setEnabled(false);
        } else {
            m_empty->set(QStringLiteral("x"), tr("Could not load messages"), r.error, t.bad);
        }
        m_stack->setCurrentWidget(m_empty);
        return;
    }
    m_error->hide();
    m_loaded = true;

    // Keep the current message and selection across reloads.
    QString currentKey;
    if (const QModelIndex cur = m_view->currentIndex(); cur.isValid())
        currentKey = m_proxy->index(cur.row(), 0).data(ModemRole).toString() + u'|'
                     + m_proxy->index(cur.row(), 0).data(IdRole).toString();

    QJsonArray arr = r.data.toArray();
    {
        const QSignalBlocker b(m_view->selectionModel());
        m_model->removeRows(0, m_model->rowCount());
    }
    QFont bold = m_view->font();
    bold.setWeight(QFont::Medium);
    int unread = 0;
    for (const QJsonValue &v : std::as_const(arr)) {
        const QJsonObject m = v.toObject();
        const QString id = JsonUtil::text(m.value(QStringLiteral("id")));
        const QString modem = JsonUtil::text(m.value(QStringLiteral("modem_id")));
        const QString status = JsonUtil::text(m.value(QStringLiteral("status")));
        const QString text = JsonUtil::text(m.value(QStringLiteral("message")));
        const bool isNew = isUnread(status);
        unread += isNew ? 1 : 0;
        QString preview = text;
        preview.replace(u'\n', u' ');
        const QStringList cells{JsonUtil::text(m.value(QStringLiteral("date"))),
                                JsonUtil::text(m.value(QStringLiteral("sender"))), modem,
                                status.isEmpty() ? QString() : status.left(1).toUpper() + status.mid(1), preview};
        QList<QStandardItem *> row;
        for (int c = 0; c < ColCount; ++c) {
            auto *it = new QStandardItem(cells[c]);
            it->setData(modem, ModemRole);
            it->setData(id, IdRole);
            it->setData(c == ColDate ? QVariant(cells[c] + u'|' + id.rightJustified(6, u'0')) : QVariant(cells[c]), SortRole);
            if (c == ColText)
                it->setData(text, Qt::ToolTipRole);
            if (isNew) {
                it->setFont(bold);
                if (c == ColStatus)
                    it->setForeground(t.accent);
            } else if (c == ColDate || c == ColModem || c == ColStatus) {
                it->setForeground(t.muted);
            }
            row << it;
        }
        m_model->appendRow(row);
    }

    if (m_model->rowCount() == 0) {
        m_empty->set(QStringLiteral("send"), tr("No messages"), tr("The inbox of this router's modems is empty."));
        m_stack->setCurrentWidget(m_empty);
    } else {
        m_stack->setCurrentWidget(m_view);
    }
    for (int row = 0; row < m_proxy->rowCount() && !currentKey.isEmpty(); ++row) {
        const QModelIndex i = m_proxy->index(row, 0);
        if (i.data(ModemRole).toString() + u'|' + i.data(IdRole).toString() == currentKey) {
            const QSignalBlocker b(m_view->selectionModel());
            m_view->setCurrentIndex(i);
            m_view->selectRow(row);
            break;
        }
    }
    showCurrent();

    m_info->setText(unread ? tr("%1 messages · %2 unread · %3 ms").arg(m_model->rowCount()).arg(unread).arg(r.elapsedMs)
                           : tr("%1 messages · %2 ms").arg(m_model->rowCount()).arg(r.elapsedMs));
    if (unread != m_unread) {
        m_unread = unread;
        emit unreadChanged(unread);
    }
    m_deleteBtn->setEnabled(!selectedMessages().isEmpty());
    emit loaded(m_model->rowCount());
}

void MessagesView::showCurrent()
{
    const QModelIndex cur = m_view->currentIndex();
    if (!cur.isValid()) {
        m_detail->setEnabled(false);
        m_detailFrom->setText(tr("No message selected"));
        m_detailMeta->clear();
        m_detailText->clear();
        return;
    }
    const int row = cur.row();
    m_detail->setEnabled(true);
    m_detailFrom->setText(m_proxy->index(row, ColFrom).data().toString());
    m_detailMeta->setText(tr("%1 · modem %2 · #%3")
                              .arg(m_proxy->index(row, ColDate).data().toString(),
                                   m_proxy->index(row, ColModem).data().toString(),
                                   m_proxy->index(row, 0).data(IdRole).toString()));
    const QString text = m_proxy->index(row, ColText).data(Qt::ToolTipRole).toString();
    if (m_detailText->toPlainText() != text)
        m_detailText->setPlainText(text);
    if (isUnread(m_proxy->index(row, ColStatus).data().toString()))
        markRead(m_proxy->mapToSource(cur).row());
}

void MessagesView::markRead(int sourceRow)
{
    // Opening a message through the API marks it read on the router (like the WebUI does).
    const QString modem = m_model->item(sourceRow, 0)->data(ModemRole).toString();
    const QString id = m_model->item(sourceRow, 0)->data(IdRole).toString();
    const QString path = QStringLiteral("/api/messages/modem/%1/sms/%2/status")
                             .arg(QString::fromLatin1(QUrl::toPercentEncoding(modem)), QString::fromLatin1(QUrl::toPercentEncoding(id)));
    m_client->get(path, this, [this, modem, id](const ApiResult &r) {
        if (!r.ok)
            return;
        const ThemeTokens &t = Theme::tokens();
        for (int row = 0; row < m_model->rowCount(); ++row) {
            QStandardItem *first = m_model->item(row, 0);
            if (first->data(ModemRole).toString() != modem || first->data(IdRole).toString() != id)
                continue;
            if (!isUnread(m_model->item(row, ColStatus)->text()))
                return;
            QString status = JsonUtil::text(JsonUtil::firstOf(r.data, {QStringLiteral("status")}));
            if (status.isEmpty() || isUnread(status))
                status = QStringLiteral("read");
            m_model->item(row, ColStatus)->setText(status.left(1).toUpper() + status.mid(1));
            for (int c = 0; c < ColCount; ++c) {
                QStandardItem *it = m_model->item(row, c);
                it->setFont(m_view->font());
                it->setForeground((c == ColDate || c == ColModem || c == ColStatus) ? QBrush(t.muted) : QBrush());
            }
            m_unread = qMax(0, m_unread - 1);
            emit unreadChanged(m_unread);
            return;
        }
    });
}

QList<QPair<QString, QString>> MessagesView::selectedMessages() const
{
    QList<QPair<QString, QString>> out;
    for (const QModelIndex &i : m_view->selectionModel()->selectedRows())
        out.append({i.data(ModemRole).toString(), i.data(IdRole).toString()});
    return out;
}

void MessagesView::removeSelected()
{
    const auto msgs = selectedMessages();
    if (msgs.isEmpty())
        return;
    const auto answer = QMessageBox::question(this, tr("Delete messages"),
                                              msgs.size() == 1 ? tr("Delete this message from the router?")
                                                               : tr("Delete %1 messages from the router?").arg(msgs.size()),
                                              QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer == QMessageBox::Yes)
        remove(msgs);
}

void MessagesView::remove(const QList<QPair<QString, QString>> &messages)
{
    // One request per modem: {modem_id, sms_id:[...]}.
    QHash<QString, QStringList> byModem;
    for (const auto &[modem, id] : messages)
        byModem[modem] << id;
    if (byModem.isEmpty())
        return;
    auto pending = std::make_shared<int>(int(byModem.size()));
    auto errors = std::make_shared<QStringList>();
    for (auto it = byModem.cbegin(); it != byModem.cend(); ++it) {
        const QJsonObject data{{QStringLiteral("modem_id"), it.key()},
                               {QStringLiteral("sms_id"), QJsonArray::fromStringList(it.value())}};
        m_client->post(QStringLiteral("/api/messages/actions/remove_messages"), QJsonObject{{QStringLiteral("data"), data}},
                       this, [this, pending, errors](const ApiResult &r) {
                           if (!r.ok)
                               *errors << r.error;
                           if (--*pending > 0)
                               return;
                           if (!errors->isEmpty()) {
                               m_error->setText(tr("Delete failed: %1").arg(errors->join(QStringLiteral("; "))));
                               m_error->show();
                           }
                           emit removed(errors->isEmpty(), errors->join(QStringLiteral("; ")));
                           refresh();
                       });
    }
}

void MessagesView::compose(const QString &number, const QString &modem)
{
    auto *dlg = new ComposeDialog(m_client, this, number, modem, this);
    dlg->setAttribute(Qt::WA_DeleteOnClose);
    dlg->open();
}

void MessagesView::send(const QString &modem, const QString &number, const QString &text)
{
    const QJsonObject data{{QStringLiteral("modem"), modem.isEmpty() ? QStringLiteral("1-1") : modem},
                           {QStringLiteral("number"), number.trimmed()},
                           {QStringLiteral("message"), text}};
    m_client->post(QStringLiteral("/api/messages/actions/send"), QJsonObject{{QStringLiteral("data"), data}}, this,
                   [this, number](const ApiResult &r) {
                       if (!r.ok) {
                           emit sent(false, r.error, 0);
                           return;
                       }
                       const int used = JsonUtil::text(JsonUtil::firstOf(r.data, {QStringLiteral("sms_used")})).toInt();
                       m_info->setText(tr("Sent to %1 (%n SMS)", nullptr, qMax(1, used)).arg(number));
                       emit sent(true, QString(), used);
                   });
}
