#pragma once

#include "core/DeviceStore.h"

#include <QDialog>
#include <QPointer>
#include <QStringList>

class QCheckBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;
namespace Backup { class Runner; }

// Launcher: back up several saved routers at once into one folder.
class BatchBackupDialog : public QDialog
{
    Q_OBJECT
public:
    // `preselect`: device ids to tick (empty = all with a saved password).
    BatchBackupDialog(const QList<DeviceEntry> &devices, const QStringList &preselect = {},
                      QWidget *parent = nullptr);

    void setFolder(const QString &folder);
    QString folder() const;
    void setChecked(const QString &id, bool on);
    QStringList checkedIds() const;
    void start();
    bool isRunning() const;
    QString statusText(int row) const;
    QString savedFile(int row) const;
    int rowOf(const QString &id) const;

signals:
    void backupFinished(int saved, int failed);

protected:
    void reject() override;

private:
    void updateButtons();

    QList<DeviceEntry> m_devices;
    QTableWidget *m_table = nullptr;
    QLineEdit *m_folder = nullptr;
    QCheckBox *m_encrypt = nullptr;
    QLineEdit *m_password = nullptr;
    QLabel *m_summary = nullptr;
    QPushButton *m_start = nullptr;
    QPushButton *m_openFolder = nullptr;
    QPointer<Backup::Runner> m_runner;
    QList<int> m_runRows; // runner index -> table row
};
