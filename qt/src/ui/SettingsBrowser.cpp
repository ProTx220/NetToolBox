#include "SettingsBrowser.h"
#include "ConfigPage.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/SpecProvider.h"

#include <QFileDialog>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QSplitter>
#include <QStackedWidget>
#include <QTabWidget>
#include <QTreeWidget>
#include <QTreeWidgetItemIterator>
#include <QVBoxLayout>

#include <algorithm>
#include <functional>
#include <utility>
#include <vector>

namespace {
constexpr int PathRole = Qt::UserRole + 1;
constexpr int UsableRole = Qt::UserRole + 2;

QString iconFor(const QString &top)
{
    if (top == QLatin1String("Status"))
        return QStringLiteral("dashboard");
    if (top == QLatin1String("Network"))
        return QStringLiteral("network");
    if (top == QLatin1String("Services"))
        return QStringLiteral("plug");
    if (top == QLatin1String("System"))
        return QStringLiteral("settings");
    return QStringLiteral("list");
}
} // namespace

SettingsBrowser::SettingsBrowser(RutosClient *client, SpecProvider *provider, const QString &model, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
    , m_provider(provider)
    , m_model(model)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(0, 0, 0, 0);
    m_outer = new QStackedWidget(this);
    root->addWidget(m_outer);

    // Loading / error state
    auto *statePage = new QWidget(m_outer);
    auto *sl = new QVBoxLayout(statePage);
    m_state = new EmptyState(statePage);
    sl->addWidget(m_state, 1);
    m_stateButtons = new QWidget(statePage);
    auto *bl = new QHBoxLayout(m_stateButtons);
    bl->addStretch();
    auto *retry = new QPushButton(Icons::get(QStringLiteral("refresh")), tr("Try again"), m_stateButtons);
    auto *fromFile = new QPushButton(Icons::get(QStringLiteral("list")), tr("Load specification file…"), m_stateButtons);
    bl->addWidget(retry);
    bl->addWidget(fromFile);
    bl->addStretch();
    sl->addWidget(m_stateButtons);
    sl->addStretch(1);
    m_outer->addWidget(statePage);

    // Main: tree + pages
    m_main = new QWidget(m_outer);
    auto *ml = new QHBoxLayout(m_main);
    ml->setContentsMargins(0, 0, 0, 0);
    ml->setSpacing(0);
    auto *split = new QSplitter(Qt::Horizontal, m_main);
    split->setChildrenCollapsible(false);
    split->setHandleWidth(1);

    auto *left = new QFrame(split);
    left->setObjectName(QStringLiteral("Sidebar"));
    left->setMinimumWidth(230);
    left->setMaximumWidth(360);
    auto *ll = new QVBoxLayout(left);
    ll->setContentsMargins(10, 12, 10, 10);
    ll->setSpacing(8);
    m_search = new QLineEdit(left);
    m_search->setPlaceholderText(tr("Search pages and fields"));
    m_search->setClearButtonEnabled(true);
    m_search->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    ll->addWidget(m_search);
    m_tree = new QTreeWidget(left);
    m_tree->setObjectName(QStringLiteral("NavList"));
    m_tree->setHeaderHidden(true);
    m_tree->setIndentation(14);
    m_tree->setIconSize(QSize(16, 16));
    m_tree->setFocusPolicy(Qt::NoFocus);
    ll->addWidget(m_tree, 1);
    m_info = makeLabel(QString(), QStringLiteral("Muted"), left);
    m_info->setWordWrap(true);
    QFont small = m_info->font();
    small.setPointSizeF(small.pointSizeF() - 1);
    m_info->setFont(small);
    ll->addWidget(m_info);
    split->addWidget(left);

    m_pages = new QStackedWidget(split);
    m_welcome = new EmptyState(m_pages);
    m_pages->addWidget(m_welcome);
    split->addWidget(m_pages);
    split->setStretchFactor(1, 1);
    split->setSizes({260, 900});
    ml->addWidget(split);
    m_outer->addWidget(m_main);

    connect(m_tree, &QTreeWidget::itemClicked, this, &SettingsBrowser::openItem);
    connect(m_search, &QLineEdit::textChanged, this, &SettingsBrowser::filter);
    connect(retry, &QPushButton::clicked, this, &SettingsBrowser::retryRequested);
    connect(fromFile, &QPushButton::clicked, this, [this] {
        const QString file = QFileDialog::getOpenFileName(this, tr("RutOS API specification"), SpecProvider::cacheDir(),
                                                          tr("OpenAPI JSON (*.json)"));
        if (!file.isEmpty())
            m_provider->loadFile(file);
    });

    connect(provider, &SpecProvider::progress, this, [this](const QString &text) {
        if (!m_spec)
            showState(QStringLiteral("refresh"), tr("Preparing router settings"), text, false);
    });
    connect(provider, &SpecProvider::failed, this, [this](const QString &error) {
        if (!m_spec)
            showState(QStringLiteral("info"), tr("API specification not available"),
                      tr("%1\n\nThe settings pages are generated from Teltonika's API specification for this "
                         "model and firmware. Check the internet connection or load a specification file.")
                          .arg(error),
                      true);
    });
    connect(provider, &SpecProvider::ready, this, &SettingsBrowser::onReady);

    if (provider->spec())
        onReady(provider->spec());
    else
        showState(QStringLiteral("refresh"), tr("Preparing router settings"),
                  tr("Identifying the router model and firmware…"), false);
}

void SettingsBrowser::showState(const QString &icon, const QString &title, const QString &text, bool actions)
{
    m_state->set(icon, title, text, actions ? Theme::tokens().warn : QColor());
    m_stateButtons->setVisible(actions);
    m_outer->setCurrentIndex(0);
}

void SettingsBrowser::onReady(QSharedPointer<ApiSpec> spec)
{
    m_spec = spec;
    m_pageCache.clear();
    m_fieldIndex.clear();
    while (m_pages->count() > 1) {
        QWidget *w = m_pages->widget(1);
        m_pages->removeWidget(w);
        w->deleteLater();
    }
    buildTree();
    int pages = 0;
    QTreeWidgetItemIterator it(m_tree);
    for (; *it; ++it)
        if ((*it)->data(0, UsableRole).toBool())
            ++pages;
    m_info->setText(tr("RutOS %1 · API v%2 · %3 pages%4\n%5")
                        .arg(spec->firmware(), spec->apiVersion())
                        .arg(pages)
                        .arg(m_model.isEmpty() ? QString() : tr(" for %1").arg(m_model), spec->sourceName));
    m_welcome->set(QStringLiteral("settings"), tr("Router settings"),
                   tr("Pick a page on the left, or search for a setting.\nEverything here is read from and written "
                      "to the router through its API."));
    m_pages->setCurrentWidget(m_welcome);
    m_outer->setCurrentIndex(1);
    if (!m_pendingPath.isEmpty())
        openPath(std::exchange(m_pendingPath, {}));
}

void SettingsBrowser::buildTree()
{
    m_tree->clear();
    // Same top-level order as the WebUI.
    std::vector<const SpecMenuNode *> tops;
    for (const SpecMenuNode &top : m_spec->menu().children)
        tops.push_back(&top);
    static const QStringList order{"Status", "Network", "Services", "System"};
    std::stable_sort(tops.begin(), tops.end(), [](const SpecMenuNode *a, const SpecMenuNode *b) {
        const auto rank = [](const QString &t) {
            const qsizetype i = order.indexOf(t);
            return i < 0 ? 99 : int(i);
        };
        return rank(a->title) < rank(b->title);
    });
    for (const SpecMenuNode *topPtr : tops) {
        const SpecMenuNode &top = *topPtr;
        if (top.title == QLatin1String("Other"))
            continue;
        auto *item = new QTreeWidgetItem;
        if (addNode(item, top)) {
            item->setIcon(0, Icons::get(iconFor(top.title)));
            m_tree->addTopLevelItem(item);
        } else {
            delete item;
        }
    }
    // Keep the "Other" bucket (endpoints without a menu) at the very end.
    for (const SpecMenuNode &top : m_spec->menu().children) {
        if (top.title != QLatin1String("Other"))
            continue;
        auto *item = new QTreeWidgetItem;
        if (addNode(item, top)) {
            item->setIcon(0, Icons::get(QStringLiteral("code")));
            m_tree->addTopLevelItem(item);
        } else {
            delete item;
        }
    }
}

bool SettingsBrowser::addNode(QTreeWidgetItem *item, const SpecMenuNode &node)
{
    const bool usable = !ConfigPage::usableEndpoints(*m_spec, node, m_model).isEmpty();
    item->setText(0, node.title);
    item->setToolTip(0, node.path.join(QStringLiteral(" › ")));
    item->setData(0, PathRole, node.path.join(QChar(0x1f)));
    item->setData(0, UsableRole, usable);
    bool any = usable;
    for (const SpecMenuNode &child : node.children) {
        auto *c = new QTreeWidgetItem;
        if (addNode(c, child)) {
            item->addChild(c);
            any = true;
        } else {
            delete c;
        }
    }
    if (!usable && item->childCount() > 0) {
        QFont f = item->font(0);
        f.setWeight(QFont::Medium);
        item->setFont(0, f);
    }
    return any;
}

const SpecMenuNode *SettingsBrowser::nodeFor(const QStringList &path) const
{
    const SpecMenuNode *node = &m_spec->menu();
    for (const QString &title : path) {
        const SpecMenuNode *next = nullptr;
        for (const SpecMenuNode &c : node->children)
            if (c.title == title)
                next = &c;
        if (!next)
            return nullptr;
        node = next;
    }
    return node;
}

void SettingsBrowser::openItem(QTreeWidgetItem *item)
{
    if (!item || !m_spec)
        return;
    if (!item->data(0, UsableRole).toBool()) {
        item->setExpanded(!item->isExpanded());
        return;
    }
    const QString key = item->data(0, PathRole).toString();
    QWidget *page = m_pageCache.value(key);
    if (!page) {
        const SpecMenuNode *node = nodeFor(key.split(QChar(0x1f)));
        if (!node)
            return;
        page = new ConfigPage(m_client, m_spec, *node, m_model, m_pages);
        m_pages->addWidget(page);
        m_pageCache.insert(key, page);
    }
    m_pages->setCurrentWidget(page);
}

void SettingsBrowser::setModel(const QString &model)
{
    if (model == m_model)
        return;
    m_model = model;
    if (m_spec)
        onReady(m_spec);
}

void SettingsBrowser::openPath(const QStringList &path)
{
    if (!m_spec) {
        m_pendingPath = path; // opened as soon as the spec is ready
        return;
    }
    // "…/Backup#Actions" also selects the tab whose title starts with "Actions".
    QStringList menu = path;
    QString tab;
    if (!menu.isEmpty() && menu.last().contains(u'#')) {
        tab = menu.last().section(u'#', 1);
        menu.last() = menu.last().section(u'#', 0, 0);
    }
    const QString key = menu.join(QChar(0x1f));
    QTreeWidgetItemIterator it(m_tree);
    for (; *it; ++it)
        if ((*it)->data(0, PathRole).toString() == key) {
            for (QTreeWidgetItem *p = (*it)->parent(); p; p = p->parent())
                p->setExpanded(true);
            m_tree->setCurrentItem(*it);
            openItem(*it);
            if (!tab.isEmpty())
                if (auto *tabs = m_pages->currentWidget()->findChild<QTabWidget *>())
                    for (int i = 0; i < tabs->count(); ++i)
                        if (tabs->tabText(i).startsWith(tab, Qt::CaseInsensitive))
                            tabs->setCurrentIndex(i);
            return;
        }
}

void SettingsBrowser::buildFieldIndex()
{
    // Page key -> every field label and key on it, so "mtu" or "apn" finds the right page.
    QTreeWidgetItemIterator it(m_tree);
    for (; *it; ++it) {
        if (!(*it)->data(0, UsableRole).toBool())
            continue;
        const QString key = (*it)->data(0, PathRole).toString();
        const SpecMenuNode *node = nodeFor(key.split(QChar(0x1f)));
        if (!node)
            continue;
        m_fieldIndex.insert(key, ConfigPage::searchWords(*m_spec, *node, m_model));
    }
}

void SettingsBrowser::filter(const QString &text)
{
    if (!text.isEmpty() && m_fieldIndex.isEmpty() && m_spec)
        buildFieldIndex();
    // An item stays visible when it (its menu path or one of its fields), or something below it, matches.
    std::function<bool(QTreeWidgetItem *)> apply = [&](QTreeWidgetItem *item) -> bool {
        bool childMatch = false;
        for (int i = 0; i < item->childCount(); ++i)
            childMatch |= apply(item->child(i));
        const bool self = text.isEmpty() || item->toolTip(0).contains(text, Qt::CaseInsensitive)
                          || m_fieldIndex.value(item->data(0, PathRole).toString()).contains(text, Qt::CaseInsensitive);
        item->setHidden(!(self || childMatch));
        if (!text.isEmpty())
            item->setExpanded(childMatch);
        return self || childMatch;
    };
    for (int i = 0; i < m_tree->topLevelItemCount(); ++i)
        apply(m_tree->topLevelItem(i));
    if (text.isEmpty())
        m_tree->collapseAll();
}
