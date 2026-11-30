#pragma once

#include <QJsonObject>
#include <QWidget>

class QCheckBox;
class QLabel;
class QLineEdit;
class QProgressBar;
class QPushButton;
class QStackedWidget;
class QTabBar;
class QTimer;
class Card;
class RutosClient;

// System maintenance: configuration backup / restore / user defaults, and firmware upgrade
// (from Teltonika's server or from a file) with progress and verification.
class MaintenanceView : public QWidget
{
    Q_OBJECT
public:
    explicit MaintenanceView(RutosClient *client, QWidget *parent = nullptr);

    void setDevice(const QString &name, const QString &model, const QString &host);
    void showTab(const QString &tab); // "backup" | "firmware"
    QString currentTab() const;

    // Backup (no dialogs: the buttons ask, these just do it)
    void downloadBackup(const QString &filePath, const QString &password = {});
    void uploadBackup(const QString &filePath, const QString &password = {});
    void applyBackup();
    void saveAsDefault();
    void removeDefault();
    void refreshBackupStatus();
    QString defaultBackupDate() const { return m_defaultDate; }

    // Firmware
    void refreshFirmware();
    void checkServer();
    void downloadFromServer();
    void cancelServerDownload();
    void uploadFirmware(const QString &filePath);
    void discardFirmware();
    void startUpgrade(bool keepSettings);
    QString installedVersion() const { return m_installed; }
    QString serverVersion() const { return m_serverVersion; }
    bool updateAvailable() const;

    // What the router says about an uploaded / downloaded image.
    struct ImageCheck {
        bool present = false;
        bool valid = false;
        bool hwSupport = false;
        bool authorized = false;
        bool newer = false;
        bool allowKeepSettings = false;
        bool passwordWarning = false;
        QString version;
        QString md5;
        QString sha256;
        QString message;
        qint64 size = 0;
        bool installable() const { return present && valid && hwSupport; }
    };
    static ImageCheck parseCheck(const QJsonObject &o);
    ImageCheck pendingImage() const { return m_image; }
    // FOTA progress: "percents" + "process" -> 0..100, or -1 failed, 101 done.
    static int fotaProgress(const QJsonObject &o, QString *text = nullptr);

signals:
    void backupSaved(bool ok, const QString &pathOrError);
    void backupUploaded(bool ok, const QString &error);
    void backupApplied(bool ok, const QString &error, const QString &lanIp);
    void defaultChanged(bool ok, const QString &error);
    void firmwareLoaded();
    void serverChecked(bool ok);
    void imageReady(bool ok, const QString &error); // after upload / server download + verify
    void upgradeStarted(bool ok, const QString &error);
    // The router is about to restart (backup restored, firmware flashing).
    void restartExpected(const QString &reason);

protected:
    void showEvent(QShowEvent *e) override;

private:
    QWidget *buildBackupPage();
    QWidget *buildFirmwarePage();
    void setBusy(QLabel *status, const QString &text, bool busy);
    void setResult(QLabel *status, const QString &text, bool ok);
    void showImage(const ImageCheck &c);
    void pollFota();
    void verifyImage(const QString &origin);
    QString deviceStem() const;

    RutosClient *m_client;
    QString m_name, m_model, m_host;
    bool m_loaded = false;

    QTabBar *m_tabs = nullptr;
    QStackedWidget *m_stack = nullptr;

    // Backup
    QCheckBox *m_encrypt = nullptr;
    QLineEdit *m_encPassword = nullptr;
    QPushButton *m_downloadBtn = nullptr;
    QLabel *m_backupStatus = nullptr;
    QPushButton *m_showFile = nullptr;
    QString m_lastFile;
    QLabel *m_restoreFile = nullptr;
    QCheckBox *m_restoreEncrypted = nullptr;
    QLineEdit *m_restorePassword = nullptr;
    QPushButton *m_restoreBtn = nullptr;
    QLabel *m_restoreStatus = nullptr;
    QString m_restorePath;
    bool m_restoreUploaded = false;
    QLabel *m_defaultInfo = nullptr;
    QPushButton *m_removeDefaultBtn = nullptr;
    QString m_defaultDate;

    // Firmware
    QLabel *m_fwVersion = nullptr;
    QLabel *m_fwDetails = nullptr;
    QLabel *m_fwChip = nullptr;
    QLabel *m_serverInfo = nullptr;
    QPushButton *m_serverDownload = nullptr;
    QPushButton *m_serverCancel = nullptr;
    QProgressBar *m_serverProgress = nullptr;
    QLabel *m_serverStatus = nullptr;
    QTimer *m_fotaTimer = nullptr;
    int m_fotaPolls = 0;
    QProgressBar *m_uploadProgress = nullptr;
    QLabel *m_uploadStatus = nullptr;
    QPushButton *m_uploadBtn = nullptr;
    Card *m_imageCard = nullptr;
    QLabel *m_imageInfo = nullptr;
    QLabel *m_imageChecks = nullptr;
    QCheckBox *m_keepSettings = nullptr;
    QPushButton *m_upgradeBtn = nullptr;
    QPushButton *m_discardBtn = nullptr;
    QLabel *m_upgradeStatus = nullptr;
    QString m_installed;
    QString m_serverVersion;
    QString m_stableVersion;
    ImageCheck m_image;
};
