#include "ConfigPage.h"
#include "Icons.h"
#include "JsonTableView.h"
#include "SpecForm.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"

#include <QComboBox>
#include <QMenu>
#include <QShortcut>

#include <functional>
#include <memory>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QRegularExpression>
#include <QScrollArea>
#include <QSplitter>
#include <QStackedWidget>
#include <QStyle>
#include <QTabBar>
#include <QTabWidget>
#include <QTableWidget>
#include <QToolButton>
#include <QUrl>
#include <QVBoxLayout>

namespace {
QString humanize(const QString &key)
{
    QString s = key;
    s.replace(u'_', u' ');
    if (!s.isEmpty())
        s[0] = s[0].toUpper();
    return s;
}

// "Returns Firewall Port Forwards" -> "Firewall Port Forwards"
QString prettySummary(QString s)
{
    static const QRegularExpression verb(QStringLiteral("^(Returns?|Gets?|Lists?|Retrieves?|Shows?)\\s+"),
                                         QRegularExpression::CaseInsensitiveOption);
    s.remove(verb);
    if (!s.isEmpty())
        s[0] = s[0].toUpper();
    return s;
}

// Spec paths are relative to the API root ("/firewall/..."); requests go to "/api/firewall/...".
QString api(const QString &specPath)
{
    return specPath.startsWith(QLatin1String("/api/")) ? specPath : QStringLiteral("/api") + specPath;
}

QString fillPath(const QString &templ, const QString &id)
{
    static const QRegularExpression param(QStringLiteral(R"(\{[^}]+\})"));
    QString out = templ;
    const auto m = param.match(out);
    if (m.hasMatch())
        out.replace(m.capturedStart(), m.capturedLength(), QString::fromUtf8(QUrl::toPercentEncoding(id)));
    return out;
}

QString cellText(const SpecField *f, const QJsonValue &v)
{
    QString s;
    if (v.isArray()) {
        QStringList parts;
        for (const QJsonValue &e : v.toArray())
            parts << (f ? f->enumPretty.value(e.toString(), e.toString()) : e.toString());
        return parts.join(QStringLiteral(", "));
    }
    if (v.isBool())
        s = v.toBool() ? QStringLiteral("1") : QStringLiteral("0");
    else if (v.isDouble())
        s = QString::number(v.toDouble());
    else
        s = v.toString();
    if (f && f->inputType == QLatin1String("switch"))
        return s == QLatin1String("1") || s == QLatin1String("true") ? QObject::tr("On") : QObject::tr("Off");
    if (f)
        return f->enumPretty.value(s, s);
    return s;
}

bool isDanger(const QString &path)
{
    static const QRegularExpression re(QStringLiteral("reset|reboot|factory|delete|remove|format|upgrade|apply|restore|erase|wipe"),
                                       QRegularExpression::CaseInsensitiveOption);
    return re.match(path).hasMatch();
}

QScrollArea *scrollFor(QWidget *content, QWidget *parent)
{
    auto *scroll = new QScrollArea(parent);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    scroll->setWidget(content);
    scroll->viewport()->setAutoFillBackground(false);
    content->setAutoFillBackground(false);
    return scroll;
}

void showResult(QLabel *label, const QString &text, bool error)
{
    label->setText(text);
    label->setObjectName(error ? QStringLiteral("Error") : QStringLiteral("Muted"));
    label->style()->unpolish(label);
    label->style()->polish(label);
}
} // namespace

// ---------------------------------------------------------------------------
// CollectionEditor
// ---------------------------------------------------------------------------

CollectionEditor::CollectionEditor(RutosClient *client, QSharedPointer<ApiSpec> spec, const SpecEndpoint &ep,
                                   QWidget *parent, const QString &model)
    : QWidget(parent)
    , m_client(client)
    , m_spec(spec)
    , m_ep(ep)
{
    const ThemeTokens &t = Theme::tokens();
    m_fields = spec->fields(spec->itemSchema(ep), model);

    // Up to four meaningful list columns: enable switch, name-like fields, then the first inputs.
    static const QStringList preferred{"enabled", "enable", "name", "title", "description", "interface",
                                       "ifname", "ssid", "network", "proto", "type", "mode", "address", "ipaddr"};
    for (const QString &p : preferred)
        for (const SpecField &f : std::as_const(m_fields))
            if (f.key == p && m_columns.size() < 4)
                m_columns << f.key;
    for (const SpecField &f : std::as_const(m_fields))
        if (m_columns.size() < 4 && !m_columns.contains(f.key) && f.inputType != QLatin1String("file") && !f.secret)
            m_columns << f.key;
    if (!m_columns.contains(QLatin1String("name")) && !m_columns.contains(QLatin1String("title")))
        m_columns.prepend(QStringLiteral("id"));

    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 14, 20, 20);
    root->setSpacing(10);

    auto *bar = new QHBoxLayout;
    m_filter = new QLineEdit(this);
    m_filter->setPlaceholderText(tr("Filter"));
    m_filter->setClearButtonEnabled(true);
    m_filter->setMaximumWidth(240);
    m_filter->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    bar->addWidget(m_filter);
    m_listStatus = makeLabel(QString(), QStringLiteral("Muted"), this);
    bar->addWidget(m_listStatus, 1);

    // WinBox-style list tools: + − ✓ ✗ copy | export import | refresh
    for (const char *k : {"enabled", "enable"})
        for (const SpecField &f : std::as_const(m_fields))
            if (m_enableKey.isEmpty() && f.key == QLatin1String(k) && f.inputType == QLatin1String("switch"))
                m_enableKey = f.key;
    const bool canPost = ep.methods.contains(QLatin1String("POST"));
    const bool canPut = ep.methods.contains(QLatin1String("PUT")) || ep.itemMethods.contains(QLatin1String("PUT"));
    const bool canDelete = ep.methods.contains(QLatin1String("DELETE")) || ep.itemMethods.contains(QLatin1String("DELETE"));
    auto tool = [this, bar](const QString &icon, const QColor &color, const QString &tip, auto slot) {
        auto *b = new QToolButton(this);
        b->setIcon(Icons::get(icon, color));
        b->setToolTip(tip);
        bar->addWidget(b);
        connect(b, &QToolButton::clicked, this, slot);
        return b;
    };
    if (!m_enableKey.isEmpty() && canPut) {
        m_enableBtn = tool(QStringLiteral("check"), t.muted, tr("Enable selected"), [this] { setSelectedEnabled(true); });
        m_disableBtn = tool(QStringLiteral("x"), t.muted, tr("Disable selected"), [this] { setSelectedEnabled(false); });
    }
    if (canPost)
        m_copyBtn = tool(QStringLiteral("copy"), QColor(), tr("Copy as a new entry (Ctrl+D)"), [this] { copyCurrent(); });
    if (canDelete)
        m_removeBtn = tool(QStringLiteral("trash"), t.muted, tr("Remove selected (Del)"), [this] { remove(); });
    bar->addSpacing(6);
    tool(QStringLiteral("download"), QColor(), tr("Export entries to a JSON file"), [this] { exportItems(); });
    if (canPost)
        tool(QStringLiteral("upload"), QColor(), tr("Import entries from a JSON file"), [this] { importItems(); });
    auto *refresh = tool(QStringLiteral("refresh"), QColor(), tr("Reload from the router (F5)"), [this] { reload(); });
    Q_UNUSED(refresh);
    if (canPost) {
        auto *add = new QPushButton(Icons::get(QStringLiteral("plus"), t.primaryText), tr("Add"), this);
        add->setObjectName(QStringLiteral("Primary"));
        add->setToolTip(tr("New entry (Ins)"));
        bar->addWidget(add);
        connect(add, &QPushButton::clicked, this, &CollectionEditor::startNew);
    }
    root->addLayout(bar);

    auto *split = new QSplitter(Qt::Horizontal, this);
    split->setChildrenCollapsible(false);
    split->setHandleWidth(12);

    // List
    auto *listCard = new QFrame(split);
    listCard->setObjectName(QStringLiteral("Card"));
    auto *ll = new QVBoxLayout(listCard);
    ll->setContentsMargins(1, 1, 1, 1);
    m_table = new QTableWidget(listCard);
    m_table->setColumnCount(int(m_columns.size()));
    QStringList headers;
    for (const QString &c : std::as_const(m_columns)) {
        QString label = c == QLatin1String("id") ? tr("ID") : humanize(c);
        for (const SpecField &f : std::as_const(m_fields))
            if (f.key == c)
                label = f.label;
        headers << label;
    }
    m_table->setHorizontalHeaderLabels(headers);
    m_table->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_table->setSelectionMode(QAbstractItemView::ExtendedSelection); // Ctrl/Shift for bulk actions
    m_table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_table->setShowGrid(false);
    m_table->setAlternatingRowColors(true);
    m_table->setContextMenuPolicy(Qt::CustomContextMenu);
    m_table->verticalHeader()->hide();
    m_table->verticalHeader()->setDefaultSectionSize(28);
    m_table->horizontalHeader()->setStretchLastSection(true);
    m_table->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    ll->addWidget(m_table);
    connect(m_table, &QTableWidget::customContextMenuRequested, this, [this](const QPoint &pos) {
        QMenu menu(this);
        if (m_enableBtn) {
            menu.addAction(Icons::get(QStringLiteral("check"), Theme::tokens().good), tr("Enable"), this, [this] { setSelectedEnabled(true); });
            menu.addAction(Icons::get(QStringLiteral("x"), Theme::tokens().bad), tr("Disable"), this, [this] { setSelectedEnabled(false); });
        }
        if (m_copyBtn)
            menu.addAction(Icons::get(QStringLiteral("copy")), tr("Copy"), this, [this] { copyCurrent(); });
        menu.addAction(Icons::get(QStringLiteral("download")), tr("Export selected…"), this, [this] { exportItems(); });
        menu.addSeparator();
        QString name = m_ep.path.section(u'/', 1, -1);
        name.replace(u'/', u'_');
        TableTools::addCopyActions(&menu, m_table, pos, name);
        if (m_removeBtn) {
            menu.addSeparator();
            menu.addAction(Icons::get(QStringLiteral("trash"), Theme::tokens().bad), tr("Remove"), this, [this] { remove(); });
        }
        menu.exec(m_table->viewport()->mapToGlobal(pos));
    });
    TableTools::installCopyShortcut(m_table);
    TableTools::installColumnChooser(m_table, QStringLiteral("cfg") + m_ep.path);
    connect(m_table->selectionModel(), &QItemSelectionModel::selectionChanged, this, &CollectionEditor::updateTools);

    // Keyboard, as in WinBox lists.
    auto shortcut = [this](const QKeySequence &seq, auto slot) {
        auto *s = new QShortcut(seq, this);
        s->setContext(Qt::WidgetWithChildrenShortcut);
        connect(s, &QShortcut::activated, this, slot);
    };
    if (canPost) {
        shortcut(QKeySequence(Qt::Key_Insert), [this] { startNew(); });
        shortcut(QKeySequence(QStringLiteral("Ctrl+D")), [this] { copyCurrent(); });
    }
    if (canDelete)
        shortcut(QKeySequence(Qt::Key_Delete), [this] {
            if (m_table->hasFocus())
                remove();
        });
    shortcut(QKeySequence(QStringLiteral("Ctrl+S")), [this] {
        if (m_saveBtn->isEnabled())
            save();
    });
    shortcut(QKeySequence(Qt::Key_F5), [this] { reload(); });
    split->addWidget(listCard);

    // Editor
    auto *editorCard = new QFrame(split);
    editorCard->setObjectName(QStringLiteral("Card"));
    auto *el = new QVBoxLayout(editorCard);
    el->setContentsMargins(16, 12, 16, 12);
    auto *stack = new QStackedWidget(editorCard);
    m_placeholder = new EmptyState(stack);
    m_placeholder->set(QStringLiteral("edit"), tr("Select an entry"),
                       ep.methods.contains(QLatin1String("POST")) ? tr("…or press Add to create a new one.") : QString());
    m_editor = new QWidget(stack);
    auto *edl = new QVBoxLayout(m_editor);
    edl->setContentsMargins(0, 0, 0, 0);
    auto *head = new QHBoxLayout;
    m_editorTitle = makeLabel(QString(), QStringLiteral("H2"), m_editor);
    head->addWidget(m_editorTitle, 1);
    m_deleteBtn = new QToolButton(m_editor);
    m_deleteBtn->setIcon(Icons::get(QStringLiteral("trash"), t.bad));
    m_deleteBtn->setToolTip(tr("Delete this entry"));
    m_deleteBtn->setVisible(ep.methods.contains(QLatin1String("DELETE")) || ep.itemMethods.contains(QLatin1String("DELETE")));
    head->addWidget(m_deleteBtn);
    edl->addLayout(head);
    m_form = new SpecForm;
    m_form->setFields(m_fields);
    m_form->loadSuggestions(client);
    edl->addWidget(scrollFor(m_form, m_editor), 1);
    auto *foot = new QHBoxLayout;
    m_message = makeLabel(QString(), QStringLiteral("Muted"), m_editor);
    m_message->setWordWrap(true);
    m_revertBtn = new QPushButton(tr("Revert"), m_editor);
    m_saveBtn = new QPushButton(Icons::get(QStringLiteral("check"), t.primaryText), tr("Save"), m_editor);
    m_saveBtn->setObjectName(QStringLiteral("Primary"));
    const bool writable = ep.methods.contains(QLatin1String("PUT")) || ep.itemMethods.contains(QLatin1String("PUT"));
    m_saveBtn->setEnabled(false);
    m_revertBtn->setEnabled(false);
    m_saveBtn->setVisible(writable || ep.methods.contains(QLatin1String("POST")));
    foot->addWidget(m_message, 1);
    foot->addWidget(m_revertBtn);
    foot->addWidget(m_saveBtn);
    edl->addLayout(foot);
    stack->addWidget(m_placeholder);
    stack->addWidget(m_editor);
    el->addWidget(stack);
    split->addWidget(editorCard);
    listCard->setMinimumWidth(300);
    editorCard->setMinimumWidth(380);
    split->setStretchFactor(0, 2);
    split->setStretchFactor(1, 3);
    split->setSizes({380, 620});
    root->addWidget(split, 1);

    connect(refresh, &QToolButton::clicked, this, &CollectionEditor::reload);
    connect(m_filter, &QLineEdit::textChanged, this, [this](const QString &s) {
        for (int r = 0; r < m_table->rowCount(); ++r) {
            bool match = s.isEmpty();
            for (int c = 0; c < m_table->columnCount() && !match; ++c)
                match = m_table->item(r, c) && m_table->item(r, c)->text().contains(s, Qt::CaseInsensitive);
            m_table->setRowHidden(r, !match);
        }
    });
    connect(m_table, &QTableWidget::currentCellChanged, this, [this, stack](int row) {
        if (row < 0 || row == m_lastRow)
            return;
        // Do not silently drop edits when another entry is picked.
        if (hasUnsavedChanges()
            && QMessageBox::question(this, tr("Unsaved changes"),
                                     tr("\"%1\" has unsaved changes. Discard them?").arg(m_editorTitle->text()),
                                     QMessageBox::Discard | QMessageBox::Cancel, QMessageBox::Cancel)
                   != QMessageBox::Discard) {
            QSignalBlocker block(m_table);
            if (m_lastRow >= 0)
                m_table->setCurrentCell(m_lastRow, 0);
            else
                m_table->clearSelection();
            return;
        }
        stack->setCurrentWidget(m_editor);
        select(row);
    });
    connect(m_form, &SpecForm::modifiedChanged, this, [this](bool modified) {
        m_saveBtn->setEnabled(modified || m_isNew);
        m_revertBtn->setEnabled(modified);
    });
    connect(m_saveBtn, &QPushButton::clicked, this, &CollectionEditor::save);
    connect(m_revertBtn, &QPushButton::clicked, this, [this] {
        if (m_isNew)
            startNew();
        else
            select(m_table->currentRow());
    });
    connect(m_deleteBtn, &QToolButton::clicked, this, &CollectionEditor::remove);

    // "Add" must show the editor page too.
    m_editor->setProperty("stack", QVariant::fromValue<QObject *>(stack));
    updateTools();
    reload();
}

QStringList CollectionEditor::selectedIds() const
{
    QStringList ids;
    for (const QModelIndex &idx : m_table->selectionModel()->selectedRows()) {
        const QString id = idOf(m_items.at(idx.row()).toObject());
        if (!id.isEmpty())
            ids << id;
    }
    return ids;
}

void CollectionEditor::updateTools()
{
    const int n = int(m_table->selectionModel()->selectedRows().size());
    for (QToolButton *b : {m_enableBtn, m_disableBtn, m_removeBtn})
        if (b)
            b->setEnabled(n > 0);
    if (m_copyBtn)
        m_copyBtn->setEnabled(n == 1);
    if (n > 1)
        m_listStatus->setText(tr("%1 of %2 selected").arg(n).arg(m_items.size()));
}

// Runs one request per id (when the API has no bulk form), then reloads once.
void CollectionEditor::forEachId(const QStringList &ids, const QByteArray &method,
                                 const std::function<QJsonValue(const QString &)> &body, const QString &doneText)
{
    auto left = std::make_shared<int>(int(ids.size()));
    auto errors = std::make_shared<QStringList>();
    for (const QString &id : ids) {
        m_client->request(method, itemUrl(id), body(id), this, [this, left, errors, id, doneText](const ApiResult &r) {
            if (!r.ok)
                *errors << QStringLiteral("%1: %2").arg(id, r.error);
            if (--*left > 0)
                return;
            showResult(m_listStatus, errors->isEmpty() ? doneText : errors->join(QStringLiteral("; ")), !errors->isEmpty());
            reload();
        });
    }
}

void CollectionEditor::setSelectedEnabled(bool on)
{
    const QStringList ids = selectedIds();
    if (ids.isEmpty() || m_enableKey.isEmpty())
        return;
    if (hasUnsavedChanges()
        && QMessageBox::question(this, tr("Unsaved changes"), tr("Discard the unsaved changes in the editor?"),
                                 QMessageBox::Discard | QMessageBox::Cancel, QMessageBox::Cancel)
               != QMessageBox::Discard)
        return;
    // The value type follows the schema: "1"/"0" strings or real booleans.
    bool boolean = false;
    for (const SpecField &f : std::as_const(m_fields))
        if (f.key == m_enableKey)
            boolean = f.type == QLatin1String("boolean");
    const QJsonValue v = boolean ? QJsonValue(on) : QJsonValue(on ? QStringLiteral("1") : QStringLiteral("0"));
    const QString done = on ? tr("Enabled %1 entries.").arg(ids.size()) : tr("Disabled %1 entries.").arg(ids.size());
    if (m_ep.methods.contains(QLatin1String("PUT"))) {
        QJsonArray data;
        for (const QString &id : ids)
            data.append(QJsonObject{{"id", id}, {m_enableKey, v}});
        m_client->request("PUT", api(m_ep.boundPath()), QJsonObject{{"data", data}}, this, [this, done](const ApiResult &r) {
            showResult(m_listStatus, r.ok ? done : r.error, !r.ok);
            reload();
        });
    } else {
        forEachId(ids, "PUT", [this, v](const QString &) { return QJsonValue(QJsonObject{{"data", QJsonObject{{m_enableKey, v}}}}); }, done);
    }
}

void CollectionEditor::copyCurrent()
{
    const int row = m_table->currentRow();
    if (row < 0 || row >= m_items.size())
        return;
    QJsonObject copy = m_items.at(row).toObject();
    copy.remove(QStringLiteral("id"));
    if (copy.contains(u"name"))
        copy.insert(QStringLiteral("name"), copy.value(u"name").toString() + QStringLiteral("_copy"));
    startNew();
    if (!m_isNew)
        return; // the user kept unsaved changes
    m_form->setValues(copy);
    m_saveBtn->setEnabled(true);
    m_editorTitle->setText(tr("Copy of %1").arg(idOf(m_items.at(row).toObject())));
    showMessage(tr("A copy of the entry: adjust it and press Save to create it."), false);
}

void CollectionEditor::exportItems()
{
    QJsonArray items;
    const QStringList ids = selectedIds();
    for (const QJsonValue &v : std::as_const(m_items))
        if (ids.isEmpty() || ids.size() == 1 || ids.contains(idOf(v.toObject())))
            items.append(v);
    if (items.isEmpty())
        return;
    const QString section = m_ep.path.section(u'/', 1).replace(u'/', u'_');
    const QString file = QFileDialog::getSaveFileName(this, tr("Export entries"),
                                                      QStringLiteral("%1.json").arg(section), tr("JSON (*.json)"));
    if (file.isEmpty())
        return;
    const QJsonObject doc{{"teltobox", 1}, {"section", m_ep.path}, {"items", items}};
    QFile f(file);
    if (!f.open(QIODevice::WriteOnly) || f.write(QJsonDocument(doc).toJson()) < 0) {
        showResult(m_listStatus, tr("Cannot write %1").arg(file), true);
        return;
    }
    showResult(m_listStatus, tr("Exported %1 entries to %2").arg(items.size()).arg(QFileInfo(file).fileName()), false);
}

void CollectionEditor::importItems()
{
    const QString file = QFileDialog::getOpenFileName(this, tr("Import entries"), QString(), tr("JSON (*.json)"));
    if (file.isEmpty())
        return;
    QFile f(file);
    if (!f.open(QIODevice::ReadOnly)) {
        showResult(m_listStatus, tr("Cannot read %1").arg(file), true);
        return;
    }
    const QJsonDocument doc = QJsonDocument::fromJson(f.readAll());
    const QJsonArray items = doc.isArray() ? doc.array() : doc.object().value(u"items").toArray();
    const QString from = doc.object().value(u"section").toString();
    if (items.isEmpty()) {
        showResult(m_listStatus, tr("No entries in %1").arg(QFileInfo(file).fileName()), true);
        return;
    }
    QString question = tr("Add %1 entries from %2 to this router?").arg(items.size()).arg(QFileInfo(file).fileName());
    if (!from.isEmpty() && from != m_ep.path)
        question += u'\n' + tr("Warning: they were exported from %1, not %2.").arg(from, m_ep.path);
    if (QMessageBox::question(this, tr("Import entries"), question) != QMessageBox::Yes)
        return;

    // New entries get their ids from the router.
    auto left = std::make_shared<int>(int(items.size()));
    auto failed = std::make_shared<QStringList>();
    for (const QJsonValue &v : items) {
        QJsonObject o = v.toObject();
        o.remove(QStringLiteral("id"));
        m_client->post(api(m_ep.boundPath()), QJsonObject{{"data", o}}, this, [this, left, failed, o, n = items.size()](const ApiResult &r) {
            if (!r.ok)
                *failed << QStringLiteral("%1: %2").arg(o.value(u"name").toString(), r.error);
            if (--*left > 0)
                return;
            showResult(m_listStatus,
                       failed->isEmpty() ? tr("Imported %1 entries.").arg(n)
                                         : tr("%1 of %2 failed: %3").arg(failed->size()).arg(n).arg(failed->join(QStringLiteral("; "))),
                       !failed->isEmpty());
            reload();
        });
    }
}

bool CollectionEditor::hasUnsavedChanges() const
{
    if (m_lastRow < 0 && !m_isNew)
        return false; // nothing is open in the editor
    return m_form->isModified();
}

QString CollectionEditor::idOf(const QJsonObject &item) const
{
    for (const char *k : {"id", ".name", "section", "name"})
        if (item.contains(QLatin1String(k)))
            return item.value(QLatin1String(k)).toString();
    return {};
}

QString CollectionEditor::itemUrl(const QString &id) const
{
    return api(fillPath(m_ep.boundItemPath(), id));
}

namespace {
bool notOnRouter(const ApiResult &r)
{
    return r.errorCode == 122 || r.httpStatus == 404 || r.httpStatus == 501;
}
} // namespace

void CollectionEditor::reload()
{
    const QString url = api(m_ep.boundPath()) + (m_ep.allOptions ? QStringLiteral("?all_options=1") : QString());
    showMessage(tr("Loading…"), false);
    m_listStatus->setText(tr("Loading…"));
    m_client->get(url, this, [this](const ApiResult &r) {
        if (!r.ok) {
            showMessage(tr("Could not load: %1").arg(r.error), true);
            showResult(m_listStatus, tr("Could not load: %1").arg(r.error), true);
            if (notOnRouter(r))
                emit unavailable(r.error);
            return;
        }
        showMessage(QString(), false);
        const int n = r.data.isArray() ? int(r.data.toArray().size()) : 1;
        showResult(m_listStatus, n == 1 ? tr("1 entry") : tr("%1 entries").arg(n), false);
        fill(r.data.isArray() ? r.data.toArray() : QJsonArray{r.data});
    });
}

void CollectionEditor::fill(const QJsonArray &items)
{
    m_items = items;
    m_lastRow = -1;
    const QString keep = m_currentId;
    QSignalBlocker block(m_table);
    m_table->setRowCount(int(items.size()));
    int select = -1;
    for (int r = 0; r < items.size(); ++r) {
        const QJsonObject item = items.at(r).toObject();
        for (int c = 0; c < m_columns.size(); ++c) {
            const SpecField *f = nullptr;
            for (const SpecField &x : std::as_const(m_fields))
                if (x.key == m_columns[c])
                    f = &x;
            auto *cell = new QTableWidgetItem(cellText(f, item.value(m_columns[c])));
            if (f && f->inputType == QLatin1String("switch"))
                cell->setForeground(cell->text() == tr("On") ? Theme::tokens().good : Theme::tokens().muted);
            m_table->setItem(r, c, cell);
        }
        if (!keep.isEmpty() && idOf(item) == keep)
            select = r;
    }
    m_table->resizeColumnsToContents();
    block.unblock();
    emit m_filter->textChanged(m_filter->text());
    updateTools();
    // Nothing picked yet: open the first entry, like the WebUI shows the first section.
    if (select < 0 && keep.isEmpty() && !m_isNew && !items.isEmpty())
        select = 0;
    if (select >= 0) {
        if (auto *stack = qobject_cast<QStackedWidget *>(m_editor->property("stack").value<QObject *>()))
            stack->setCurrentWidget(m_editor);
        m_table->setCurrentCell(select, 0);
        this->select(select);
    }
}

void CollectionEditor::select(int row)
{
    if (row < 0 || row >= m_items.size())
        return;
    const QJsonObject item = m_items.at(row).toObject();
    m_isNew = false;
    m_lastRow = row;
    m_currentId = idOf(item);
    const QString name = item.value(u"name").toString();
    m_editorTitle->setText(name.isEmpty() ? m_currentId : QStringLiteral("%1  ·  %2").arg(name, m_currentId));
    m_deleteBtn->setEnabled(true);
    m_form->setValues(item);
    showMessage(QString(), false);
}

void CollectionEditor::startNew()
{
    if (auto *stack = qobject_cast<QStackedWidget *>(m_editor->property("stack").value<QObject *>()))
        stack->setCurrentWidget(m_editor);
    if (hasUnsavedChanges()
        && QMessageBox::question(this, tr("Unsaved changes"), tr("Discard the unsaved changes and start a new entry?"),
                                 QMessageBox::Discard | QMessageBox::Cancel, QMessageBox::Cancel)
               != QMessageBox::Discard)
        return;
    {
        QSignalBlocker block(m_table);
        m_table->clearSelection();
        m_table->setCurrentCell(-1, -1);
    }
    m_lastRow = -1;
    m_isNew = true;
    m_currentId.clear();
    m_editorTitle->setText(tr("New entry"));
    m_deleteBtn->setEnabled(false);
    m_form->setValues(QJsonObject());
    m_saveBtn->setEnabled(true);
    showMessage(tr("Fill in the fields and press Save to create it on the router."), false);
}

void CollectionEditor::save()
{
    m_form->clearErrors();
    QString method;
    QString url;
    QJsonValue body;
    if (m_isNew) {
        method = QStringLiteral("POST");
        url = api(m_ep.boundPath());
        body = QJsonObject{{"data", m_form->values()}};
    } else {
        QJsonObject changes = m_form->changes();
        if (changes.isEmpty())
            return;
        if (!m_ep.itemPath.isEmpty() && m_ep.itemMethods.contains(QLatin1String("PUT"))) {
            method = QStringLiteral("PUT");
            url = itemUrl(m_currentId);
            body = QJsonObject{{"data", changes}};
        } else {
            changes.insert(QStringLiteral("id"), m_currentId);
            method = QStringLiteral("PUT");
            url = api(m_ep.boundPath());
            body = QJsonObject{{"data", QJsonArray{changes}}};
        }
    }
    m_saveBtn->setEnabled(false);
    showMessage(tr("Saving…"), false);
    m_client->request(method.toLatin1(), url, body, this, [this](const ApiResult &r) {
        if (!r.ok) {
            m_saveBtn->setEnabled(true);
            const QStringList rest = m_form->setErrors(r.errors);
            showMessage(rest.isEmpty() ? tr("Some fields are invalid.") : rest.join(u'\n'), true);
            return;
        }
        const QJsonObject created = r.data.isArray() ? r.data.toArray().at(0).toObject() : r.data.toObject();
        if (m_isNew && !idOf(created).isEmpty())
            m_currentId = idOf(created);
        m_isNew = false;
        showMessage(tr("Saved."), false);
        reload();
    });
}

void CollectionEditor::remove()
{
    QStringList ids = selectedIds();
    if (ids.isEmpty() && !m_currentId.isEmpty())
        ids << m_currentId;
    if (ids.isEmpty())
        return;
    const QString what = ids.size() == 1 ? QStringLiteral("\"%1\"").arg(ids.size() == 1 && ids.first() == m_currentId
                                                                           ? m_editorTitle->text()
                                                                           : ids.first())
                                         : tr("%1 entries").arg(ids.size());
    if (QMessageBox::question(this, tr("Delete"), tr("Delete %1 from the router?").arg(what)) != QMessageBox::Yes)
        return;
    auto finish = [this] {
        m_currentId.clear();
        m_lastRow = -1;
        if (auto *stack = qobject_cast<QStackedWidget *>(m_editor->property("stack").value<QObject *>()))
            stack->setCurrentWidget(m_placeholder);
    };
    if (m_ep.methods.contains(QLatin1String("DELETE"))) {
        // One bulk request: {"data": [ids]}
        m_client->request("DELETE", api(m_ep.boundPath()), QJsonObject{{"data", QJsonArray::fromStringList(ids)}}, this,
                          [this, finish, n = ids.size()](const ApiResult &r) {
                              if (!r.ok) {
                                  showResult(m_listStatus, tr("Delete failed: %1").arg(r.error), true);
                                  return;
                              }
                              finish();
                              showResult(m_listStatus, tr("Deleted %1 entries.").arg(n), false);
                              reload();
                          });
        return;
    }
    finish();
    forEachId(ids, "DELETE", [](const QString &) { return QJsonValue(); }, tr("Deleted %1 entries.").arg(ids.size()));
}

void CollectionEditor::showMessage(const QString &text, bool error)
{
    showResult(m_message, text, error);
}

// ---------------------------------------------------------------------------
// SingleEditor
// ---------------------------------------------------------------------------

SingleEditor::SingleEditor(RutosClient *client, QSharedPointer<ApiSpec> spec, const SpecEndpoint &ep,
                           QWidget *parent, const QString &model)
    : QWidget(parent)
    , m_client(client)
    , m_ep(ep)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 14, 20, 20);
    auto *card = new QFrame(this);
    card->setObjectName(QStringLiteral("Card"));
    auto *cl = new QVBoxLayout(card);
    cl->setContentsMargins(16, 12, 16, 12);
    m_form = new SpecForm;
    m_form->setFields(spec->fields(spec->itemSchema(ep), model));
    m_form->loadSuggestions(client);
    cl->addWidget(scrollFor(m_form, card), 1);
    auto *foot = new QHBoxLayout;
    m_message = makeLabel(QString(), QStringLiteral("Muted"), card);
    m_message->setWordWrap(true);
    auto *refresh = new QToolButton(card);
    refresh->setIcon(Icons::get(QStringLiteral("refresh")));
    refresh->setToolTip(tr("Reload from the router"));
    m_revertBtn = new QPushButton(tr("Revert"), card);
    m_saveBtn = new QPushButton(Icons::get(QStringLiteral("check"), t.primaryText), tr("Save"), card);
    m_saveBtn->setObjectName(QStringLiteral("Primary"));
    m_saveBtn->setEnabled(false);
    m_revertBtn->setEnabled(false);
    m_saveBtn->setVisible(ep.methods.contains(QLatin1String("PUT")));
    m_revertBtn->setVisible(m_saveBtn->isVisible());
    foot->addWidget(m_message, 1);
    foot->addWidget(refresh);
    foot->addWidget(m_revertBtn);
    foot->addWidget(m_saveBtn);
    cl->addLayout(foot);
    root->addWidget(card, 1);

    connect(m_form, &SpecForm::modifiedChanged, this, [this](bool m) {
        m_saveBtn->setEnabled(m);
        m_revertBtn->setEnabled(m);
    });
    connect(m_saveBtn, &QPushButton::clicked, this, &SingleEditor::save);
    connect(m_revertBtn, &QPushButton::clicked, this, [this] { m_form->setValues(m_loaded); });
    connect(refresh, &QToolButton::clicked, this, &SingleEditor::reload);
    reload();
}

void SingleEditor::reload()
{
    const QString url = api(m_ep.boundPath()) + (m_ep.allOptions ? QStringLiteral("?all_options=1") : QString());
    showResult(m_message, tr("Loading…"), false);
    m_client->get(url, this, [this](const ApiResult &r) {
        if (!r.ok) {
            showResult(m_message, tr("Could not load: %1").arg(r.error), true);
            if (notOnRouter(r))
                emit unavailable(r.error);
            return;
        }
        m_loaded = r.data.isArray() ? r.data.toArray().at(0).toObject() : r.data.toObject();
        m_form->setValues(m_loaded);
        showResult(m_message, QString(), false);
    });
}

void SingleEditor::save()
{
    m_form->clearErrors();
    const QJsonObject changes = m_form->changes();
    if (changes.isEmpty())
        return;
    m_saveBtn->setEnabled(false);
    showResult(m_message, tr("Saving…"), false);
    m_client->request("PUT", api(m_ep.boundPath()), QJsonObject{{"data", changes}}, this, [this](const ApiResult &r) {
        if (!r.ok) {
            m_saveBtn->setEnabled(true);
            const QStringList rest = m_form->setErrors(r.errors);
            showResult(m_message, rest.isEmpty() ? tr("Some fields are invalid.") : rest.join(u'\n'), true);
            return;
        }
        showResult(m_message, tr("Saved."), false);
        reload();
    });
}

// ---------------------------------------------------------------------------
// ActionsPanel
// ---------------------------------------------------------------------------

ActionsPanel::ActionsPanel(RutosClient *client, QSharedPointer<ApiSpec> spec, const QList<SpecEndpoint> &actions,
                           QWidget *parent, const QString &model)
    : QWidget(parent)
    , m_client(client)
    , m_spec(spec)
{
    const ThemeTokens &t = Theme::tokens();
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    auto *content = new QWidget;
    auto *v = new QVBoxLayout(content);
    v->setContentsMargins(20, 14, 20, 20);
    v->setSpacing(12);

    for (const SpecEndpoint &ep : actions) {
        const QString name = humanize(ep.path.section(u'/', -1));
        auto *card = new Card(name, isDanger(ep.path) ? QStringLiteral("power") : QStringLiteral("activity"), content);
        if (!ep.summary.isEmpty() && ep.summary.compare(name, Qt::CaseInsensitive) != 0) {
            auto *sum = makeLabel(ep.summary, QStringLiteral("Muted"), card);
            sum->setWordWrap(true);
            card->body()->addWidget(sum);
        }
        auto *form = new SpecForm(card);
        form->setFields(spec->fields(spec->bodySchema(ep.path, QStringLiteral("POST")), model));
        form->loadSuggestions(client);
        if (!form->isEmpty())
            card->body()->addWidget(form);
        else
            form->hide();

        auto *row = new QHBoxLayout;
        auto *result = makeLabel(QString(), QStringLiteral("Muted"), card);
        result->setWordWrap(true);
        result->setTextInteractionFlags(Qt::TextSelectableByMouse);
        const bool danger = isDanger(ep.path);
        auto *btn = new QPushButton(Icons::get(ep.bodyType == QLatin1String("multipart") ? QStringLiteral("send") : QStringLiteral("activity"),
                                               danger ? t.bad : t.primaryText),
                                    ep.bodyType == QLatin1String("multipart") ? tr("Upload") : tr("Run"), card);
        btn->setObjectName(danger ? QStringLiteral("Danger") : QStringLiteral("Primary"));
        row->addWidget(result, 1);
        row->addWidget(btn, 0, Qt::AlignTop);
        card->body()->addLayout(row);
        v->addWidget(card);
        connect(btn, &QPushButton::clicked, this, [this, ep, form, btn, result] { run(ep, form, btn, result); });
    }
    v->addStretch();
    outer->addWidget(scrollFor(content, this));
}

void ActionsPanel::run(const SpecEndpoint &ep, SpecForm *form, QPushButton *btn, QLabel *result)
{
    const QString name = humanize(ep.path.section(u'/', -1));
    if (isDanger(ep.path)
        && QMessageBox::warning(this, name, tr("Run \"%1\" on the router?\nThis can change or interrupt the device.").arg(name),
                                QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel)
               != QMessageBox::Yes)
        return;

    auto onDone = [this, btn, result, name](const ApiResult &r) {
        btn->setEnabled(true);
        if (!r.ok) {
            showResult(result, tr("Failed: %1").arg(r.error), true);
            return;
        }
        // Binary answer (backup archive, troubleshoot pack): offer to save it.
        if (!r.contentType.isEmpty() && !r.contentType.contains(QLatin1String("json")) && !r.raw.isEmpty()) {
            const QString suggested = r.fileName.isEmpty() ? name.toLower().replace(u' ', u'_') : r.fileName;
            const QString file = QFileDialog::getSaveFileName(this, tr("Save file"), suggested);
            if (file.isEmpty()) {
                showResult(result, tr("Download discarded (%1 bytes).").arg(r.raw.size()), false);
                return;
            }
            QFile f(file);
            if (f.open(QIODevice::WriteOnly) && f.write(r.raw) == r.raw.size())
                showResult(result, tr("Saved %1 (%2 bytes).").arg(QFileInfo(file).fileName()).arg(r.raw.size()), false);
            else
                showResult(result, tr("Cannot write %1").arg(file), true);
            return;
        }
        const bool hasData = !(r.data.isUndefined() || r.data.isNull()
                               || (r.data.isObject() && r.data.toObject().isEmpty())
                               || (r.data.isArray() && r.data.toArray().isEmpty()));
        QString text = tr("Done in %1 ms.").arg(r.elapsedMs);
        if (hasData)
            text += u'\n' + QString::fromUtf8(QJsonDocument(r.data.isObject() ? QJsonDocument(r.data.toObject())
                                                                             : QJsonDocument(r.data.toArray()))
                                                  .toJson(QJsonDocument::Indented))
                                .left(4000);
        showResult(result, text, false);
    };

    form->clearErrors();
    btn->setEnabled(false);
    showResult(result, tr("Running…"), false);
    if (ep.bodyType == QLatin1String("multipart")) {
        const QHash<QString, QString> files = form->files();
        QString fileKey, filePath;
        for (auto it = files.begin(); it != files.end(); ++it)
            if (!it.value().isEmpty()) {
                fileKey = it.key();
                filePath = it.value();
            }
        if (filePath.isEmpty() || !QFileInfo::exists(filePath)) {
            btn->setEnabled(true);
            showResult(result, tr("Choose a file first."), true);
            return;
        }
        QHash<QString, QString> fields;
        const QJsonObject values = form->values();
        for (auto it = values.begin(); it != values.end(); ++it)
            fields.insert(it.key(), it.value().isString() ? it.value().toString() : QString::number(it.value().toDouble()));
        m_client->upload(api(ep.boundPath()), fields, fileKey, filePath, this, onDone);
        return;
    }
    const QJsonObject values = form->values();
    m_client->request("POST", api(ep.boundPath()),form->isEmpty() ? QJsonValue(QJsonObject{}) : QJsonValue(QJsonObject{{"data", values}}),
                      this, onDone);
}

// ---------------------------------------------------------------------------
// ConfigPage
// ---------------------------------------------------------------------------

QList<SpecEndpoint> ConfigPage::usableEndpoints(const ApiSpec &spec, const SpecMenuNode &node, const QString &model)
{
    QList<SpecEndpoint> out;
    for (int i : node.endpoints) {
        const SpecEndpoint &ep = spec.endpoints()[i];
        if (ep.hidden || ep.kind == SpecEndpoint::Other || !spec.supports(ep, model))
            continue;
        out << ep;
    }
    return out;
}

ConfigPage::ConfigPage(RutosClient *client, QSharedPointer<ApiSpec> spec, const SpecMenuNode &node,
                       const QString &model, QWidget *parent)
    : QWidget(parent)
{
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(0, 0, 0, 0);
    root->setSpacing(0);

    auto *head = new QHBoxLayout;
    head->setContentsMargins(20, 14, 20, 0);
    head->addWidget(makeLabel(node.path.join(QStringLiteral("  ›  ")), QStringLiteral("H2"), this));
    head->addStretch();
    root->addLayout(head);

    const QList<SpecEndpoint> eps = usableEndpoints(*spec, node, model);
    if (eps.isEmpty()) {
        auto *empty = new EmptyState(this);
        empty->set(QStringLiteral("info"), tr("Nothing to configure here"),
                   tr("This page has no API sections for %1.").arg(model.isEmpty() ? tr("this model") : model));
        root->addWidget(empty, 1);
        return;
    }

    auto *tabs = new QTabWidget(this);
    tabs->setDocumentMode(true);
    tabs->tabBar()->setExpanding(false);
    tabs->setContentsMargins(0, 6, 0, 0);
    const QColor muted = Theme::tokens().muted;

    // Top-level sections first, nested ones (with path parameters) after them.
    QList<SpecEndpoint> actions;
    QMap<QString, QList<SpecEndpoint>> nestedActions; // grouped by their parameter set
    int configTabs = 0;
    for (const SpecEndpoint &ep : eps)
        if (ep.params.isEmpty() && (ep.kind == SpecEndpoint::Collection || ep.kind == SpecEndpoint::Single))
            ++configTabs;
    for (const SpecEndpoint &ep : eps) {
        if (!ep.params.isEmpty())
            continue;
        const QString title = tabTitle(ep);
        switch (ep.kind) {
        case SpecEndpoint::Collection: {
            auto *ed = new CollectionEditor(client, spec, ep, nullptr, model);
            connect(ed, &CollectionEditor::unavailable, this, &ConfigPage::onUnavailable);
            ++m_editors;
            tabs->addTab(ed, Icons::get(QStringLiteral("list"), muted), configTabs == 1 ? tr("Configuration") : title);
            break;
        }
        case SpecEndpoint::Single: {
            auto *ed = new SingleEditor(client, spec, ep, nullptr, model);
            connect(ed, &SingleEditor::unavailable, this, &ConfigPage::onUnavailable);
            ++m_editors;
            tabs->addTab(ed, Icons::get(QStringLiteral("edit"), muted), configTabs == 1 ? tr("Settings") : title);
            break;
        }
        case SpecEndpoint::Status:
            tabs->addTab(new JsonTableView(client, api(ep.boundPath())), Icons::get(QStringLiteral("activity"), muted), title);
            break;
        case SpecEndpoint::Action:
            actions << ep;
            break;
        case SpecEndpoint::Other:
            break;
        }
    }
    for (const SpecEndpoint &ep : eps) {
        if (ep.params.isEmpty())
            continue;
        if (ep.kind == SpecEndpoint::Action) {
            QStringList key;
            for (const SpecParam &p : ep.params)
                key << p.name + u'=' + p.source;
            nestedActions[key.join(u';')] << ep;
            continue;
        }
        const QString icon = ep.kind == SpecEndpoint::Status ? QStringLiteral("activity") : QStringLiteral("list");
        tabs->addTab(new ParamView(client, spec, {ep}, model), Icons::get(icon, muted), tabTitle(ep));
    }
    if (!actions.isEmpty())
        tabs->addTab(new ActionsPanel(client, spec, actions, nullptr, model), Icons::get(QStringLiteral("power"), muted),
                     tr("Actions (%1)").arg(actions.size()));
    for (auto it = nestedActions.begin(); it != nestedActions.end(); ++it)
        tabs->addTab(new ParamView(client, spec, it.value(), model), Icons::get(QStringLiteral("power"), muted),
                     tr("Actions · %1").arg(it.value().first().params.last().label));

    // Tabs, or (when the router has none of this page's settings) a "not installed" note.
    m_path = node.path;
    auto *stack = new QStackedWidget(this);
    m_content = tabs;
    stack->addWidget(tabs);
    auto *note = new QWidget(stack);
    auto *nl = new QVBoxLayout(note);
    m_notInstalled = new EmptyState(note);
    nl->addStretch();
    nl->addWidget(m_notInstalled);
    auto *btnRow = new QHBoxLayout;
    auto *openPackages = new QPushButton(Icons::get(QStringLiteral("package")), tr("Open Packages"), note);
    btnRow->addStretch();
    btnRow->addWidget(openPackages);
    btnRow->addStretch();
    nl->addLayout(btnRow);
    nl->addStretch();
    stack->addWidget(note);
    connect(openPackages, &QPushButton::clicked, this, [this] { emit packagesRequested(featureName(m_path)); });
    root->addWidget(stack, 1);
}

void ConfigPage::onUnavailable(const QString &error)
{
    // Only when every settings tab is missing: a page with some data stays usable.
    if (++m_unavailableCount < m_editors || m_unavailable)
        return;
    m_unavailable = true;
    m_notInstalled->set(QStringLiteral("package"), tr("Not installed on this router"),
                        tr("The router has no %1 (it answers: %2). Many features are optional packages: "
                           "install it from Packages, then open this page again.")
                            .arg(featureName(m_path), error),
                        Theme::tokens().warn);
    if (auto *stack = qobject_cast<QStackedWidget *>(m_content->parentWidget()))
        stack->setCurrentIndex(1);
}

QString ConfigPage::featureName(const QStringList &menuPath)
{
    // The deepest title that names a feature, not a generic tab ("General", "Settings", ...).
    static const QStringList generic{"general", "settings", "setup", "configuration", "config", "global", "status",
                                     "overview", "actions", "conditions", "instances"};
    for (qsizetype i = menuPath.size() - 1; i >= 0; --i)
        if (!generic.contains(menuPath.at(i).toLower()))
            return menuPath.at(i);
    return menuPath.value(0);
}

QString ConfigPage::searchWords(const ApiSpec &spec, const SpecMenuNode &node, const QString &model)
{
    QStringList words;
    for (const SpecEndpoint &ep : usableEndpoints(spec, node, model)) {
        const QJsonObject schema = ep.kind == SpecEndpoint::Action ? spec.bodySchema(ep.path, QStringLiteral("POST"))
                                                                   : spec.itemSchema(ep);
        for (const SpecField &f : spec.fields(schema, model))
            words << f.label << f.key;
    }
    return words.join(u'\n');
}

QString ConfigPage::tabTitle(const SpecEndpoint &ep)
{
    QString title = prettySummary(ep.summary);
    if (title.isEmpty())
        title = humanize(ep.path.section(u'/', -2, -2));
    if (title.size() > 48)
        title = title.left(46) + QStringLiteral("…");
    return title;
}

// ---------------------------------------------------------------------------
// ParamView
// ---------------------------------------------------------------------------

ParamView::ParamView(RutosClient *client, QSharedPointer<ApiSpec> spec, const QList<SpecEndpoint> &eps,
                     const QString &model, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
    , m_spec(spec)
    , m_eps(eps)
    , m_model(model)
{
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(0, 0, 0, 0);
    root->setSpacing(0);

    // Parent pickers
    auto *bar = new QFrame(this);
    auto *bl = new QHBoxLayout(bar);
    bl->setContentsMargins(20, 12, 20, 0);
    bl->setSpacing(10);
    for (const SpecParam &p : eps.first().params) {
        bl->addWidget(makeLabel(p.label, QStringLiteral("Muted"), bar));
        auto *combo = new QComboBox(bar);
        combo->setMinimumWidth(220);
        combo->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
        combo->setToolTip(tr("Entries of %1").arg(p.source));
        bl->addWidget(combo);
        m_combos << combo;
        connect(combo, &QComboBox::currentIndexChanged, this, &ParamView::rebuild);
    }
    auto *refresh = new QToolButton(bar);
    refresh->setIcon(Icons::get(QStringLiteral("refresh")));
    refresh->setToolTip(tr("Reload the list"));
    bl->addWidget(refresh);
    bl->addStretch();
    root->addWidget(bar);
    connect(refresh, &QToolButton::clicked, this, &ParamView::loadChoices);

    m_body = new QWidget(this);
    auto *body = new QVBoxLayout(m_body);
    body->setContentsMargins(0, 0, 0, 0);
    m_empty = new EmptyState(m_body);
    m_empty->set(QStringLiteral("refresh"), tr("Loading…"), QString());
    body->addWidget(m_empty);
    root->addWidget(m_body, 1);

    loadChoices();
}

void ParamView::loadChoices()
{
    const QList<SpecParam> params = m_eps.first().params;
    for (int i = 0; i < params.size(); ++i) {
        const SpecParam p = params[i];
        QComboBox *combo = m_combos[i];
        m_client->get(api(p.source), this, [this, p, combo](const ApiResult &r) {
            const QString keep = combo->currentData().toString();
            QSignalBlocker block(combo);
            combo->clear();
            const QJsonArray items = r.data.isArray() ? r.data.toArray() : QJsonArray{};
            for (const QJsonValue &v : items) {
                const QJsonObject o = v.toObject();
                const QString value = o.value(p.field).isString() ? o.value(p.field).toString()
                                                                  : QString::number(o.value(p.field).toDouble());
                QString name;
                for (const char *k : {"name", "title", "description", "ssid", "interface"})
                    if (name.isEmpty())
                        name = o.value(QLatin1String(k)).toString();
                combo->addItem(name.isEmpty() || name == value ? value : QStringLiteral("%1  (%2)").arg(name, value), value);
            }
            const int idx = combo->findData(keep);
            combo->setCurrentIndex(idx >= 0 ? idx : (combo->count() ? 0 : -1));
            block.unblock();
            if (!r.ok)
                m_empty->set(QStringLiteral("info"), tr("Could not list %1").arg(p.label), r.error, Theme::tokens().warn);
            rebuild();
        });
    }
}

void ParamView::rebuild()
{
    QHash<QString, QString> values;
    const QList<SpecParam> params = m_eps.first().params;
    for (int i = 0; i < params.size(); ++i) {
        const QString v = m_combos[i]->currentData().toString();
        if (v.isEmpty()) {
            if (m_current) {
                m_current->deleteLater();
                m_current = nullptr;
            }
            m_empty->set(QStringLiteral("list"), tr("No %1 yet").arg(params[i].label),
                         tr("Create one first: this section belongs to an entry of %1.").arg(params[i].source));
            m_empty->show();
            return;
        }
        values.insert(params[i].name, v);
    }

    QList<SpecEndpoint> bound = m_eps;
    for (SpecEndpoint &ep : bound)
        ep.bound = values;
    QWidget *w = nullptr;
    const SpecEndpoint &ep = bound.first();
    switch (ep.kind) {
    case SpecEndpoint::Collection:
        w = new CollectionEditor(m_client, m_spec, ep, m_body, m_model);
        break;
    case SpecEndpoint::Single:
        w = new SingleEditor(m_client, m_spec, ep, m_body, m_model);
        break;
    case SpecEndpoint::Status:
        w = new JsonTableView(m_client, api(ep.boundPath()), m_body);
        break;
    case SpecEndpoint::Action:
        w = new ActionsPanel(m_client, m_spec, bound, m_body, m_model);
        break;
    case SpecEndpoint::Other:
        break;
    }
    if (m_current)
        m_current->deleteLater();
    m_current = w;
    m_empty->hide();
    if (w)
        m_body->layout()->addWidget(w);
}
