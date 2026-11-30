#include "SnapshotsView.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/RutosClient.h"

#include <QDesktopServices>
#include <QDir>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QMap>
#include <QMenu>
#include <QMessageBox>
#include <QProgressBar>
#include <QPushButton>
#include <QSettings>
#include <QSplitter>
#include <QStandardPaths>
#include <QTreeWidget>
#include <QSignalBlocker>
#include <QTreeWidgetItemIterator>
#include <QUrl>
#include <QVBoxLayout>

using namespace ConfigSnapshot;

namespace {
constexpr int MenuRole = Qt::UserRole + 1;
constexpr int ChangeRole = Qt::UserRole + 2; // index into m_changes (leaf rows), -1 otherwise

QString shortValue(const QString &v)
{
    return v.size() > 120 ? v.left(118) + QStringLiteral("…") : v;
}
} // namespace

SnapshotsView::SnapshotsView(RutosClient *client, const QString &deviceKey, const QString &name, const QString &address,
                             QWidget *parent)
    : QWidget(parent)
    , m_client(client)
    , m_deviceKey(deviceKey)
    , m_name(name)
    , m_address(address)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 14, 20, 16);
    root->setSpacing(10);

    auto *bar = new QHBoxLayout;
    m_takeBtn = new QPushButton(Icons::get(QStringLiteral("archive"), t.primaryText), tr("Take snapshot"), this);
    m_takeBtn->setObjectName(QStringLiteral("Primary"));
    m_takeBtn->setToolTip(tr("Read every settings page of the router and keep it (read-only, changes nothing)"));
    m_liveBtn = new QPushButton(Icons::get(QStringLiteral("refresh")), tr("Compare with router now"), this);
    m_liveBtn->setToolTip(tr("What changed on the router since the selected snapshot"));
    m_compareBtn = new QPushButton(Icons::get(QStringLiteral("list")), tr("Compare selected"), this);
    m_compareBtn->setToolTip(tr("Select two snapshots (Ctrl+click) to compare them"));
    m_saveLiveBtn = new QPushButton(Icons::get(QStringLiteral("bookmark")), tr("Save current state"), this);
    m_saveLiveBtn->hide();
    m_restoreBtn = new QPushButton(Icons::get(QStringLiteral("restore"), t.bad), tr("Restore checked…"), this);
    m_restoreBtn->setObjectName(QStringLiteral("Danger"));
    m_restoreBtn->setToolTip(tr("Put the ticked changes back on the router: as it was in the snapshot"));
    m_restoreBtn->hide();
    auto *more = new QPushButton(tr("More"), this);
    auto *moreMenu = new QMenu(more);
    more->setMenu(moreMenu);
    bar->addWidget(m_takeBtn);
    bar->addWidget(m_liveBtn);
    bar->addWidget(m_compareBtn);
    bar->addWidget(m_saveLiveBtn);
    bar->addWidget(m_restoreBtn);
    bar->addStretch();
    bar->addWidget(more);
    root->addLayout(bar);

    auto *statusRow = new QHBoxLayout;
    m_progress = new QProgressBar(this);
    m_progress->setFixedHeight(6);
    m_progress->setTextVisible(false);
    m_progress->setMaximumWidth(260);
    m_progress->hide();
    m_status = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_status->setWordWrap(true);
    statusRow->addWidget(m_progress);
    statusRow->addWidget(m_status, 1);
    root->addLayout(statusRow);

    auto *split = new QSplitter(Qt::Horizontal, this);
    split->setChildrenCollapsible(false);
    split->setHandleWidth(12);

    auto *listCard = new Card(tr("Snapshots"), QStringLiteral("archive"), split);
    m_list = new QListWidget(listCard);
    m_list->setSelectionMode(QAbstractItemView::ExtendedSelection);
    m_list->setContextMenuPolicy(Qt::CustomContextMenu);
    listCard->body()->addWidget(m_list);
    split->addWidget(listCard);

    auto *diffCard = new Card(tr("Changes"), QStringLiteral("activity"), split);
    m_diffTitle = makeLabel(tr("Take a snapshot, then compare it with the router later, or compare two snapshots."),
                            QStringLiteral("Muted"), diffCard);
    m_diffTitle->setWordWrap(true);
    diffCard->body()->addWidget(m_diffTitle);
    m_filter = new QLineEdit(diffCard);
    m_filter->setPlaceholderText(tr("Filter: page, entry, field or value"));
    m_filter->setClearButtonEnabled(true);
    m_filter->addAction(Icons::get(QStringLiteral("search"), t.muted), QLineEdit::LeadingPosition);
    diffCard->body()->addWidget(m_filter);
    m_tree = new QTreeWidget(diffCard);
    m_tree->setColumnCount(4);
    m_tree->setHeaderLabels({tr("Page / entry / field"), tr("Before"), tr("After"), tr("")});
    m_tree->setAlternatingRowColors(true);
    m_tree->setUniformRowHeights(true);
    m_tree->header()->setStretchLastSection(false);
    m_tree->header()->setSectionResizeMode(0, QHeaderView::Interactive);
    m_tree->header()->setSectionResizeMode(1, QHeaderView::Stretch);
    m_tree->header()->setSectionResizeMode(2, QHeaderView::Stretch);
    m_tree->header()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    m_tree->setColumnWidth(0, 300);
    diffCard->body()->addWidget(m_tree, 1);
    split->addWidget(diffCard);
    split->setStretchFactor(0, 1);
    split->setStretchFactor(1, 3);
    root->addWidget(split, 1);

    connect(m_takeBtn, &QPushButton::clicked, this, &SnapshotsView::takeSnapshot);
    connect(m_liveBtn, &QPushButton::clicked, this, [this] {
        const QList<int> rows = selectedRows();
        compareWithRouter(rows.isEmpty() ? 0 : rows.first());
    });
    connect(m_compareBtn, &QPushButton::clicked, this, [this] {
        QList<int> rows = selectedRows();
        if (rows.size() == 2)
            compare(qMax(rows[0], rows[1]), qMin(rows[0], rows[1])); // list is newest first
    });
    connect(m_saveLiveBtn, &QPushButton::clicked, this, [this] {
        if (!m_live.isValid())
            return;
        QString error;
        if (save(m_live, QDir(folderFor(m_deviceKey)).filePath(fileNameFor(m_live)), &error)) {
            m_saveLiveBtn->hide();
            reloadList();
            m_status->setText(tr("Saved the current state as a snapshot."));
        } else {
            m_status->setText(tr("Could not save: %1").arg(error));
        }
    });
    connect(m_list, &QListWidget::itemSelectionChanged, this, &SnapshotsView::updateButtons);
    connect(m_tree, &QTreeWidget::itemChanged, this, [this] { updateRestoreButton(); });
    connect(m_restoreBtn, &QPushButton::clicked, this, [this] {
        const QList<int> chosen = checkedChanges();
        if (chosen.isEmpty() || !m_spec)
            return;
        QStringList skipped;
        const QList<RestoreStep> steps = planRestore(*m_spec, m_changes, chosen, &skipped);
        QStringList lines;
        for (const RestoreStep &s : steps)
            lines << QStringLiteral("• %1").arg(s.title);
        QMessageBox box(QMessageBox::Warning, tr("Restore from snapshot"),
                        tr("Change the router with %n request(s)?", nullptr, int(steps.size())), QMessageBox::Cancel, this);
        QString info = lines.mid(0, 15).join(u'\n');
        if (lines.size() > 15)
            info += tr("\n… and %1 more").arg(lines.size() - 15);
        if (!skipped.isEmpty())
            info += tr("\n\nSkipped (%1):\n").arg(skipped.size()) + skipped.mid(0, 8).join(u'\n');
        box.setInformativeText(info);
        QPushButton *yes = box.addButton(tr("Restore"), QMessageBox::AcceptRole);
        yes->setObjectName(QStringLiteral("Primary"));
        yes->setEnabled(!steps.isEmpty());
        box.setDefaultButton(QMessageBox::Cancel);
        box.exec();
        if (box.clickedButton() == yes)
            restoreChecked();
    });
    connect(m_filter, &QLineEdit::textChanged, this, &SnapshotsView::applyFilter);
    connect(m_tree, &QTreeWidget::itemDoubleClicked, this, [this](QTreeWidgetItem *it) {
        while (it && it->parent())
            it = it->parent();
        if (it)
            emit openSettingsRequested(it->data(0, MenuRole).toStringList());
    });

    moreMenu->addAction(Icons::get(QStringLiteral("upload")), tr("Import snapshot…"), this, [this] {
        const QString path = QFileDialog::getOpenFileName(this, tr("Import snapshot"), QString(), tr("Snapshots (*.json)"));
        if (!path.isEmpty() && !importFile(path))
            QMessageBox::warning(this, tr("Import snapshot"), m_status->text());
    });
    moreMenu->addAction(Icons::get(QStringLiteral("download")), tr("Export selected…"), this, [this] {
        const QList<int> rows = selectedRows();
        if (rows.isEmpty())
            return;
        const Snapshot &s = m_snaps.at(rows.first());
        const QString path = QFileDialog::getSaveFileName(this, tr("Export snapshot"),
                                                          QDir(QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation))
                                                              .filePath(fileNameFor(s)),
                                                          tr("Snapshots (*.json)"));
        if (!path.isEmpty()) {
            QFile::remove(path);
            QFile::copy(s.file, path);
        }
    });
    moreMenu->addAction(Icons::get(QStringLiteral("eye")), tr("Show folder"), this, [this] {
        QDir().mkpath(folderFor(m_deviceKey));
        QDesktopServices::openUrl(QUrl::fromLocalFile(folderFor(m_deviceKey)));
    });
    moreMenu->addSeparator();
    moreMenu->addAction(Icons::get(QStringLiteral("trash"), t.bad), tr("Delete selected"), this, [this] {
        const QList<int> rows = selectedRows();
        if (rows.isEmpty()
            || QMessageBox::question(this, tr("Delete snapshots"), tr("Delete %n snapshot(s)?", nullptr, int(rows.size())))
                   != QMessageBox::Yes)
            return;
        for (int r : rows)
            QFile::remove(m_snaps.at(r).file);
        reloadList();
    });
    connect(m_list, &QListWidget::customContextMenuRequested, this,
            [this, moreMenu](const QPoint &pos) { moreMenu->exec(m_list->viewport()->mapToGlobal(pos)); });

    reloadList();
}

void SnapshotsView::setSpec(QSharedPointer<ApiSpec> spec, const QString &model, const QString &firmware)
{
    m_spec = spec;
    m_model = model;
    m_firmware = firmware;
    updateButtons();
}

bool SnapshotsView::isBusy() const
{
    return m_collector && m_collector->isRunning();
}

QList<int> SnapshotsView::selectedRows() const
{
    QList<int> rows;
    for (const QListWidgetItem *it : m_list->selectedItems())
        rows << m_list->row(it);
    std::sort(rows.begin(), rows.end());
    return rows;
}

void SnapshotsView::updateButtons()
{
    const bool busy = isBusy();
    const int sel = int(m_list->selectedItems().size());
    m_takeBtn->setEnabled(!busy && m_spec);
    m_liveBtn->setEnabled(!busy && m_spec && !m_snaps.isEmpty() && sel <= 1);
    m_compareBtn->setEnabled(!busy && sel == 2);
    if (!m_spec && !busy)
        m_status->setText(tr("Waiting for the router menu (API specification)…"));
}

void SnapshotsView::reloadList()
{
    m_snaps = list(m_deviceKey);
    m_list->clear();
    for (const Snapshot &s : std::as_const(m_snaps)) {
        int entries = 0;
        for (const Section &sec : s.sections)
            entries += sec.data.isArray() ? int(sec.data.toArray().size()) : 1;
        auto *it = new QListWidgetItem(Icons::get(QStringLiteral("archive"), Theme::tokens().muted),
                                       tr("%1\n%2 · %n page(s)", nullptr, int(s.sections.size()))
                                           .arg(s.taken.toString(QStringLiteral("yyyy-MM-dd HH:mm")), s.firmware),
                                       m_list);
        it->setToolTip(tr("%1 · %2 entries · %3\n%4").arg(s.model).arg(entries).arg(s.spec, QDir::toNativeSeparators(s.file)));
    }
    if (m_list->count() > 0)
        m_list->setCurrentRow(0);
    if (m_snaps.isEmpty() && m_spec)
        m_status->setText(tr("No snapshots of this router yet."));
    updateButtons();
}

void SnapshotsView::collect(std::function<void(const Snapshot &)> done)
{
    if (!m_spec || isBusy())
        return;
    delete m_collector;
    m_collector = new Collector(m_client, m_spec, m_model, this);
    m_progress->setValue(0);
    m_progress->show();
    m_status->setText(tr("Reading the router's settings…"));
    connect(m_collector, &Collector::progress, this, [this](int doneCount, int total) {
        m_progress->setMaximum(qMax(1, total));
        m_progress->setValue(doneCount);
        m_status->setText(tr("Reading the router's settings… %1 / %2 pages").arg(doneCount).arg(total));
    });
    connect(m_collector, &Collector::finished, this, [this, done](bool ok, const QString &error) {
        m_progress->hide();
        updateButtons();
        if (!ok) {
            m_status->setText(tr("Snapshot failed: %1").arg(error));
            emit snapshotTaken(false, error);
            return;
        }
        Snapshot s = m_collector->result();
        s.name = m_name;
        s.address = m_address;
        s.firmware = m_firmware;
        done(s);
    });
    m_collector->start();
    updateButtons();
}

void SnapshotsView::takeSnapshot()
{
    collect([this](const Snapshot &got) {
        Snapshot s = got;
        QString error;
        if (!save(s, QDir(folderFor(m_deviceKey)).filePath(fileNameFor(s)), &error)) {
            m_status->setText(tr("Could not save the snapshot: %1").arg(error));
            emit snapshotTaken(false, error);
            return;
        }
        m_status->setText(tr("Snapshot saved: %n page(s)", nullptr, int(s.sections.size()))
                          + (s.missing.isEmpty() ? QString() : tr(", %n not on this router", nullptr, int(s.missing.size())))
                          + (s.errors.isEmpty() ? QString() : tr(", %n unreadable", nullptr, int(s.errors.size()))) + u'.');
        reloadList();
        emit snapshotTaken(true, QString());
    });
}

void SnapshotsView::compareWithRouter(int row)
{
    if (row < 0 || row >= m_snaps.size())
        return;
    const Snapshot base = m_snaps.at(row);
    m_liveRow = row;
    collect([this, base](const Snapshot &live) {
        m_live = live;
        m_saveLiveBtn->show();
        showDiff(base, live,
                 tr("From the snapshot of %1 to the router now").arg(base.taken.toString(QStringLiteral("yyyy-MM-dd HH:mm"))),
                 true);
    });
}

void SnapshotsView::setChecked(int changeIndex, bool on)
{
    QTreeWidgetItemIterator it(m_tree);
    for (; *it; ++it)
        if ((*it)->data(0, ChangeRole).toInt() == changeIndex && ((*it)->flags() & Qt::ItemIsUserCheckable))
            (*it)->setCheckState(0, on ? Qt::Checked : Qt::Unchecked);
}

QList<int> SnapshotsView::checkedChanges() const
{
    QList<int> out;
    QTreeWidgetItemIterator it(m_tree);
    for (; *it; ++it) {
        const int idx = (*it)->data(0, ChangeRole).toInt();
        if (idx >= 0 && (*it)->childCount() == 0 && ((*it)->flags() & Qt::ItemIsUserCheckable)
            && (*it)->checkState(0) == Qt::Checked)
            out << idx;
    }
    return out;
}

void SnapshotsView::updateRestoreButton()
{
    m_restoreBtn->setVisible(m_liveMode);
    const int n = int(checkedChanges().size());
    m_restoreBtn->setEnabled(m_liveMode && n > 0 && !isBusy() && !m_restorer);
    m_restoreBtn->setText(n > 0 ? tr("Restore %n checked…", nullptr, n) : tr("Restore checked…"));
}

void SnapshotsView::restoreChecked()
{
    if (!m_spec || m_restorer)
        return;
    const QList<RestoreStep> steps = planRestore(*m_spec, m_changes, checkedChanges());
    if (steps.isEmpty())
        return;
    m_restorer = new Restorer(m_client, steps, this);
    m_progress->setMaximum(int(steps.size()));
    m_progress->setValue(0);
    m_progress->show();
    m_status->setText(tr("Restoring…"));
    updateRestoreButton();
    connect(m_restorer, &Restorer::stepDone, this, [this](int i) { m_progress->setValue(i + 1); });
    connect(m_restorer, &Restorer::finished, this, [this](int ok, int failed) {
        const QStringList failures = m_restorer->failures();
        m_restorer->deleteLater();
        m_restorer = nullptr;
        m_progress->hide();
        m_status->setText(failed == 0 ? tr("Restored: %n request(s) done. Checking the router again…", nullptr, ok)
                                      : tr("Restored %1, %2 failed: %3").arg(ok).arg(failed).arg(failures.join(QStringLiteral("; "))));
        emit restored(ok, failed);
        // Show what is still different.
        if (m_liveRow >= 0)
            compareWithRouter(m_liveRow);
    });
    m_restorer->start();
}

void SnapshotsView::compare(int olderRow, int newerRow)
{
    if (olderRow < 0 || newerRow < 0 || olderRow >= m_snaps.size() || newerRow >= m_snaps.size())
        return;
    const Snapshot &a = m_snaps.at(olderRow);
    const Snapshot &b = m_snaps.at(newerRow);
    showDiff(a, b, tr("From %1 to %2").arg(a.taken.toString(QStringLiteral("yyyy-MM-dd HH:mm")),
                                           b.taken.toString(QStringLiteral("yyyy-MM-dd HH:mm"))));
}

bool SnapshotsView::importFile(const QString &path)
{
    QString error;
    Snapshot s = load(path, &error);
    if (!s.isValid()) {
        m_status->setText(tr("Not a snapshot: %1").arg(error));
        return false;
    }
    if (!save(s, QDir(folderFor(m_deviceKey)).filePath(fileNameFor(s)), &error)) {
        m_status->setText(tr("Could not import: %1").arg(error));
        return false;
    }
    m_status->setText(tr("Imported the snapshot of %1 (%2).").arg(s.name.isEmpty() ? s.address : s.name, s.model));
    reloadList();
    return true;
}

void SnapshotsView::showDiff(const Snapshot &a, const Snapshot &b, const QString &title, bool live)
{
    const ThemeTokens &t = Theme::tokens();
    m_liveMode = live && m_spec;
    if (!live)
        m_saveLiveBtn->hide();
    m_changes = diff(a, b);
    const QSignalBlocker block(m_tree);
    m_tree->clear();
    QMap<QString, QTreeWidgetItem *> pages;
    QHash<QTreeWidgetItem *, QHash<QString, QTreeWidgetItem *>> entries;
    for (const Change &c : std::as_const(m_changes)) {
        const QString pageKey = c.menu.join(QStringLiteral("  ›  "));
        QTreeWidgetItem *page = pages.value(pageKey);
        if (!page) {
            page = new QTreeWidgetItem(m_tree, {pageKey});
            page->setIcon(0, Icons::get(QStringLiteral("settings"), t.muted));
            page->setData(0, MenuRole, c.menu);
            QFont f = page->font(0);
            f.setWeight(QFont::Medium);
            page->setFont(0, f);
            page->setToolTip(0, tr("Double-click to open this page"));
            page->setData(0, ChangeRole, -1);
            pages.insert(pageKey, page);
        }
        QTreeWidgetItem *parent = page;
        if (!c.item.isEmpty() && !c.field.isEmpty()) {
            QTreeWidgetItem *&entry = entries[page][c.item];
            if (!entry) {
                entry = new QTreeWidgetItem(page, {c.item});
                entry->setData(0, ChangeRole, -1);
            }
            parent = entry;
        }
        const QString label = !c.field.isEmpty() ? c.field : !c.item.isEmpty() ? c.item : tr("(whole page)");
        const QString tag = c.kind == Change::Added ? tr("added") : c.kind == Change::Removed ? tr("removed") : tr("changed");
        auto *row = new QTreeWidgetItem(parent, {label, shortValue(c.before), shortValue(c.after), tag});
        row->setToolTip(1, c.before);
        row->setToolTip(2, c.after);
        row->setData(0, ChangeRole, int(&c - m_changes.constData()));
        if (m_liveMode) {
            const QString why = restoreBlocker(*m_spec, c);
            if (why.isEmpty()) {
                row->setFlags(row->flags() | Qt::ItemIsUserCheckable);
                row->setCheckState(0, Qt::Unchecked);
                // Ticking a page or an entry ticks everything restorable in it.
                for (QTreeWidgetItem *up = row->parent(); up; up = up->parent())
                    up->setFlags(up->flags() | Qt::ItemIsUserCheckable | Qt::ItemIsAutoTristate);
            } else {
                row->setToolTip(0, tr("Can't be restored: %1").arg(why));
                row->setToolTip(3, tr("Can't be restored: %1").arg(why));
            }
        }
        const QColor col = c.kind == Change::Added ? t.good : c.kind == Change::Removed ? t.bad : t.accent;
        row->setForeground(3, col);
        if (c.kind == Change::Removed)
            row->setForeground(1, t.bad);
        else
            row->setForeground(2, col);
    }
    for (QTreeWidgetItem *page : std::as_const(pages)) {
        int n = 0;
        std::function<void(QTreeWidgetItem *)> count = [&](QTreeWidgetItem *it) {
            for (int i = 0; i < it->childCount(); ++i) {
                if (it->child(i)->childCount() == 0)
                    ++n;
                count(it->child(i));
            }
        };
        count(page);
        page->setText(3, tr("%n change(s)", nullptr, n));
    }
    m_tree->expandAll();
    m_diffTitle->setText(m_changes.isEmpty()
                             ? tr("%1: no differences.").arg(title)
                             : tr("%1: %n change(s)", nullptr, int(m_changes.size())).arg(title)
                                   + tr(" on %n page(s).", nullptr, int(pages.size())));
    // Tristate parents need a state of their own to start from.
    QTreeWidgetItemIterator it(m_tree);
    for (; *it; ++it)
        if (((*it)->flags() & Qt::ItemIsAutoTristate) && (*it)->childCount() > 0)
            (*it)->setCheckState(0, Qt::Unchecked);
    if (!m_restorer && m_status->text().startsWith(QLatin1String("Reading")))
        m_status->setText(QString());
    applyFilter();
    updateRestoreButton();
    emit compared(int(m_changes.size()));
}

void SnapshotsView::applyFilter()
{
    const QString f = m_filter->text().trimmed();
    for (int i = 0; i < m_tree->topLevelItemCount(); ++i) {
        QTreeWidgetItem *page = m_tree->topLevelItem(i);
        bool any = false;
        std::function<bool(QTreeWidgetItem *, bool)> walk = [&](QTreeWidgetItem *it, bool parentHit) -> bool {
            bool hit = parentHit || f.isEmpty();
            for (int c = 0; c < 3 && !hit; ++c)
                hit = it->text(c).contains(f, Qt::CaseInsensitive);
            bool childHit = false;
            for (int k = 0; k < it->childCount(); ++k)
                childHit |= walk(it->child(k), hit);
            it->setHidden(!(hit || childHit));
            return hit || childHit;
        };
        any = walk(page, false);
        page->setHidden(!any);
    }
}
