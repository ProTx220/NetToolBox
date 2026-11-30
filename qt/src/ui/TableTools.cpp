#include "TableTools.h"

#include <QHash>
#include "Icons.h"

#include <QAbstractItemModel>
#include <QAction>
#include <QApplication>
#include <QClipboard>
#include <QFile>
#include <QFileDialog>
#include <QHeaderView>
#include <QItemSelectionModel>
#include <QMenu>
#include <QMessageBox>
#include <QPointer>
#include <QRegularExpression>
#include <QSettings>
#include <QStandardPaths>
#include <QTableView>

#include <algorithm>

namespace TableTools {
namespace {

QList<int> visibleColumns(const QTableView *view)
{
    QList<int> cols;
    const QHeaderView *h = view->horizontalHeader();
    for (int visual = 0; visual < h->count(); ++visual) {
        const int logical = h->logicalIndex(visual);
        if (!h->isSectionHidden(logical))
            cols << logical;
    }
    return cols;
}

QString field(const QString &s, QChar sep)
{
    if (sep == u'\t') {
        QString t = s;
        t.replace(u'\t', u' ').replace(u'\n', u' ');
        return t;
    }
    if (s.contains(sep) || s.contains(u'"') || s.contains(u'\n') || s.contains(u'\r')) {
        QString q = s;
        q.replace(QLatin1String("\""), QLatin1String("\"\""));
        return u'"' + q + u'"';
    }
    return s;
}

QString hiddenKey(const QString &settingsKey)
{
    QString k = settingsKey;
    k.replace(u'/', u'_').replace(u'\\', u'_').replace(u'{', u'_').replace(u'}', u'_');
    return QStringLiteral("columns/") + k;
}

QString headerText(const QAbstractItemModel *m, int c)
{
    return m->headerData(c, Qt::Horizontal, Qt::DisplayRole).toString();
}

} // namespace

QString rowsText(const QTableView *view, const QList<int> &rows, QChar sep, bool header)
{
    const QAbstractItemModel *m = view->model();
    if (!m)
        return {};
    const QList<int> cols = visibleColumns(view);
    QStringList lines;
    if (header) {
        QStringList h;
        for (int c : cols)
            h << field(headerText(m, c), sep);
        lines << h.join(sep);
    }
    for (int r : rows) {
        if (r < 0 || r >= m->rowCount() || view->isRowHidden(r))
            continue;
        QStringList cells;
        for (int c : cols)
            cells << field(m->index(r, c).data(Qt::DisplayRole).toString(), sep);
        lines << cells.join(sep);
    }
    return lines.join(u'\n') + (lines.isEmpty() ? QString() : QStringLiteral("\n"));
}

QString csv(const QTableView *view)
{
    QList<int> rows;
    if (view->model())
        for (int r = 0; r < view->model()->rowCount(); ++r)
            rows << r;
    return rowsText(view, rows, u',', true);
}

QList<int> selectedRows(const QTableView *view)
{
    QList<int> rows;
    if (const QItemSelectionModel *sel = view->selectionModel()) {
        for (const QModelIndex &i : sel->selectedIndexes())
            if (!rows.contains(i.row()))
                rows << i.row();
        if (rows.isEmpty() && sel->currentIndex().isValid())
            rows << sel->currentIndex().row();
    }
    std::sort(rows.begin(), rows.end());
    return rows;
}

void copyRows(const QTableView *view, const QList<int> &rows)
{
    if (rows.isEmpty())
        return;
    // One row without header reads better when pasted into chat / a ticket; several get a header.
    QApplication::clipboard()->setText(rowsText(view, rows, u'\t', rows.size() > 1));
}

void copySelection(const QTableView *view)
{
    copyRows(view, selectedRows(view));
}

bool exportCsv(QTableView *view, const QString &baseName, QWidget *parent)
{
    QString name = baseName.isEmpty() ? QStringLiteral("table") : baseName;
    name.replace(QRegularExpression(QStringLiteral(R"([\\/:*?"<>|\s]+)")), QStringLiteral("_"));
    const QString dir = QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation);
    const QString path = QFileDialog::getSaveFileName(parent, QObject::tr("Export table"),
                                                      dir + u'/' + name + QStringLiteral(".csv"),
                                                      QObject::tr("CSV files (*.csv);;All files (*)"));
    if (path.isEmpty())
        return false;
    QFile f(path);
    if (!f.open(QIODevice::WriteOnly | QIODevice::Truncate)) {
        QMessageBox::warning(parent, QObject::tr("Export table"),
                             QObject::tr("Could not write %1:\n%2").arg(path, f.errorString()));
        return false;
    }
    f.write("\xEF\xBB\xBF"); // UTF-8 BOM: Excel opens non-ASCII text correctly
    f.write(csv(view).toUtf8());
    return true;
}

void addCopyActions(QMenu *menu, QTableView *view, const QPoint &pos, const QString &exportName)
{
    const QModelIndex idx = view->indexAt(pos);
    QPointer<QTableView> v(view);
    if (idx.isValid()) {
        const QString cell = idx.data(Qt::DisplayRole).toString();
        menu->addAction(Icons::get(QStringLiteral("copy")), QObject::tr("Copy value"), menu,
                        [cell] { QApplication::clipboard()->setText(cell); })
            ->setEnabled(!cell.isEmpty());
    }
    const QList<int> rows = selectedRows(view);
    QAction *copy = menu->addAction(Icons::get(QStringLiteral("copy")),
                                    rows.size() > 1 ? QObject::tr("Copy %1 rows").arg(rows.size())
                                                    : QObject::tr("Copy row"),
                                    menu, [v, rows] {
                                        if (v)
                                            copyRows(v, rows);
                                    });
    copy->setShortcut(QKeySequence::Copy);
    copy->setEnabled(!rows.isEmpty());
    menu->addAction(Icons::get(QStringLiteral("download")), QObject::tr("Export as CSV…"), menu,
                    [v, exportName] {
                        if (v)
                            exportCsv(v, exportName, v->window());
                    })
        ->setEnabled(view->model() && view->model()->rowCount() > 0);
}

void installCopyShortcut(QTableView *view)
{
    auto *a = new QAction(view);
    a->setShortcut(QKeySequence::Copy);
    a->setShortcutContext(Qt::WidgetShortcut);
    QObject::connect(a, &QAction::triggered, view, [view] { copySelection(view); });
    view->addAction(a);
}

namespace {
QHash<QString, QStringList> &defaultVisible()
{
    static QHash<QString, QStringList> map;
    return map;
}
} // namespace

void setDefaultVisibleColumns(const QString &settingsKey, const QStringList &headerTexts)
{
    defaultVisible().insert(settingsKey, headerTexts);
}

void applyHiddenColumns(QTableView *view, const QString &settingsKey)
{
    const QAbstractItemModel *m = view->model();
    if (!m || settingsKey.isEmpty())
        return;
    QStringList hidden = QSettings().value(hiddenKey(settingsKey)).toStringList();
    if (!QSettings().contains(hiddenKey(settingsKey)) && defaultVisible().contains(settingsKey)) {
        const QStringList visible = defaultVisible().value(settingsKey);
        for (int c = 0; c < m->columnCount(); ++c)
            if (!visible.contains(headerText(m, c)))
                hidden << headerText(m, c);
    }
    int visible = 0;
    for (int c = 0; c < m->columnCount(); ++c) {
        const bool hide = hidden.contains(headerText(m, c));
        view->setColumnHidden(c, hide);
        visible += hide ? 0 : 1;
    }
    if (visible == 0) // never hide everything (e.g. the router renamed its fields)
        for (int c = 0; c < m->columnCount(); ++c)
            view->setColumnHidden(c, false);
}

void installColumnChooser(QTableView *view, const QString &settingsKey)
{
    // Re-installing (another settings key) replaces the previous connections: they all hang off
    // one context object.
    delete view->findChild<QObject *>(QStringLiteral("TableToolsColumns"), Qt::FindDirectChildrenOnly);
    auto *ctx = new QObject(view);
    ctx->setObjectName(QStringLiteral("TableToolsColumns"));
    QHeaderView *h = view->horizontalHeader();
    h->setContextMenuPolicy(Qt::CustomContextMenu);
    h->setSectionsMovable(true);
    QObject::connect(h, &QHeaderView::customContextMenuRequested, ctx, [view, settingsKey](const QPoint &pos) {
        const QAbstractItemModel *m = view->model();
        if (!m)
            return;
        QMenu menu(view);
        menu.setToolTipsVisible(true);
        menu.addSection(QObject::tr("Columns"));
        int visible = 0;
        for (int c = 0; c < m->columnCount(); ++c)
            visible += view->isColumnHidden(c) ? 0 : 1;
        for (int c = 0; c < m->columnCount(); ++c) {
            QAction *a = menu.addAction(headerText(m, c));
            a->setCheckable(true);
            a->setChecked(!view->isColumnHidden(c));
            a->setEnabled(view->isColumnHidden(c) || visible > 1); // keep at least one
            a->setData(c);
        }
        menu.addSeparator();
        QAction *all = menu.addAction(QObject::tr("Show all columns"));
        QAction *fit = menu.addAction(QObject::tr("Fit columns to content"));
        QAction *chosen = menu.exec(view->horizontalHeader()->mapToGlobal(pos));
        if (!chosen)
            return;
        if (chosen == fit) {
            view->resizeColumnsToContents();
            return;
        }
        if (chosen == all) {
            for (int c = 0; c < m->columnCount(); ++c)
                view->setColumnHidden(c, false);
        } else {
            const int c = chosen->data().toInt();
            view->setColumnHidden(c, !chosen->isChecked());
            if (chosen->isChecked() && view->columnWidth(c) < 30)
                view->resizeColumnToContents(c);
        }
        if (settingsKey.isEmpty())
            return;
        QStringList hidden;
        for (int c = 0; c < m->columnCount(); ++c)
            if (view->isColumnHidden(c))
                hidden << headerText(m, c);
        QSettings s;
        if (hidden.isEmpty())
            s.remove(hiddenKey(settingsKey));
        else
            s.setValue(hiddenKey(settingsKey), hidden);
    });
    if (settingsKey.isEmpty() || !view->model())
        return;
    const QAbstractItemModel *m = view->model();
    // Queued on `ctx`: a model that is being torn down with its view (QTableWidget) still emits
    // reset / header signals; a queued call dies with `ctx` instead of touching the dying view.
    auto reapply = [ctx, view, settingsKey] {
        QMetaObject::invokeMethod(ctx, [view, settingsKey] { applyHiddenColumns(view, settingsKey); },
                                  Qt::QueuedConnection);
    };
    QObject::connect(m, &QAbstractItemModel::headerDataChanged, ctx, reapply);
    QObject::connect(m, &QAbstractItemModel::columnsInserted, ctx, reapply);
    QObject::connect(m, &QAbstractItemModel::modelReset, ctx, reapply);
    applyHiddenColumns(view, settingsKey);
}

} // namespace TableTools
