#pragma once

#include "BulkJob.h"

#include <QDialog>

class QCheckBox;
class QLabel;
class QPushButton;
class QTableWidget;

// Runs one BulkJob over the routers picked in the Fleet tab, with a status line per router.
class BulkDialog : public QDialog
{
    Q_OBJECT
public:
    BulkDialog(const QList<DeviceEntry> &devices, BulkJob::Action action, QWidget *parent = nullptr);

    // Starts without asking (the Start button asks for reboot / firmware first).
    void start();
    BulkJob *job() const { return m_job; }
    QString statusText(int row) const;
    void setTimeouts(int downloadSec, int returnSec, int pollMs) { m_timeouts = {downloadSec, returnSec, pollMs}; }

signals:
    void jobFinished(int done, int skipped, int failed);
    void routerDone(const QString &id); // to refresh its Fleet row

protected:
    void reject() override;

private:
    QList<DeviceEntry> m_devices;
    BulkJob::Action m_action;
    BulkJob *m_job = nullptr;
    QTableWidget *m_table = nullptr;
    QCheckBox *m_keep = nullptr;
    QCheckBox *m_wait = nullptr;
    QLabel *m_summary = nullptr;
    QPushButton *m_start = nullptr;
    struct { int download = 0, ret = 0, poll = 0; } m_timeouts;
};
