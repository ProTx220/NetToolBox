#include "BatchBackupDialog.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Backup.h"

#include <QCheckBox>
#include <QDesktopServices>
#include <QDialogButtonBox>
#include <QDir>
#include <QFileDialog>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPushButton>
#include <QSettings>
#include <QStandardPaths>
#include <QTableWidget>
#include <QUrl>
#include <QVBoxLayout>

namespace {
enum Col { CRouter, CAddress, CStatus, CCount };
constexpr int IdRole = Qt::UserRole + 1;
constexpr int FileRole = Qt::UserRole + 2;

QString defaultFolder()
{
    const QString saved = QSettings().value(QStringLiteral("backup/batchDir")).toString();
    if (!saved.isEmpty())
        return saved;
    return QDir(QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation))
        .filePath(QStringLiteral("TeltoBox backups"));
}
} // namespace

BatchBackupDialog::BatchBackupDialog(const QList<DeviceEntry> &devices, const QStringList &preselect, QWidget *parent)
    : QDialog(parent)
    , m_devices(devices)
{
    const ThemeTokens &t = Theme::tokens();
    setWindowTitle(tr("Back up routers"));
    resize(800, 480);
    auto *v = new QVBoxLayout(this);
    v->setContentsMargins(18, 16, 18, 14);
    v->setSpacing(10);

    v->addWidget(makeLabel(tr("Back up routers"), QStringLiteral("H2"), this));
    auto *intro = makeLabel(tr("Downloads a configuration backup of every ticked router into one folder, "
                               "two at a time. Routers need a saved password."),
                            QStringLiteral("Muted"), this);
    intro->setWordWrap(true);
    v->addWidget(intro);

    m_table = new QTableWidget(int(devices.size()), CCount, this);
    m_table->setHorizontalHeaderLabels({tr("Router"), tr("Address"), tr("Status")});
    m_table->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_table->setShowGrid(false);
    m_table->setWordWrap(false);
    m_table->setTextElideMode(Qt::ElideMiddle);
    m_table->setAlternatingRowColors(true);
    m_table->verticalHeader()->hide();
    m_table->verticalHeader()->setDefaultSectionSize(28);
    m_table->horizontalHeader()->setStretchLastSection(true);
    m_table->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    for (int r = 0; r < devices.size(); ++r) {
        const DeviceEntry &e = devices.at(r);
        const bool usable = !e.password.isEmpty();
        auto *name = new QTableWidgetItem(Icons::get(QStringLiteral("router"), t.muted),
                                          e.name.isEmpty() ? e.host() : e.name);
        name->setData(IdRole, e.id);
        name->setFlags(usable ? (Qt::ItemIsEnabled | Qt::ItemIsSelectable | Qt::ItemIsUserCheckable)
                              : (Qt::ItemIsSelectable | Qt::ItemIsUserCheckable));
        name->setCheckState(usable && (preselect.isEmpty() || preselect.contains(e.id)) ? Qt::Checked : Qt::Unchecked);
        if (!e.model.isEmpty())
            name->setToolTip(e.model);
        m_table->setItem(r, CRouter, name);
        m_table->setItem(r, CAddress, new QTableWidgetItem(e.address));
        auto *status = new QTableWidgetItem(usable ? QString() : tr("No saved password"));
        if (!usable)
            status->setForeground(t.muted);
        m_table->setItem(r, CStatus, status);
    }
    m_table->resizeColumnToContents(CRouter);
    m_table->setColumnWidth(CRouter, qMax(180, m_table->columnWidth(CRouter) + 20));
    m_table->setColumnWidth(CAddress, 150);
    v->addWidget(m_table, 1);

    auto *folderRow = new QHBoxLayout;
    folderRow->addWidget(makeLabel(tr("Folder"), QStringLiteral("Caption"), this));
    m_folder = new QLineEdit(QDir::toNativeSeparators(defaultFolder()), this);
    auto *browse = new QPushButton(tr("Browse…"), this);
    folderRow->addWidget(m_folder, 1);
    folderRow->addWidget(browse);
    v->addLayout(folderRow);

    auto *encRow = new QHBoxLayout;
    m_encrypt = new QCheckBox(tr("Encrypt with password"), this);
    m_password = new QLineEdit(this);
    m_password->setEchoMode(QLineEdit::Password);
    m_password->setMaximumWidth(220);
    m_password->setEnabled(false);
    encRow->addWidget(m_encrypt);
    encRow->addWidget(m_password);
    encRow->addStretch();
    v->addLayout(encRow);

    auto *foot = new QHBoxLayout;
    m_summary = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_openFolder = new QPushButton(tr("Open folder"), this);
    m_openFolder->hide();
    m_start = new QPushButton(Icons::get(QStringLiteral("download"), t.primaryText), tr("Back up"), this);
    m_start->setObjectName(QStringLiteral("Primary"));
    m_start->setDefault(true);
    auto *close = new QPushButton(tr("Close"), this);
    foot->addWidget(m_summary, 1);
    foot->addWidget(m_openFolder);
    foot->addWidget(close);
    foot->addWidget(m_start);
    v->addLayout(foot);

    connect(browse, &QPushButton::clicked, this, [this] {
        const QString d = QFileDialog::getExistingDirectory(this, tr("Folder for backups"), folder());
        if (!d.isEmpty())
            setFolder(d);
    });
    connect(m_encrypt, &QCheckBox::toggled, m_password, &QLineEdit::setEnabled);
    connect(m_table, &QTableWidget::itemChanged, this, [this](QTableWidgetItem *it) {
        if (it->column() == CRouter)
            updateButtons();
    });
    connect(m_start, &QPushButton::clicked, this, &BatchBackupDialog::start);
    connect(close, &QPushButton::clicked, this, &BatchBackupDialog::reject);
    connect(m_openFolder, &QPushButton::clicked, this,
            [this] { QDesktopServices::openUrl(QUrl::fromLocalFile(folder())); });
    updateButtons();
}

void BatchBackupDialog::setFolder(const QString &f)
{
    m_folder->setText(QDir::toNativeSeparators(f));
}

QString BatchBackupDialog::folder() const
{
    return QDir::fromNativeSeparators(m_folder->text().trimmed());
}

int BatchBackupDialog::rowOf(const QString &id) const
{
    for (int r = 0; r < m_table->rowCount(); ++r)
        if (m_table->item(r, CRouter)->data(IdRole).toString() == id)
            return r;
    return -1;
}

void BatchBackupDialog::setChecked(const QString &id, bool on)
{
    const int r = rowOf(id);
    if (r >= 0 && (m_table->item(r, CRouter)->flags() & Qt::ItemIsEnabled))
        m_table->item(r, CRouter)->setCheckState(on ? Qt::Checked : Qt::Unchecked);
}

QStringList BatchBackupDialog::checkedIds() const
{
    QStringList ids;
    for (int r = 0; r < m_table->rowCount(); ++r) {
        const QTableWidgetItem *it = m_table->item(r, CRouter);
        if (it->checkState() == Qt::Checked && (it->flags() & Qt::ItemIsEnabled))
            ids << it->data(IdRole).toString();
    }
    return ids;
}

bool BatchBackupDialog::isRunning() const
{
    return m_runner && m_runner->isRunning();
}

QString BatchBackupDialog::statusText(int row) const
{
    const QTableWidgetItem *it = m_table->item(row, CStatus);
    return it ? it->text() : QString();
}

QString BatchBackupDialog::savedFile(int row) const
{
    const QTableWidgetItem *it = m_table->item(row, CStatus);
    return it ? it->data(FileRole).toString() : QString();
}

void BatchBackupDialog::updateButtons()
{
    const int n = int(checkedIds().size());
    m_start->setEnabled(n > 0 && !isRunning());
    if (!isRunning())
        m_summary->setText(n == 0 ? tr("Tick the routers to back up.") : tr("%n router(s) selected", nullptr, n));
}

void BatchBackupDialog::start()
{
    if (isRunning())
        return;
    const QString pass = m_encrypt->isChecked() ? m_password->text() : QString();
    if (m_encrypt->isChecked() && pass.isEmpty()) {
        m_password->setFocus();
        m_summary->setText(tr("Enter the password for the encrypted backups."));
        return;
    }
    const QString dir = folder();
    if (dir.isEmpty() || !QDir().mkpath(dir)) {
        m_summary->setText(tr("Can't use the folder %1.").arg(QDir::toNativeSeparators(dir)));
        return;
    }
    QSettings().setValue(QStringLiteral("backup/batchDir"), dir);

    QList<DeviceEntry> run;
    m_runRows.clear();
    const QStringList ids = checkedIds();
    for (int r = 0; r < m_devices.size(); ++r) {
        if (!ids.contains(m_devices.at(r).id))
            continue;
        run << m_devices.at(r);
        m_runRows << r;
    }
    if (run.isEmpty())
        return;

    if (m_runner)
        m_runner->deleteLater();
    m_runner = new Backup::Runner(run, dir, pass, this);
    connect(m_runner, &Backup::Runner::stateChanged, this,
            [this](int index, Backup::Runner::State state, const QString &text) {
        const ThemeTokens &t = Theme::tokens();
        const int row = m_runRows.value(index, -1);
        if (row < 0)
            return;
        QTableWidgetItem *it = m_table->item(row, CStatus);
        it->setText(text);
        it->setForeground(state == Backup::Runner::Saved    ? t.good
                          : state == Backup::Runner::Failed ? t.bad
                          : state == Backup::Runner::Waiting ? t.muted
                                                             : t.text);
        if (state == Backup::Runner::Saved)
            it->setData(FileRole, m_runner->filePath(index));
        it->setToolTip(state == Backup::Runner::Saved ? QDir::toNativeSeparators(m_runner->filePath(index)) : text);
    });
    connect(m_runner, &Backup::Runner::finished, this, [this](int saved, int failed) {
        m_summary->setText(failed == 0 ? tr("Done: %n backup(s) saved.", nullptr, saved)
                                       : tr("Done: %1 saved, %2 failed.").arg(saved).arg(failed));
        m_openFolder->setVisible(saved > 0);
        updateButtons();
        emit backupFinished(saved, failed);
    });
    m_start->setEnabled(false);
    m_openFolder->hide();
    m_summary->setText(tr("Backing up %n router(s)…", nullptr, int(run.size())));
    m_runner->start();
}

void BatchBackupDialog::reject()
{
    if (isRunning()) {
        if (QMessageBox::question(this, tr("Back up routers"), tr("Stop after the backups that are running now?"))
            != QMessageBox::Yes)
            return;
        m_runner->cancel();
    }
    QDialog::reject();
}
