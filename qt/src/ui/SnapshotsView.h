#pragma once

#include "api/ConfigSnapshot.h"

#include <QWidget>

#include <functional>

class QLabel;
class QLineEdit;
class QListWidget;
class QProgressBar;
class QPushButton;
class QTreeWidget;
class RutosClient;

// Configuration snapshots of one router: take one, list them, and see what changed between two of
// them or between a snapshot and the router as it is now.
class SnapshotsView : public QWidget
{
    Q_OBJECT
public:
    SnapshotsView(RutosClient *client, const QString &deviceKey, const QString &name, const QString &address,
                  QWidget *parent = nullptr);

    // The router's API spec: which pages a snapshot reads. Until then "Take" waits.
    void setSpec(QSharedPointer<ApiSpec> spec, const QString &model, const QString &firmware);

    void takeSnapshot();                    // reads the router, saves the result
    void compareWithRouter(int row);        // snapshot `row` vs a fresh read (not saved)
    void compare(int olderRow, int newerRow);
    bool importFile(const QString &path);   // copies a snapshot file into this router's folder
    void reloadList();

    QList<ConfigSnapshot::Snapshot> snapshots() const { return m_snaps; }
    QList<ConfigSnapshot::Change> changes() const { return m_changes; }
    bool isBusy() const;

    // After "Compare with router now": tick changes to put back on the router.
    void setChecked(int changeIndex, bool on);
    QList<int> checkedChanges() const;
    // Applies the ticked changes (no confirmation; the button asks first).
    void restoreChecked();

signals:
    void snapshotTaken(bool ok, const QString &error);
    void compared(int changes);
    void restored(int ok, int failed);
    void openSettingsRequested(const QStringList &menu);

private:
    void showDiff(const ConfigSnapshot::Snapshot &a, const ConfigSnapshot::Snapshot &b, const QString &title,
                  bool live = false);
    void updateRestoreButton();
    void applyFilter();
    void updateButtons();
    void collect(std::function<void(const ConfigSnapshot::Snapshot &)> done);
    QList<int> selectedRows() const;

    RutosClient *m_client;
    QString m_deviceKey, m_name, m_address;
    QSharedPointer<ApiSpec> m_spec;
    QString m_model, m_firmware;
    ConfigSnapshot::Collector *m_collector = nullptr;
    QList<ConfigSnapshot::Snapshot> m_snaps;
    QList<ConfigSnapshot::Change> m_changes;
    ConfigSnapshot::Snapshot m_live; // last fresh read for "compare with router"
    bool m_liveMode = false;          // the diff is snapshot -> router now: Restore possible
    int m_liveRow = -1;
    ConfigSnapshot::Restorer *m_restorer = nullptr;

    QPushButton *m_takeBtn = nullptr;
    QPushButton *m_liveBtn = nullptr;
    QPushButton *m_compareBtn = nullptr;
    QPushButton *m_saveLiveBtn = nullptr;
    QPushButton *m_restoreBtn = nullptr;
    QProgressBar *m_progress = nullptr;
    QLabel *m_status = nullptr;
    QListWidget *m_list = nullptr;
    QLabel *m_diffTitle = nullptr;
    QLineEdit *m_filter = nullptr;
    QTreeWidget *m_tree = nullptr;
};
