#include "SpecForm.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include <QAction>
#include <QCheckBox>
#include <QComboBox>
#include <QDoubleValidator>
#include <QFileDialog>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QIntValidator>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QMenu>
#include <QPushButton>
#include <QStyle>
#include <QToolButton>
#include <QVBoxLayout>
#include <QDateTime>
#include <QPointer>
#include <QSet>

#include "api/RutosClient.h"

#include <utility>

namespace {
QString text(const QJsonValue &v)
{
    switch (v.type()) {
    case QJsonValue::String:
        return v.toString();
    case QJsonValue::Bool:
        return v.toBool() ? QStringLiteral("1") : QStringLiteral("0");
    case QJsonValue::Double: {
        const double d = v.toDouble();
        return d == qint64(d) ? QString::number(qint64(d)) : QString::number(d);
    }
    case QJsonValue::Array: {
        QStringList parts;
        for (const QJsonValue &e : v.toArray())
            parts << text(e);
        return parts.join(QStringLiteral(", "));
    }
    case QJsonValue::Object:
        return QString::fromUtf8(QJsonDocument(v.toObject()).toJson(QJsonDocument::Compact));
    default:
        return {};
    }
}

QStringList asList(const QJsonValue &v)
{
    if (v.isArray()) {
        QStringList out;
        for (const QJsonValue &e : v.toArray())
            out << text(e);
        return out;
    }
    const QString s = text(v);
    return s.isEmpty() ? QStringList{} : QStringList{s};
}

bool isEmptyValue(const QJsonValue &v)
{
    return v.isUndefined() || v.isNull() || (v.isString() && v.toString().isEmpty())
           || (v.isArray() && v.toArray().isEmpty());
}

bool sameValue(const QJsonValue &a, const QJsonValue &b)
{
    if (isEmptyValue(a) && isEmptyValue(b))
        return true;
    if (a.isArray() || b.isArray())
        return asList(a) == asList(b);
    return text(a) == text(b);
}

// Multi-choice picker: a button that opens a menu of checkable items.
class MultiSelect : public QToolButton
{
public:
    MultiSelect(const SpecField &f, QWidget *parent)
        : QToolButton(parent)
        , m_field(f)
    {
        setPopupMode(QToolButton::InstantPopup);
        setToolButtonStyle(Qt::ToolButtonTextOnly);
        setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        setStyleSheet(QStringLiteral("QToolButton { text-align: left; border: 1px solid %1; padding: 5px 8px; background: %2; }")
                          .arg(Theme::css(Theme::tokens().borderStrong), Theme::css(Theme::tokens().surface2)));
        auto *menu = new QMenu(this);
        for (const QString &v : f.enumValues) {
            QAction *a = menu->addAction(f.enumPretty.value(v, v));
            a->setCheckable(true);
            a->setData(v);
            connect(a, &QAction::toggled, this, [this] {
                refreshText();
                emit changed();
            });
        }
        setMenu(menu);
        refreshText();
    }
    QStringList selected() const
    {
        QStringList out;
        for (QAction *a : menu()->actions())
            if (a->isChecked())
                out << a->data().toString();
        return out;
    }
    void setSelected(const QStringList &values)
    {
        for (const QString &v : values) {
            bool found = false;
            for (QAction *a : menu()->actions())
                found |= a->data().toString() == v;
            if (!found) {
                QAction *a = menu()->addAction(v);
                a->setCheckable(true);
                a->setData(v);
                connect(a, &QAction::toggled, this, [this] {
                    refreshText();
                    emit changed();
                });
            }
        }
        for (QAction *a : menu()->actions()) {
            QSignalBlocker b(a);
            a->setChecked(values.contains(a->data().toString()));
        }
        refreshText();
    }
    std::function<void()> changed = [] {};

    // Options discovered later (e.g. interface names read from the router).
    void addOptions(const QStringList &values)
    {
        for (const QString &v : values) {
            bool found = false;
            for (QAction *a : menu()->actions())
                found |= a->data().toString() == v;
            if (found)
                continue;
            QAction *a = menu()->addAction(m_field.enumPretty.value(v, v));
            a->setCheckable(true);
            a->setData(v);
            connect(a, &QAction::toggled, this, [this] {
                refreshText();
                emit changed();
            });
        }
    }

private:
    void refreshText()
    {
        QStringList names;
        for (QAction *a : menu()->actions())
            if (a->isChecked())
                names << a->text();
        setText(names.isEmpty() ? QObject::tr("— none —") : names.join(QStringLiteral(", ")));
    }
    void emitChanged() { changed(); }
    SpecField m_field;
};

// Values the router itself can offer for a field: firewall zones and logical interfaces.
// The spec does not link these fields to their source, so this goes by key and label.
struct Suggestion {
    QString source; // API path, e.g. "/api/firewall/zones/config"
    QString field;  // item field holding the value
};

Suggestion suggestionFor(const SpecField &f)
{
    if (f.readOnly || (!f.enumValues.isEmpty() && f.enumValues != QStringList{QString()}))
        return {};
    if (f.inputType != QLatin1String("input") && f.inputType != QLatin1String("predefined-input"))
        return {};
    const QString key = f.key.toLower();
    const QString label = f.label.toLower();
    static const QSet<QString> zoneKeys{"src", "dest", "dest_local", "fwzone", "in", "out", "zone"};
    if (zoneKeys.contains(key) && label.contains(QLatin1String("zone")))
        return {QStringLiteral("/api/firewall/zones/config"), QStringLiteral("name")};
    static const QSet<QString> ifaceKeys{"interface", "network", "iface", "net", "interfaces", "wan_interface",
                                         "lan_mark", "interface_mark"};
    if (ifaceKeys.contains(key)
        && (label.contains(QLatin1String("interface")) || label.contains(QLatin1String("network"))))
        return {QStringLiteral("/api/interfaces/config"), QStringLiteral("id")};
    return {};
}

// Router answers cached for a minute, shared by every form of the same connection.
struct SuggestionCache {
    QStringList values;
    qint64 at = 0;
    QList<std::function<void(const QStringList &)>> waiting;
    bool loading = false;
};
QHash<QPair<const void *, QString>, SuggestionCache> &suggestionCache()
{
    static QHash<QPair<const void *, QString>, SuggestionCache> cache;
    return cache;
}
} // namespace

SpecForm::SpecForm(QWidget *parent)
    : QWidget(parent)
{
    m_layout = new QVBoxLayout(this);
    m_layout->setContentsMargins(0, 0, 0, 0);
    m_layout->setSpacing(2);
}

void SpecForm::setFields(const QList<SpecField> &fields)
{
    while (QLayoutItem *it = m_layout->takeAt(0)) {
        if (QWidget *w = it->widget())
            w->deleteLater();
        delete it;
    }
    m_rows.clear();
    m_baseline = {};

    QString group;
    for (const SpecField &f : fields) {
        if (!f.group.isEmpty() && f.group != group) {
            group = f.group;
            auto *g = makeLabel(group, QStringLiteral("Caption"), this);
            g->setContentsMargins(0, 12, 0, 2);
            m_layout->addWidget(g);
        }
        Row row;
        row.field = f;
        row.container = new QWidget(this);
        auto *grid = new QGridLayout(row.container);
        grid->setContentsMargins(0, 4, 0, 4);
        grid->setHorizontalSpacing(16);
        grid->setVerticalSpacing(2);

        auto *label = new QLabel(f.label + (f.required ? QStringLiteral(" *") : QString()), row.container);
        label->setFixedWidth(190);
        label->setWordWrap(true);
        label->setToolTip(QStringLiteral("%1\n\n%2").arg(f.key, f.description));
        grid->addWidget(label, 0, 0, Qt::AlignTop | Qt::AlignLeft);

        row.editor = makeEditor(row);
        grid->addWidget(row.editor, 0, 1);
        if (!f.description.isEmpty()) {
            auto *help = makeLabel(f.description, QStringLiteral("Muted"), row.container);
            help->setWordWrap(true);
            help->setMinimumWidth(10);
            help->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
            QFont small = help->font();
            small.setPointSizeF(small.pointSizeF() - 1);
            help->setFont(small);
            grid->addWidget(help, 1, 1);
        }
        row.error = makeLabel(QString(), QStringLiteral("Error"), row.container);
        row.error->setWordWrap(true);
        row.error->hide();
        grid->addWidget(row.error, 2, 1);
        grid->setColumnStretch(1, 1);

        m_layout->addWidget(row.container);
        m_rows << row;
    }
    m_layout->addStretch();
    // A freshly built form is "unchanged" until the user edits it.
    for (const Row &r : std::as_const(m_rows))
        m_baseline.insert(r.field.key, editorValue(r));
    m_lastModified = false;
    updateVisibility();
}

QWidget *SpecForm::makeEditor(Row &row)
{
    const SpecField &f = row.field;
    QWidget *w = nullptr;
    const QString it = f.inputType;
    auto onChange = [this] {
        if (m_loading)
            return;
        updateVisibility();
        emitModified();
    };

    const Suggestion sug = suggestionFor(f);
    if (!sug.source.isEmpty()) {
        row.suggest = sug.source;
        row.suggestField = sug.field;
        if (f.isArray) {
            auto *ms = new MultiSelect(f, row.container);
            ms->changed = onChange;
            w = ms;
        } else {
            auto *combo = new QComboBox(row.container);
            combo->setEditable(true);
            combo->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
            combo->setMinimumContentsLength(14);
            combo->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
            combo->addItem(f.enumPretty.value(QString(), QObject::tr("— not set —")), QString());
            combo->setToolTip(QObject::tr("Pick one of the router's entries, or type a value"));
            connect(combo, &QComboBox::currentIndexChanged, this, onChange);
            connect(combo, &QComboBox::editTextChanged, this, onChange);
            w = combo;
        }
        w->setEnabled(!f.readOnly);
        return w;
    }

    if (it == QLatin1String("switch")) {
        // No text on the box itself: a long checkbox label cannot wrap and would widen the form.
        auto *cb = new QCheckBox(row.container);
        cb->setToolTip(f.description);
        connect(cb, &QCheckBox::toggled, this, onChange);
        w = cb;
    } else if (it == QLatin1String("multiselect") || (f.isArray && !f.enumValues.isEmpty())) {
        auto *ms = new MultiSelect(f, row.container);
        ms->changed = onChange;
        w = ms;
    } else if (it == QLatin1String("select") || it == QLatin1String("predefined-input")) {
        auto *combo = new QComboBox(row.container);
        combo->setEditable(it == QLatin1String("predefined-input") || f.enumValues.isEmpty());
        // Long option texts must not widen the whole form.
        combo->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
        combo->setMinimumContentsLength(14);
        combo->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        if (!f.required && !f.enumValues.contains(QString()))
            combo->addItem(f.enumPretty.value(QString(), QObject::tr("— not set —")), QString());
        for (const QString &v : f.enumValues)
            combo->addItem(f.enumPretty.value(v, v.isEmpty() ? QObject::tr("— not set —") : v), v);
        connect(combo, &QComboBox::currentIndexChanged, this, onChange);
        connect(combo, &QComboBox::editTextChanged, this, onChange);
        w = combo;
    } else if (it == QLatin1String("file")) {
        auto *box = new QWidget(row.container);
        auto *h = new QHBoxLayout(box);
        h->setContentsMargins(0, 0, 0, 0);
        auto *path = new QLineEdit(box);
        path->setObjectName(QStringLiteral("filePath"));
        path->setPlaceholderText(QObject::tr("Choose a file…"));
        auto *browse = new QPushButton(QObject::tr("Browse…"), box);
        h->addWidget(path, 1);
        h->addWidget(browse);
        connect(browse, &QPushButton::clicked, this, [this, path] {
            const QString file = QFileDialog::getOpenFileName(this, QObject::tr("Choose file"));
            if (!file.isEmpty())
                path->setText(file);
        });
        connect(path, &QLineEdit::textChanged, this, onChange);
        w = box;
    } else {
        auto *edit = new QLineEdit(row.container);
        if (f.isArray)
            edit->setPlaceholderText(QObject::tr("Several values: separate with commas"));
        if (f.type == QLatin1String("integer"))
            edit->setValidator(new QIntValidator(edit));
        else if (f.type == QLatin1String("number"))
            edit->setValidator(new QDoubleValidator(edit));
        if (f.secret) {
            edit->setEchoMode(QLineEdit::Password);
            QAction *eye = edit->addAction(Icons::get(QStringLiteral("eye"), Theme::tokens().muted), QLineEdit::TrailingPosition);
            eye->setCheckable(true);
            connect(eye, &QAction::toggled, edit, [edit](bool on) {
                edit->setEchoMode(on ? QLineEdit::Normal : QLineEdit::Password);
            });
        }
        if (f.defaultValue.isString() || f.defaultValue.isDouble())
            edit->setPlaceholderText(QObject::tr("Default: %1").arg(text(f.defaultValue)));
        connect(edit, &QLineEdit::textChanged, this, onChange);
        w = edit;
    }
    w->setEnabled(!f.readOnly);
    return w;
}

QJsonValue SpecForm::editorValue(const Row &row) const
{
    const SpecField &f = row.field;
    if (auto *cb = qobject_cast<QCheckBox *>(row.editor)) {
        if (f.type == QLatin1String("boolean"))
            return cb->isChecked();
        return cb->isChecked() ? QStringLiteral("1") : QStringLiteral("0");
    }
    if (auto *ms = dynamic_cast<MultiSelect *>(row.editor))
        return QJsonArray::fromStringList(ms->selected());
    if (auto *combo = qobject_cast<QComboBox *>(row.editor)) {
        QString v = combo->currentData().toString();
        if (combo->isEditable() && combo->currentText() != combo->itemText(combo->currentIndex()))
            v = combo->currentText();
        else if (combo->isEditable() && combo->currentData().isNull())
            v = combo->currentText();
        if (f.isArray)
            return QJsonArray::fromStringList(v.isEmpty() ? QStringList{} : QStringList{v});
        return v;
    }
    if (auto *path = row.editor->findChild<QLineEdit *>(QStringLiteral("filePath")))
        return path->text();
    if (auto *edit = qobject_cast<QLineEdit *>(row.editor)) {
        const QString t = edit->text().trimmed();
        if (f.isArray) {
            QStringList parts;
            for (const QString &p : t.split(u',', Qt::SkipEmptyParts))
                if (!p.trimmed().isEmpty())
                    parts << p.trimmed();
            return QJsonArray::fromStringList(parts);
        }
        if (f.type == QLatin1String("object")) {
            const QJsonDocument doc = QJsonDocument::fromJson(t.toUtf8());
            return doc.isObject() ? QJsonValue(doc.object()) : QJsonValue(t);
        }
        if ((f.type == QLatin1String("integer") || f.type == QLatin1String("number")) && !t.isEmpty()) {
            bool ok = false;
            const double d = t.toDouble(&ok);
            if (ok)
                return d;
        }
        return edit->text();
    }
    return {};
}

void SpecForm::setEditorValue(Row &row, const QJsonValue &v)
{
    const SpecField &f = row.field;
    if (auto *cb = qobject_cast<QCheckBox *>(row.editor)) {
        const QString s = text(v);
        cb->setChecked(s == QLatin1String("1") || s == QLatin1String("true") || s == QLatin1String("on")
                       || s == QLatin1String("yes"));
        return;
    }
    if (auto *ms = dynamic_cast<MultiSelect *>(row.editor)) {
        ms->setSelected(asList(v));
        return;
    }
    if (auto *combo = qobject_cast<QComboBox *>(row.editor)) {
        const QString s = f.isArray ? asList(v).value(0) : text(v);
        int idx = combo->findData(s);
        if (idx < 0 && !s.isEmpty()) {
            combo->addItem(f.enumPretty.value(s, s), s);
            idx = combo->count() - 1;
        }
        combo->setCurrentIndex(qMax(0, idx));
        return;
    }
    if (auto *path = row.editor->findChild<QLineEdit *>(QStringLiteral("filePath"))) {
        path->clear();
        return;
    }
    if (auto *edit = qobject_cast<QLineEdit *>(row.editor))
        edit->setText(text(v));
}

void SpecForm::setValues(const QJsonObject &values)
{
    m_loading = true;
    m_baseline = values;
    for (Row &r : m_rows) {
        QJsonValue v = values.value(r.field.key);
        if (v.isUndefined() && !r.field.defaultValue.isUndefined() && !r.field.defaultValue.isNull())
            v = r.field.defaultValue;
        setEditorValue(r, v);
    }
    // The baseline is exactly what the editors now show (including defaults for options the router
    // did not send), so untouched fields never count as changes and are never written back.
    m_baseline = QJsonObject();
    for (const Row &r : std::as_const(m_rows))
        m_baseline.insert(r.field.key, editorValue(r));
    m_loading = false;
    clearErrors();
    updateVisibility();
    m_lastModified = false;
    emit modifiedChanged(false);
}

void SpecForm::loadSuggestions(RutosClient *client)
{
    QSet<QString> sources;
    for (const Row &r : std::as_const(m_rows))
        if (!r.suggest.isEmpty())
            sources.insert(r.suggest + u'|' + r.suggestField);

    QPointer<SpecForm> self(this);
    for (const QString &s : std::as_const(sources)) {
        const QString source = s.section(u'|', 0, 0);
        const QString field = s.section(u'|', 1);
        auto apply = [self, source, field](const QStringList &values) {
            if (!self)
                return;
            const bool loading = self->m_loading;
            self->m_loading = true; // adding options is not an edit
            for (Row &r : self->m_rows) {
                if (r.suggest != source || r.suggestField != field)
                    continue;
                if (auto *ms = dynamic_cast<MultiSelect *>(r.editor)) {
                    ms->addOptions(values);
                } else if (auto *combo = qobject_cast<QComboBox *>(r.editor)) {
                    QSignalBlocker block(combo);
                    const QString current = combo->currentText();
                    for (const QString &v : values)
                        if (combo->findData(v) < 0)
                            combo->addItem(v, v);
                    combo->setEditText(current);
                }
            }
            self->m_loading = loading;
        };
        SuggestionCache &c = suggestionCache()[{client, s}];
        const qint64 now = QDateTime::currentMSecsSinceEpoch();
        if (c.at && now - c.at < 60000) {
            apply(c.values);
            continue;
        }
        c.waiting << apply;
        if (c.loading)
            continue;
        c.loading = true;
        const QPair<const void *, QString> key{client, s};
        client->get(source, client, [key, field](const ApiResult &r) {
            SuggestionCache &c = suggestionCache()[key];
            c.loading = false;
            c.at = QDateTime::currentMSecsSinceEpoch();
            c.values.clear();
            for (const QJsonValue &v : r.data.toArray()) {
                const QString val = v.toObject().value(field).toString();
                if (!val.isEmpty() && !c.values.contains(val))
                    c.values << val;
            }
            for (const auto &fn : std::exchange(c.waiting, {}))
                fn(c.values);
        });
    }
}

QJsonObject SpecForm::values() const
{
    QJsonObject out;
    for (const Row &r : m_rows) {
        if (r.field.inputType == QLatin1String("file") || r.container->isHidden() || r.field.readOnly)
            continue;
        const QJsonValue v = editorValue(r);
        if (!isEmptyValue(v))
            out.insert(r.field.key, v);
    }
    return out;
}

QJsonObject SpecForm::changes() const
{
    QJsonObject out;
    for (const Row &r : m_rows) {
        if (r.field.inputType == QLatin1String("file") || r.container->isHidden() || r.field.readOnly)
            continue;
        const QJsonValue v = editorValue(r);
        if (!sameValue(v, m_baseline.value(r.field.key)))
            out.insert(r.field.key, v);
    }
    return out;
}

QHash<QString, QString> SpecForm::files() const
{
    QHash<QString, QString> out;
    for (const Row &r : m_rows)
        if (r.field.inputType == QLatin1String("file"))
            out.insert(r.field.key, editorValue(r).toString());
    return out;
}

const SpecForm::Row *SpecForm::row(const QString &key) const
{
    for (const Row &r : m_rows)
        if (r.field.key == key)
            return &r;
    return nullptr;
}

bool SpecForm::conditionHolds(const QJsonObject &cond) const
{
    for (auto it = cond.begin(); it != cond.end(); ++it) {
        const Row *other = row(it.key());
        if (!other)
            continue; // unknown field: do not hide anything because of it
        const QStringList current = asList(editorValue(*other));
        const QStringList wanted = asList(it.value());
        bool match = false;
        for (const QString &w : wanted) {
            if (w.startsWith(u'!'))
                match |= !current.contains(w.mid(1));
            else
                match |= current.contains(w) || (w.isEmpty() && current.isEmpty());
        }
        if (!match)
            return false;
    }
    return true;
}

void SpecForm::updateVisibility()
{
    for (Row &r : m_rows) {
        bool visible = r.field.depends.isEmpty();
        for (const QJsonObject &c : std::as_const(r.field.depends))
            visible |= conditionHolds(c);
        r.container->setVisible(visible);
    }
}

void SpecForm::emitModified()
{
    const bool now = isModified();
    if (now != m_lastModified) {
        m_lastModified = now;
        emit modifiedChanged(now);
    }
}

QStringList SpecForm::setErrors(const QJsonArray &errors)
{
    clearErrors();
    QStringList unmatched;
    for (const QJsonValue &e : errors) {
        const QJsonObject o = e.toObject();
        const QString msg = o.value(u"error").toString();
        const QString source = o.value(u"source").toString();
        bool shown = false;
        for (Row &r : m_rows) {
            if (!source.isEmpty() && r.field.key == source) {
                r.error->setText(msg);
                r.error->show();
                r.editor->setProperty("error", true);
                r.editor->style()->unpolish(r.editor);
                r.editor->style()->polish(r.editor);
                shown = true;
            }
        }
        if (!shown)
            unmatched << (source.isEmpty() ? msg : QStringLiteral("%1: %2").arg(source, msg));
    }
    return unmatched;
}

void SpecForm::clearErrors()
{
    for (Row &r : m_rows) {
        r.error->hide();
        if (r.editor->property("error").toBool()) {
            r.editor->setProperty("error", false);
            r.editor->style()->unpolish(r.editor);
            r.editor->style()->polish(r.editor);
        }
    }
}
