#pragma once

#include <QChar>
#include <QList>
#include <QPoint>
#include <QString>

class QMenu;
class QTableView;
class QWidget;

// Shared table helpers (WinBox-style): copy rows, CSV export, column chooser.
// Work on any QTableView / QTableWidget and only see what is on screen: visible columns in their
// visual order, rows in the current sort / filter order.
namespace TableTools {

// Rows (view row numbers) as text; `sep` = '\t' for the clipboard, ',' for CSV (quoted as needed).
QString rowsText(const QTableView *view, const QList<int> &rows, QChar sep, bool header);
// All rows as CSV (with header).
QString csv(const QTableView *view);
// View rows of the selection (sorted); the current row when nothing is selected.
QList<int> selectedRows(const QTableView *view);

void copyRows(const QTableView *view, const QList<int> &rows);
void copySelection(const QTableView *view);
// Save dialog + write; returns false when cancelled or the file can not be written.
bool exportCsv(QTableView *view, const QString &baseName, QWidget *parent);

// Copy cell / Copy rows / Export CSV… entries for a row context menu (`pos` in viewport coords).
void addCopyActions(QMenu *menu, QTableView *view, const QPoint &pos, const QString &exportName);
// Ctrl+C on the focused view copies the selected rows (tab-separated, with header).
void installCopyShortcut(QTableView *view);

// Right-click on the header: show / hide columns. Hidden columns are remembered by header text
// under `settingsKey` (QSettings group "columns") and re-applied when the columns change.
void installColumnChooser(QTableView *view, const QString &settingsKey);
// Columns (header texts) shown until the user picks columns for this key themselves;
// the others start hidden ("Show all columns" in the header menu brings them back).
void setDefaultVisibleColumns(const QString &settingsKey, const QStringList &headerTexts);
void applyHiddenColumns(QTableView *view, const QString &settingsKey);

} // namespace TableTools
