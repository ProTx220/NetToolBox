#include "LogView.h"
#include "Icons.h"
#include "TableTools.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"

#include <QComboBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMenu>
#include <QRegularExpression>
#include <QScrollBar>
#include <QSortFilterProxyModel>
#include <QSpinBox>
#include <QStackedWidget>
#include <QStandardItemModel>
#include <QTabBar>
#include <QTableView>
#include <QTimer>
#include <QToolButton>
#include <QUrl>
#include <QVBoxLayout>

namespace {
constexpr int SeverityRole = Qt::UserRole + 1;
constexpr int KeyRole = Qt::UserRole + 2;
enum Col { ColDate, ColGroup, ColType, ColSender, ColEvent, ColCount };

struct GroupDef {
    const char *key;
    const char *title;
};
const GroupDef kGroups[] = {
    {"", "All"}, {"system", "System"}, {"events", "Events"}, {"connections", "Connections"}, {"network", "Network"},
};

QString cap(QString s)
{
    if (!s.isEmpty())
        s[0] = s[0].toUpper();
    return s;
}
} // namespace

LogView::Severity LogView::severityOf(const QString &type, const QString &text)
{
    static const QRegularExpression bad(
        QStringLiteral(R"(\b(err|error|errors|fail|failed|failure|crit|critical|alert|emerg|fatal|lost|denied|refused)\b)"),
        QRegularExpression::CaseInsensitiveOption);
    static const QRegularExpression warn(
        QStringLiteral(R"(\b(warn|warning|disconnected|down|unreachable|timeout|timed out|bad|blocked|reboot|rebooting|high)\b)"),
        QRegularExpression::CaseInsensitiveOption);
    if (bad.match(type).hasMatch())
        return Severity::Error;
    if (warn.match(type).hasMatch())
        return Severity::Warning;
    if (bad.match(text).hasMatch())
        return Severity::Error;
    if (warn.match(text).hasMatch())
        return Severity::Warning;
    return Severity::Info;
}

LogView::LogView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 20);
    root->setSpacing(10);

    // Toolbar: groups · search · level · limit · follow · refresh
    auto *bar = new QHBoxLayout;
    bar->setSpacing(6);
    auto *seg = new QFrame(this);
    seg->setObjectName(QStringLiteral("SegmentedFrame"));
    auto *segL = new QHBoxLayout(seg);
    segL->setContentsMargins(0, 0, 0, 0);
    m_groups = new QTabBar(seg);
    m_groups->setObjectName(QStringLiteral("Segmented"));
    m_groups->setDrawBase(false);
    m_groups->setExpanding(false);
    for (const GroupDef &g : kGroups) {
        const int i = m_groups->addTab(tr(g.title));
        m_groups->setTabData(i, QString::fromLatin1(g.key));
    }
    segL->addWidget(m_groups);
    bar->addWidget(seg);
    bar->addStretch();

    m_search = new QLineEdit(this);
    m_search->setPlaceholderText(tr("Search on the router"));
    m_search->setClearButtonEnabled(true);
    m_search->setMinimumWidth(120);
    m_search->setMaximumWidth(240);
    m_search->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    m_level = new QComboBox(this);
    m_level->addItem(tr("All levels"));
    m_level->addItem(Icons::get(QStringLiteral("info"), t.warn), tr("Warnings + errors"));
    m_level->addItem(Icons::get(QStringLiteral("x"), t.bad), tr("Errors only"));
    m_limit = new QSpinBox(this);
    m_limit->setRange(50, 10000);
    m_limit->setSingleStep(250);
    m_limit->setValue(500);
    m_limit->setPrefix(tr("last "));
    m_limit->setToolTip(tr("How many of the newest entries to load"));
    m_follow = new QToolButton(this);
    m_follow->setIcon(Icons::get(QStringLiteral("activity")));
    m_follow->setText(tr("Follow"));
    m_follow->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_follow->setCheckable(true);
    m_follow->setChecked(true);
    m_follow->setToolTip(tr("Reload every 5 s and highlight new entries"));
    m_refreshBtn = new QToolButton(this);
    m_refreshBtn->setIcon(Icons::get(QStringLiteral("refresh")));
    m_refreshBtn->setToolTip(tr("Reload now (F5)"));
    m_refreshBtn->setShortcut(QKeySequence::Refresh);
    // Row 1: groups · follow · refresh. Row 2: search · level · limit (groups never get squeezed).
    bar->addWidget(m_follow);
    bar->addWidget(m_refreshBtn);
    root->addLayout(bar);
    auto *filters = new QHBoxLayout;
    filters->setSpacing(6);
    m_search->setMaximumWidth(QWIDGETSIZE_MAX);
    filters->addWidget(m_search, 1);
    filters->addWidget(m_level);
    filters->addWidget(m_limit);
    root->addLayout(filters);

    m_info = makeLabel(QString(), QStringLiteral("Muted"), this);
    root->addWidget(m_info);
    m_error = makeLabel(QString(), QStringLiteral("Error"), this);
    m_error->setWordWrap(true);
    m_error->hide();
    root->addWidget(m_error);

    auto *card = new QFrame(this);
    card->setObjectName(QStringLiteral("Card"));
    auto *cardL = new QVBoxLayout(card);
    cardL->setContentsMargins(1, 1, 1, 1);
    m_model = new QStandardItemModel(0, ColCount, this);
    m_model->setHorizontalHeaderLabels({tr("Date"), tr("Group"), tr("Type"), tr("Sender"), tr("Event")});
    m_proxy = new QSortFilterProxyModel(this);
    m_proxy->setSourceModel(m_model);
    m_proxy->setFilterKeyColumn(ColDate);
    m_proxy->setFilterRole(SeverityRole);
    m_view = new QTableView(card);
    m_view->setModel(m_proxy);
    m_view->setSortingEnabled(true);
    m_view->sortByColumn(-1, Qt::AscendingOrder); // router order (newest first) until a header is clicked
    m_view->setAlternatingRowColors(true);
    m_view->setShowGrid(false);
    m_view->setWordWrap(false);
    m_view->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_view->setSelectionMode(QAbstractItemView::ExtendedSelection);
    m_view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_view->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
    m_view->setHorizontalScrollMode(QAbstractItemView::ScrollPerPixel);
    m_view->verticalHeader()->hide();
    m_view->verticalHeader()->setDefaultSectionSize(26);
    m_view->horizontalHeader()->setStretchLastSection(true);
    m_view->horizontalHeader()->setHighlightSections(false);
    m_view->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_view->setColumnWidth(ColDate, 150);
    m_view->setColumnWidth(ColGroup, 100);
    m_view->setColumnWidth(ColType, 90);
    m_view->setColumnWidth(ColSender, 130);
    m_view->setContextMenuPolicy(Qt::CustomContextMenu);
    TableTools::installCopyShortcut(m_view);
    TableTools::installColumnChooser(m_view, QStringLiteral("events_log"));
    connect(m_view, &QTableView::customContextMenuRequested, this, [this](const QPoint &pos) {
        QMenu menu(this);
        const QModelIndex idx = m_view->indexAt(pos);
        if (idx.isValid()) {
            const QString sender = m_proxy->index(idx.row(), ColSender).data().toString();
            if (!sender.isEmpty())
                menu.addAction(Icons::get(QStringLiteral("search")), tr("Show only “%1”").arg(sender), this,
                               [this, sender] { setSearch(sender); });
            menu.addSeparator();
        }
        TableTools::addCopyActions(&menu, m_view, pos,
                                   QStringLiteral("events_log_") + (m_group.isEmpty() ? QStringLiteral("all") : m_group));
        menu.exec(m_view->viewport()->mapToGlobal(pos));
    });

    m_empty = new EmptyState(card);
    m_empty->set(QStringLiteral("refresh"), tr("Loading…"), QString());
    m_stack = new QStackedWidget(card);
    m_stack->addWidget(m_view);
    m_stack->addWidget(m_empty);
    m_stack->setCurrentWidget(m_empty);
    cardL->addWidget(m_stack);
    root->addWidget(card, 1);

    m_timer = new QTimer(this);
    m_timer->setInterval(5000);
    connect(m_timer, &QTimer::timeout, this, &LogView::refresh);
    m_searchDelay = new QTimer(this);
    m_searchDelay->setSingleShot(true);
    m_searchDelay->setInterval(400);
    connect(m_searchDelay, &QTimer::timeout, this, [this] {
        m_seen.clear();
        m_loaded = false;
        refresh();
    });

    connect(m_groups, &QTabBar::currentChanged, this, [this](int i) {
        m_group = m_groups->tabData(i).toString();
        m_view->setColumnHidden(ColGroup, !m_group.isEmpty());
        m_seen.clear();
        m_loaded = false;
        m_model->removeRows(0, m_model->rowCount());
        refresh();
    });
    connect(m_search, &QLineEdit::textChanged, m_searchDelay, qOverload<>(&QTimer::start));
    connect(m_level, &QComboBox::currentIndexChanged, this, [this](int i) {
        static const QString patterns[] = {QString(), QStringLiteral("^[12]$"), QStringLiteral("^2$")};
        m_proxy->setFilterRegularExpression(patterns[qBound(0, i, 2)]);
        m_info->setText(tr("%1 entries shown").arg(m_proxy->rowCount()));
    });
    connect(m_limit, &QSpinBox::editingFinished, this, &LogView::refresh);
    connect(m_follow, &QToolButton::toggled, this, [this](bool on) {
        if (on) {
            m_timer->start();
            refresh();
        } else {
            m_timer->stop();
        }
    });
    connect(m_refreshBtn, &QToolButton::clicked, this, &LogView::refresh);

    m_timer->start();
    QTimer::singleShot(0, this, &LogView::refresh);
}

void LogView::setGroup(const QString &group)
{
    for (int i = 0; i < m_groups->count(); ++i)
        if (m_groups->tabData(i).toString() == group)
            m_groups->setCurrentIndex(i);
}

void LogView::setSearch(const QString &text)
{
    m_search->setText(text);
    m_searchDelay->start(0);
}

void LogView::setLevel(Level level)
{
    m_level->setCurrentIndex(int(level));
}

int LogView::rowCount() const
{
    return m_proxy->rowCount();
}

QString LogView::endpoint() const
{
    QString path = QStringLiteral("/api/events_log/config");
    if (!m_group.isEmpty())
        path += u'/' + m_group;
    path += QStringLiteral("?limit=%1&sortby=id&orderby=desc").arg(m_limit->value());
    const QString q = m_search->text().trimmed();
    if (!q.isEmpty())
        path += QStringLiteral("&search=") + QString::fromLatin1(QUrl::toPercentEncoding(q));
    return path;
}

void LogView::refresh()
{
    if (!m_client || m_inFlight)
        return;
    m_inFlight = true;
    const int generation = ++m_generation;
    m_client->get(endpoint(), this, [this, generation](const ApiResult &r) {
        m_inFlight = false;
        onData(r, generation);
    });
}

void LogView::onData(const ApiResult &r, int generation)
{
    const ThemeTokens &t = Theme::tokens();
    if (generation != m_generation)
        return;
    if (!r.ok) {
        if (m_loaded && m_model->rowCount() > 0) {
            m_error->setText(tr("Reload failed: %1").arg(r.error));
            m_error->show();
            return;
        }
        if (r.errorCode == 122 || r.httpStatus == 404) {
            m_empty->set(QStringLiteral("info"), tr("Not available on this router"),
                         tr("This firmware has no events log API (/api/events_log)."), t.warn);
            m_follow->setChecked(false);
        } else {
            m_empty->set(QStringLiteral("x"), tr("Could not load the log"), r.error, t.bad);
        }
        m_stack->setCurrentWidget(m_empty);
        return;
    }
    m_error->hide();

    const QJsonArray arr = r.data.toArray();
    // Keep the reader's place: remember the selection and how far down they were.
    QSet<QString> selected;
    for (const QModelIndex &i : m_view->selectionModel()->selectedRows())
        selected << i.data(KeyRole).toString();
    QScrollBar *vs = m_view->verticalScrollBar();
    const int scroll = vs->value();

    const bool firstLoad = !m_loaded;
    m_newCount = 0;
    m_model->removeRows(0, m_model->rowCount());
    QFont bold = m_view->font();
    bold.setWeight(QFont::Medium);
    QColor fresh = t.accent;
    fresh.setAlpha(t.dark ? 46 : 30);
    for (const QJsonValue &v : arr) {
        const QJsonObject e = v.toObject();
        const QString group = e.value(QStringLiteral("group")).toString(m_group);
        const QString key = group + u'|' + e.value(QStringLiteral("id")).toVariant().toString() + u'|'
                            + e.value(QStringLiteral("date")).toString();
        const QString type = e.value(QStringLiteral("type")).toString();
        const QString text = e.value(QStringLiteral("event")).toString();
        const Severity sev = severityOf(type, text);
        const bool isNew = !firstLoad && !m_seen.contains(key);
        m_seen.insert(key);
        m_newCount += isNew ? 1 : 0;

        QList<QStandardItem *> row;
        const QStringList cells{e.value(QStringLiteral("date")).toString(), cap(group), cap(type),
                                e.value(QStringLiteral("event_type")).toString(), text};
        for (int c = 0; c < ColCount; ++c) {
            auto *it = new QStandardItem(cells[c]);
            it->setData(key, KeyRole);
            if (c == ColDate)
                it->setData(int(sev), SeverityRole);
            if (c == ColType || c == ColEvent) {
                if (sev == Severity::Error)
                    it->setForeground(t.bad);
                else if (sev == Severity::Warning)
                    it->setForeground(t.warn);
            }
            if (c == ColDate || c == ColGroup)
                it->setForeground(t.muted);
            if (isNew) {
                it->setBackground(fresh);
                it->setFont(bold);
            }
            if (c == ColEvent)
                it->setToolTip(text);
            row << it;
        }
        m_model->appendRow(row);
    }
    m_loaded = true;

    // New rows arrive on top (newest first): shift the scroll so the same rows stay in view.
    if (scroll > 0)
        vs->setValue(scroll + m_newCount * m_view->verticalHeader()->defaultSectionSize());
    for (int r2 = 0; r2 < m_proxy->rowCount(); ++r2)
        if (selected.contains(m_proxy->index(r2, 0).data(KeyRole).toString()))
            m_view->selectionModel()->select(m_proxy->index(r2, 0),
                                             QItemSelectionModel::Select | QItemSelectionModel::Rows);

    if (m_model->rowCount() == 0) {
        m_empty->set(QStringLiteral("log"), tr("No entries"),
                     m_search->text().isEmpty() ? tr("The log is empty.") : tr("Nothing matches “%1”.").arg(m_search->text()));
        m_stack->setCurrentWidget(m_empty);
    } else {
        m_stack->setCurrentWidget(m_view);
    }
    QString info = tr("%1 entries shown · %2 ms").arg(m_proxy->rowCount()).arg(r.elapsedMs);
    if (m_newCount > 0)
        info += tr("  ·  %n new", nullptr, m_newCount);
    if (arr.size() >= m_limit->value())
        info += tr("  ·  older entries not loaded (raise the limit)");
    m_info->setText(info);
    emit loaded(m_proxy->rowCount());
}
