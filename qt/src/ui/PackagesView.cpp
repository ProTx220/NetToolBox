#include "PackagesView.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"
#include "core/Format.h"
#include "core/JsonUtil.h"

#include <QFileDialog>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPushButton>
#include <QSplitter>
#include <QStackedWidget>
#include <QStyle>
#include <QTableWidget>
#include <QToolButton>
#include <QVBoxLayout>

namespace {
enum Col { CName, CStatus, CInstalled, CAvailable, CSize, CCount };
constexpr int NameRole = Qt::UserRole + 1;
constexpr int InstalledRole = Qt::UserRole + 2;

const QString kStatus = QStringLiteral("/api/package_manager/all_packages/status");
const QString kActions = QStringLiteral("/api/package_manager/actions/");

// RutOS 7.24+: "type" 1..8 / "type_str" (PENDING, AVAILABLE, INSTALLED, PENDING_ERRORED,
// INSTALLING, UPDATING, REMOVING, ERRORED). Older firmware: installed / installed_version.
QString typeStr(const QJsonObject &p)
{
    QString s = p.value(u"type_str").toString().toUpper();
    if (s.isEmpty() && p.value(u"type").isDouble()) {
        static const char *names[] = {"", "PENDING", "AVAILABLE", "INSTALLED", "PENDING_ERRORED",
                                      "INSTALLING", "UPDATING", "REMOVING", "ERRORED"};
        const int t = p.value(u"type").toInt();
        if (t >= 1 && t <= 8)
            s = QLatin1String(names[t]);
    }
    return s;
}

bool installed(const QJsonObject &p)
{
    const QString ts = typeStr(p);
    if (!ts.isEmpty())
        return ts == QLatin1String("INSTALLED") || ts == QLatin1String("UPDATING") || ts == QLatin1String("REMOVING");
    if (p.contains(u"installed"))
        return p.value(u"installed").toBool() || p.value(u"installed").toString() == QLatin1String("1");
    return !p.value(u"installed_version").toString().isEmpty();
}

bool upgradable(const QJsonObject &p)
{
    return p.value(u"upgrade").toBool();
}
} // namespace

void PackagesView::setSearch(const QString &text)
{
    m_search->setText(text);
    m_search->setFocus();
}

QString PackagesView::nameOf(const QJsonObject &p)
{
    for (const char *k : {"name", "package", "pkg_name", "id", "title"})
        if (p.contains(QLatin1String(k)) && p.value(QLatin1String(k)).isString())
            return p.value(QLatin1String(k)).toString();
    return {};
}

PackagesView::PackagesView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 16, 20, 20);
    root->setSpacing(10);

    // Toolbar
    auto *bar = new QHBoxLayout;
    m_search = new QLineEdit(this);
    m_search->setPlaceholderText(tr("Search packages"));
    m_search->setClearButtonEnabled(true);
    m_search->setMaximumWidth(280);
    m_search->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    m_installedOnly = new QToolButton(this);
    m_installedOnly->setText(tr("Installed only"));
    m_installedOnly->setCheckable(true);
    auto *refresh = new QToolButton(this);
    refresh->setIcon(Icons::get(QStringLiteral("refresh")));
    refresh->setToolTip(tr("Reload the list from the router"));
    auto *server = new QToolButton(this);
    server->setIcon(Icons::get(QStringLiteral("download")));
    server->setText(tr("Check server"));
    server->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    server->setToolTip(tr("Refresh the package list from Teltonika's package server (router needs internet)"));
    auto *upload = new QPushButton(Icons::get(QStringLiteral("upload")), tr("Install from file…"), this);
    bar->addWidget(m_search);
    bar->addWidget(m_installedOnly);
    bar->addStretch();
    bar->addWidget(refresh);
    bar->addWidget(server);
    bar->addWidget(upload);
    root->addLayout(bar);

    auto *split = new QSplitter(Qt::Horizontal, this);
    split->setChildrenCollapsible(false);
    split->setHandleWidth(12);

    // Table
    auto *listCard = new QFrame(split);
    listCard->setObjectName(QStringLiteral("Card"));
    auto *ll = new QVBoxLayout(listCard);
    ll->setContentsMargins(1, 1, 1, 1);
    auto *stack = new QStackedWidget(listCard);
    m_table = new QTableWidget(0, CCount, stack);
    m_table->setHorizontalHeaderLabels({tr("Package"), tr("Status"), tr("Installed"), tr("Available"), tr("Size")});
    m_table->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_table->setSelectionMode(QAbstractItemView::SingleSelection);
    m_table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_table->setShowGrid(false);
    m_table->setAlternatingRowColors(true);
    m_table->setSortingEnabled(true);
    m_table->verticalHeader()->hide();
    m_table->verticalHeader()->setDefaultSectionSize(28);
    m_table->horizontalHeader()->setStretchLastSection(true);
    m_table->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_empty = new EmptyState(stack);
    m_empty->set(QStringLiteral("package"), tr("Loading packages…"), QString());
    stack->addWidget(m_table);
    stack->addWidget(m_empty);
    stack->setCurrentWidget(m_empty);
    ll->addWidget(stack);
    split->addWidget(listCard);

    // Details + actions
    auto *detailCard = new Card(tr("Package"), QStringLiteral("package"), split);
    m_details = makeLabel(tr("Select a package to see its details."), QStringLiteral("Muted"), detailCard);
    m_details->setWordWrap(true);
    m_details->setTextFormat(Qt::RichText);
    m_details->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_details->setAlignment(Qt::AlignTop | Qt::AlignLeft);
    detailCard->body()->addWidget(m_details, 1);
    auto *btns = new QHBoxLayout;
    m_install = new QPushButton(Icons::get(QStringLiteral("download"), t.primaryText), tr("Install"), detailCard);
    m_install->setObjectName(QStringLiteral("Primary"));
    m_update = new QPushButton(Icons::get(QStringLiteral("refresh")), tr("Update"), detailCard);
    m_remove = new QPushButton(Icons::get(QStringLiteral("trash"), t.bad), tr("Remove"), detailCard);
    m_remove->setObjectName(QStringLiteral("Danger"));
    btns->addWidget(m_install);
    btns->addWidget(m_update);
    btns->addStretch();
    btns->addWidget(m_remove);
    detailCard->body()->addLayout(btns);
    split->addWidget(detailCard);
    split->setStretchFactor(0, 3);
    split->setStretchFactor(1, 2);
    root->addWidget(split, 1);

    m_status = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_status->setWordWrap(true);
    root->addWidget(m_status);

    connect(m_search, &QLineEdit::textChanged, this, &PackagesView::applyFilter);
    connect(m_installedOnly, &QToolButton::toggled, this, &PackagesView::applyFilter);
    connect(refresh, &QToolButton::clicked, this, [this] { reload(false); });
    connect(server, &QToolButton::clicked, this, [this] { reload(true); });
    connect(upload, &QPushButton::clicked, this, &PackagesView::uploadPackage);
    connect(m_table, &QTableWidget::itemSelectionChanged, this, &PackagesView::updateDetails);
    connect(m_install, &QPushButton::clicked, this, [this] {
        runAction(QStringLiteral("install_package"), nameOf(currentPackage()), {{"custom", "0"}});
    });
    connect(m_update, &QPushButton::clicked, this, [this] {
        runAction(QStringLiteral("update_package"), nameOf(currentPackage()));
    });
    connect(m_remove, &QPushButton::clicked, this, [this] {
        const QString name = nameOf(currentPackage());
        if (QMessageBox::question(this, tr("Remove package"), tr("Remove %1 from the router?").arg(name)) == QMessageBox::Yes)
            runAction(QStringLiteral("remove_package"), name);
    });
    m_empty->setProperty("stack", QVariant::fromValue<QObject *>(stack));

    updateDetails();
    reload(false);
}

void PackagesView::setBusy(bool busy, const QString &text)
{
    m_busy = busy;
    m_status->setText(text);
    updateDetails();
}

void PackagesView::reload(bool fromServer)
{
    setBusy(true, fromServer ? tr("Asking the package server… this can take a while.") : tr("Loading packages…"));
    m_client->get(kStatus + (fromServer ? QStringLiteral("?refresh_package_list=1") : QString()), this,
                  [this](const ApiResult &r) {
                      setBusy(false);
                      if (!r.ok) {
                          m_empty->set(QStringLiteral("info"), tr("Package list not available"), r.error,
                                       Theme::tokens().warn);
                          if (auto *s = qobject_cast<QStackedWidget *>(m_empty->property("stack").value<QObject *>()))
                              s->setCurrentWidget(m_empty);
                          return;
                      }
                      QJsonArray list;
                      if (r.data.isArray()) {
                          list = r.data.toArray();
                      } else {
                          // Some firmwares return { "name": {...}, ... }
                          const QJsonObject o = r.data.toObject();
                          for (auto it = o.begin(); it != o.end(); ++it) {
                              QJsonObject p = it.value().toObject();
                              if (!p.contains(u"name"))
                                  p.insert(QStringLiteral("name"), it.key());
                              list.append(p);
                          }
                      }
                      fill(list);
                  });
}

void PackagesView::fill(const QJsonArray &packages)
{
    const QString keep = nameOf(currentPackage());
    m_packages = packages;
    const ThemeTokens &t = Theme::tokens();
    m_table->setSortingEnabled(false);
    m_table->setRowCount(int(packages.size()));
    int installedCount = 0, updates = 0;
    for (int r = 0; r < packages.size(); ++r) {
        const QJsonObject p = packages.at(r).toObject();
        const bool inst = installed(p);
        const bool upg = upgradable(p);
        installedCount += inst;
        updates += upg;
        // Readable name ("Relay configuration") when the firmware gives one; the id stays the key.
        const QString pretty = p.value(u"tlt_name").toString();
        auto *name = new QTableWidgetItem(pretty.isEmpty() ? nameOf(p) : pretty);
        name->setData(NameRole, nameOf(p));
        if (!pretty.isEmpty())
            name->setToolTip(nameOf(p));
        QFont f = name->font();
        if (inst)
            f.setWeight(QFont::Medium);
        name->setFont(f);
        const QString ts = typeStr(p);
        QString statusText = upg ? tr("Update available") : inst ? tr("Installed") : tr("Available");
        QColor statusColor = upg ? t.warn : inst ? t.good : t.muted;
        if (ts == QLatin1String("PENDING") || ts == QLatin1String("INSTALLING")) {
            statusText = tr("Installing…");
            statusColor = t.accent;
        } else if (ts == QLatin1String("UPDATING")) {
            statusText = tr("Updating…");
            statusColor = t.accent;
        } else if (ts == QLatin1String("REMOVING")) {
            statusText = tr("Removing…");
            statusColor = t.accent;
        } else if (ts.contains(QLatin1String("ERROR"))) {
            statusText = tr("Error");
            statusColor = t.bad;
        }
        auto *status = new QTableWidgetItem(statusText);
        status->setForeground(statusColor);
        status->setData(InstalledRole, inst);
        bool okSize = false;
        const double size = JsonUtil::number(p.value(u"size"), &okSize);
        auto *sizeItem = new QTableWidgetItem(okSize ? Format::bytes(size) : QString());
        sizeItem->setData(Qt::UserRole, size);
        m_table->setItem(r, CName, name);
        m_table->setItem(r, CStatus, status);
        // 7.24+ has one "version": the installed one for installed packages, else the offered one.
        const QString instVer = p.contains(u"installed_version") ? p.value(u"installed_version").toString()
                                                                 : (inst ? p.value(u"version").toString() : QString());
        const QString availVer = p.contains(u"installed_version") || !inst ? p.value(u"version").toString() : QString();
        m_table->setItem(r, CInstalled, new QTableWidgetItem(instVer));
        m_table->setItem(r, CAvailable, new QTableWidgetItem(availVer));
        m_table->setItem(r, CSize, sizeItem);
    }
    m_table->setSortingEnabled(true);
    m_table->sortByColumn(CName, Qt::AscendingOrder);
    m_table->resizeColumnsToContents();
    if (auto *s = qobject_cast<QStackedWidget *>(m_empty->property("stack").value<QObject *>())) {
        if (packages.isEmpty()) {
            m_empty->set(QStringLiteral("package"), tr("No packages"),
                         tr("The router reported no packages. Try \"Check server\"."));
            s->setCurrentWidget(m_empty);
        } else {
            s->setCurrentWidget(m_table);
        }
    }
    m_status->setText(tr("%1 packages · %2 installed · %3 updates").arg(packages.size()).arg(installedCount).arg(updates));
    for (int r = 0; r < m_table->rowCount(); ++r)
        if (m_table->item(r, CName)->data(NameRole).toString() == keep)
            m_table->selectRow(r);
    applyFilter();
}

void PackagesView::applyFilter()
{
    const QString s = m_search->text();
    for (int r = 0; r < m_table->rowCount(); ++r) {
        const QString name = m_table->item(r, CName)->text();
        const bool inst = m_table->item(r, CStatus)->data(InstalledRole).toBool();
        m_table->setRowHidden(r, (!s.isEmpty() && !name.contains(s, Qt::CaseInsensitive))
                                     || (m_installedOnly->isChecked() && !inst));
    }
}

QJsonObject PackagesView::currentPackage() const
{
    const int row = m_table->currentRow();
    if (row < 0 || !m_table->item(row, CName) || m_table->selectedItems().isEmpty())
        return {};
    const QString name = m_table->item(row, CName)->data(NameRole).toString();
    for (const QJsonValue &v : m_packages)
        if (nameOf(v.toObject()) == name)
            return v.toObject();
    return {};
}

void PackagesView::updateDetails()
{
    const QJsonObject p = currentPackage();
    const bool has = !p.isEmpty();
    const bool inst = installed(p);
    m_install->setEnabled(has && !inst && !m_busy);
    m_update->setEnabled(has && upgradable(p) && !m_busy);
    m_remove->setEnabled(has && inst && !m_busy);
    if (!has) {
        m_details->setText(tr("Select a package to see its details."));
        return;
    }
    QStringList rows;
    auto add = [&](const QString &label, const QString &value) {
        if (!value.isEmpty())
            rows << QStringLiteral("<tr><td style='padding:2px 14px 2px 0; color:%1'>%2</td><td>%3</td></tr>")
                        .arg(Theme::css(Theme::tokens().muted), label, value.toHtmlEscaped());
    };
    add(tr("Description"), p.value(u"description").toString());
    add(tr("Installed"), p.value(u"installed_version").toString());
    add(tr("Available"), p.value(u"version").toString());
    bool ok = false;
    const double size = JsonUtil::number(p.value(u"size"), &ok);
    add(tr("Download size"), ok ? Format::bytes(size) : QString());
    const double isize = JsonUtil::number(p.value(u"installed_size"), &ok);
    add(tr("Installed size"), ok ? Format::bytes(isize) : QString());
    add(tr("Depends on"), p.value(u"depends").toString());
    add(tr("License"), p.value(u"license").toString());
    if (p.value(u"reboot").toBool())
        add(tr("Note"), tr("The router reboots after installing this package."));
    else if (p.value(u"network_restart").toBool())
        add(tr("Note"), tr("The network restarts after installing this package."));
    m_details->setText(QStringLiteral("<p style='font-size:12pt; font-weight:600'>%1</p><table>%2</table>")
                           .arg(nameOf(p).toHtmlEscaped(), rows.join(QString())));
}

void PackagesView::runAction(const QString &action, const QString &package, const QJsonObject &extra)
{
    if (package.isEmpty())
        return;
    QJsonObject data = extra;
    data.insert(QStringLiteral("package"), package);
    const QString verb = action.section(u'_', 0, 0);
    setBusy(true, tr("%1 %2… the router may need a minute.").arg(Format::humanizeKey(verb), package));
    m_client->post(kActions + action, QJsonObject{{"data", data}}, this, [this, package, verb](const ApiResult &r) {
        setBusy(false, r.ok ? tr("%1: %2 done.").arg(package, verb) : tr("%1 failed: %2").arg(package, r.error));
        if (r.ok) {
            reload(false);
            emit packagesChanged();
        }
    });
}

void PackagesView::uploadPackage()
{
    const QString file = QFileDialog::getOpenFileName(this, tr("Package file"), QString(),
                                                      tr("Packages (*.ipk *.tar.gz *.zip);;All files (*)"));
    if (file.isEmpty())
        return;
    setBusy(true, tr("Uploading %1…").arg(file));
    m_client->upload(kActions + QStringLiteral("upload_package"), {}, QStringLiteral("file"), file, this,
                     [this](const ApiResult &r) {
                         if (!r.ok) {
                             setBusy(false, tr("Upload failed: %1").arg(r.error));
                             return;
                         }
                         // The router answers with the uploaded package(s); install them offline.
                         const QJsonArray uploaded = r.data.isArray() ? r.data.toArray() : QJsonArray{r.data};
                         const QString name = nameOf(uploaded.at(0).toObject());
                         if (name.isEmpty()) {
                             setBusy(false, tr("Uploaded. Install it from the list."));
                             reload(false);
                             return;
                         }
                         setBusy(false);
                         runAction(QStringLiteral("install_package"), name, {{"custom", "1"}});
                     });
}
