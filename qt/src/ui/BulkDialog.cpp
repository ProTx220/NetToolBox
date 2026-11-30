#include "BulkDialog.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include <QCheckBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QMessageBox>
#include <QPushButton>
#include <QTableWidget>
#include <QVBoxLayout>

BulkDialog::BulkDialog(const QList<DeviceEntry> &devices, BulkJob::Action action, QWidget *parent)
    : QDialog(parent)
    , m_devices(devices)
    , m_action(action)
{
    const ThemeTokens &t = Theme::tokens();
    setWindowTitle(BulkJob::actionName(action));
    resize(760, 440);
    auto *v = new QVBoxLayout(this);
    v->setContentsMargins(18, 16, 18, 14);
    v->setSpacing(10);
    v->addWidget(makeLabel(tr("%1: %n router(s)", nullptr, int(devices.size())).arg(BulkJob::actionName(action)),
                           QStringLiteral("H2"), this));
    QString intro;
    switch (action) {
    case BulkJob::Firmware:
        intro = tr("Each router downloads its newest firmware from Teltonika's server, checks it and flashes it, two "
                   "routers at a time. Routers that are up to date are skipped. A router restarts while flashing: "
                   "don't power it off.");
        break;
    case BulkJob::Reboot:
        intro = tr("Each router is rebooted. They are unreachable for about a minute.");
        break;
    case BulkJob::Snapshot:
        intro = tr("A configuration snapshot of each router (read-only), into its Snapshots folder.");
        break;
    }
    auto *introLabel = makeLabel(intro, QStringLiteral("Muted"), this);
    introLabel->setWordWrap(true);
    v->addWidget(introLabel);

    if (action == BulkJob::Firmware) {
        auto *opts = new QHBoxLayout;
        m_keep = new QCheckBox(tr("Keep settings"), this);
        m_keep->setChecked(true);
        m_wait = new QCheckBox(tr("Wait until each router is back with the new version"), this);
        m_wait->setChecked(true);
        opts->addWidget(m_keep);
        opts->addWidget(m_wait);
        opts->addStretch();
        v->addLayout(opts);
    }

    m_table = new QTableWidget(int(devices.size()), 3, this);
    m_table->setHorizontalHeaderLabels({tr("Router"), tr("Address"), tr("Status")});
    m_table->verticalHeader()->hide();
    m_table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_table->setSelectionMode(QAbstractItemView::NoSelection);
    m_table->setShowGrid(false);
    m_table->setAlternatingRowColors(true);
    m_table->setWordWrap(false);
    m_table->setTextElideMode(Qt::ElideMiddle);
    m_table->horizontalHeader()->setStretchLastSection(true);
    m_table->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    for (int r = 0; r < devices.size(); ++r) {
        const DeviceEntry &e = devices.at(r);
        m_table->setItem(r, 0, new QTableWidgetItem(Icons::get(QStringLiteral("router"), t.muted),
                                                    e.name.isEmpty() ? e.host() : e.name));
        m_table->setItem(r, 1, new QTableWidgetItem(e.address));
        auto *st = new QTableWidgetItem(e.password.isEmpty() ? tr("No saved password") : QString());
        st->setForeground(t.muted);
        m_table->setItem(r, 2, st);
    }
    m_table->setColumnWidth(0, 180);
    m_table->setColumnWidth(1, 150);
    v->addWidget(m_table, 1);

    auto *foot = new QHBoxLayout;
    m_summary = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_summary->setWordWrap(true);
    auto *close = new QPushButton(tr("Close"), this);
    m_start = new QPushButton(Icons::get(action == BulkJob::Reboot ? QStringLiteral("power") : action == BulkJob::Firmware
                                                                                                ? QStringLiteral("chip")
                                                                                                : QStringLiteral("clock"),
                                         t.primaryText),
                              BulkJob::actionName(action), this);
    m_start->setObjectName(QStringLiteral("Primary"));
    foot->addWidget(m_summary, 1);
    foot->addWidget(close);
    foot->addWidget(m_start);
    v->addLayout(foot);

    connect(close, &QPushButton::clicked, this, &BulkDialog::reject);
    connect(m_start, &QPushButton::clicked, this, [this] {
        if (m_action != BulkJob::Snapshot) {
            const QString what = m_action == BulkJob::Reboot ? tr("Reboot %n router(s)?", nullptr, int(m_devices.size()))
                                                             : tr("Update the firmware of %n router(s)?", nullptr, int(m_devices.size()));
            QMessageBox box(QMessageBox::Warning, windowTitle(), what, QMessageBox::Cancel, this);
            box.setInformativeText(m_action == BulkJob::Reboot
                                       ? tr("They will be unreachable for about a minute.")
                                       : (m_keep->isChecked() ? tr("Settings are kept.") : tr("Settings are reset to factory defaults!"))
                                             + QLatin1Char(' ') + tr("Each router restarts while it flashes."));
            QPushButton *yes = box.addButton(BulkJob::actionName(m_action), QMessageBox::AcceptRole);
            yes->setObjectName(QStringLiteral("Primary"));
            box.setDefaultButton(QMessageBox::Cancel);
            box.exec();
            if (box.clickedButton() != yes)
                return;
        }
        start();
    });
}

QString BulkDialog::statusText(int row) const
{
    const QTableWidgetItem *it = m_table->item(row, 2);
    return it ? it->text() : QString();
}

void BulkDialog::start()
{
    if (m_job && m_job->isRunning())
        return;
    delete m_job;
    m_job = new BulkJob(m_devices, m_action, this);
    if (m_keep)
        m_job->setKeepSettings(m_keep->isChecked());
    if (m_wait)
        m_job->setWaitForReturn(m_wait->isChecked());
    if (m_timeouts.poll > 0)
        m_job->setTimeouts(m_timeouts.download, m_timeouts.ret, m_timeouts.poll);
    connect(m_job, &BulkJob::stateChanged, this, [this](int row, BulkJob::State state, const QString &text) {
        const ThemeTokens &t = Theme::tokens();
        QTableWidgetItem *it = m_table->item(row, 2);
        it->setText(text);
        it->setToolTip(text);
        it->setForeground(state == BulkJob::Done      ? t.good
                          : state == BulkJob::Failed  ? t.bad
                          : state == BulkJob::Skipped ? t.muted
                          : state == BulkJob::Working ? t.accent
                                                      : t.muted);
        if (state == BulkJob::Done || state == BulkJob::Failed || state == BulkJob::Skipped)
            emit routerDone(m_devices.at(row).id);
    });
    connect(m_job, &BulkJob::finished, this, [this](int done, int skipped, int failed) {
        m_summary->setText(tr("Finished: %1 done, %2 skipped, %3 failed.").arg(done).arg(skipped).arg(failed));
        m_start->setEnabled(true);
        emit jobFinished(done, skipped, failed);
    });
    m_start->setEnabled(false);
    if (m_keep)
        m_keep->setEnabled(false);
    if (m_wait)
        m_wait->setEnabled(false);
    m_summary->setText(tr("Working…"));
    m_job->start();
}

void BulkDialog::reject()
{
    if (m_job && m_job->isRunning()) {
        if (QMessageBox::question(this, windowTitle(),
                                  tr("Stop after the routers that are running now? (A router that is flashing finishes "
                                     "on its own.)"))
            != QMessageBox::Yes)
            return;
        m_job->cancel();
    }
    QDialog::reject();
}
