#include "MaintenanceView.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "api/Backup.h"
#include "api/RutosClient.h"
#include "core/Format.h"

#include <QCheckBox>
#include <QDesktopServices>
#include <QDir>
#include <QFileDialog>
#include <QFileInfo>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QProcess>
#include <QProgressBar>
#include <QPushButton>
#include <QSaveFile>
#include <QScrollArea>
#include <QSettings>
#include <QShowEvent>
#include <QStackedWidget>
#include <QStandardPaths>
#include <QTabBar>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>

namespace {
const QString kBackupStatus = QStringLiteral("/api/backup/status");
const QString kBackupUpload = QStringLiteral("/api/backup/actions/upload");
const QString kBackupApply = QStringLiteral("/api/backup/actions/apply");
const QString kBackupDelete = QStringLiteral("/api/backup/actions/delete");
const QString kCreateDefault = QStringLiteral("/api/backup/actions/create_default");
const QString kRemoveDefault = QStringLiteral("/api/backup/actions/remove_default");

const QString kFwStatus = QStringLiteral("/api/firmware/device/status");
const QString kFwUpdates = QStringLiteral("/api/firmware/device/updates/status");
const QString kFwProgress = QStringLiteral("/api/firmware/device/progress/status");
const QString kFwUpload = QStringLiteral("/api/firmware/actions/upload_device_firmware");
const QString kFwVerify = QStringLiteral("/api/firmware/actions/verify");
const QString kFwUpgrade = QStringLiteral("/api/firmware/actions/upgrade");
const QString kFwDelete = QStringLiteral("/api/firmware/actions/delete_device_firmware");
const QString kFotaDownload = QStringLiteral("/api/firmware/actions/fota_download");
const QString kFotaCancel = QStringLiteral("/api/firmware/actions/fota_cancel");

bool truthy(const QJsonValue &v)
{
    if (v.isBool())
        return v.toBool();
    if (v.isDouble())
        return v.toInt() != 0;
    const QString s = v.toString().trimmed().toLower();
    return s == QLatin1String("1") || s == QLatin1String("true") || s == QLatin1String("yes");
}

QScrollArea *scrolled(QWidget *content, QWidget *parent)
{
    auto *scroll = new QScrollArea(parent);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    scroll->setWidget(content);
    scroll->viewport()->setAutoFillBackground(false);
    content->setAutoFillBackground(false);
    return scroll;
}

QLabel *wrapLabel(const QString &text, QWidget *parent, const QString &object = QStringLiteral("Muted"))
{
    QLabel *l = makeLabel(text, object, parent);
    l->setWordWrap(true);
    return l;
}

QString shortHash(const QString &h)
{
    return h.size() > 16 ? h.left(16) + QStringLiteral("…") : h;
}

// "1.2 MB" from the router's byte count string; empty for "0" / missing.
QString sizeText(const QJsonValue &v)
{
    const double b = v.isDouble() ? v.toDouble() : v.toString().toDouble();
    return b > 0 ? Format::bytes(b) : QString();
}

QString lastDir(const char *key)
{
    const QString d = QSettings().value(QLatin1String(key)).toString();
    return d.isEmpty() || !QDir(d).exists()
               ? QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation)
               : d;
}

bool confirmDanger(QWidget *parent, const QString &title, const QString &text, const QString &info,
                   const QString &action)
{
    QMessageBox box(QMessageBox::Warning, title, text, QMessageBox::Cancel, parent);
    box.setInformativeText(info);
    QPushButton *yes = box.addButton(action, QMessageBox::AcceptRole);
    yes->setObjectName(QStringLiteral("Primary"));
    box.setDefaultButton(QMessageBox::Cancel);
    box.exec();
    return box.clickedButton() == yes;
}
} // namespace

MaintenanceView::ImageCheck MaintenanceView::parseCheck(const QJsonObject &o)
{
    ImageCheck c;
    c.present = !o.isEmpty();
    c.valid = truthy(o.value(u"valid"));
    c.hwSupport = truthy(o.value(u"hw_support"));
    c.authorized = truthy(o.value(u"authorized"));
    c.newer = truthy(o.value(u"newer"));
    c.allowKeepSettings = truthy(o.value(u"allow_backup"));
    c.passwordWarning = truthy(o.value(u"passwd_warning"));
    c.version = o.value(u"fw_version").toString();
    c.md5 = o.value(u"md5").toString();
    c.sha256 = o.value(u"sha256").toString();
    c.message = o.value(u"message_code").toString();
    const QJsonValue size = o.value(u"size");
    c.size = qint64(size.isDouble() ? size.toDouble() : size.toString().toDouble());
    return c;
}

int MaintenanceView::fotaProgress(const QJsonObject &o, QString *text)
{
    const QJsonValue pv = o.value(u"percents");
    const int percents = qBound(0, int(pv.isDouble() ? pv.toDouble() : pv.toString().toDouble()), 100);
    const QString process = o.value(u"process").toString().trimmed();
    const QString p = process.toLower();
    if (text)
        *text = process;
    if (p.contains(QLatin1String("fail")) || p.contains(QLatin1String("error")) || p.contains(QLatin1String("cancel")))
        return -1;
    if (p.contains(QLatin1String("done")) || p.contains(QLatin1String("finish")) || p.contains(QLatin1String("success"))
        || p.contains(QLatin1String("complete")) || (percents >= 100 && !p.contains(QLatin1String("start"))))
        return 101;
    return percents;
}

MaintenanceView::MaintenanceView(RutosClient *client, QWidget *parent)
    : QWidget(parent)
    , m_client(client)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(20, 14, 20, 16);
    root->setSpacing(10);

    auto *head = new QHBoxLayout;
    auto *seg = new QFrame(this);
    seg->setObjectName(QStringLiteral("SegmentedFrame"));
    auto *segL = new QHBoxLayout(seg);
    segL->setContentsMargins(0, 0, 0, 0);
    m_tabs = new QTabBar(seg);
    m_tabs->setObjectName(QStringLiteral("Segmented"));
    m_tabs->setDrawBase(false);
    m_tabs->setExpanding(false);
    m_tabs->addTab(Icons::get(QStringLiteral("archive"), t.muted), tr("Backup"));
    m_tabs->addTab(Icons::get(QStringLiteral("chip"), t.muted), tr("Firmware"));
    segL->addWidget(m_tabs);
    head->addWidget(seg);
    head->addStretch();
    root->addLayout(head);

    m_stack = new QStackedWidget(this);
    m_stack->addWidget(scrolled(buildBackupPage(), m_stack));
    m_stack->addWidget(scrolled(buildFirmwarePage(), m_stack));
    root->addWidget(m_stack, 1);
    connect(m_tabs, &QTabBar::currentChanged, m_stack, &QStackedWidget::setCurrentIndex);

    m_fotaTimer = new QTimer(this);
    m_fotaTimer->setInterval(1000);
    connect(m_fotaTimer, &QTimer::timeout, this, &MaintenanceView::pollFota);
}

void MaintenanceView::setDevice(const QString &name, const QString &model, const QString &host)
{
    m_name = name;
    m_model = model;
    m_host = host;
}

void MaintenanceView::showTab(const QString &tab)
{
    m_tabs->setCurrentIndex(tab == QLatin1String("firmware") ? 1 : 0);
}

QString MaintenanceView::currentTab() const
{
    return m_tabs->currentIndex() == 1 ? QStringLiteral("firmware") : QStringLiteral("backup");
}

void MaintenanceView::showEvent(QShowEvent *e)
{
    QWidget::showEvent(e);
    if (m_loaded)
        return;
    m_loaded = true;
    refreshBackupStatus();
    refreshFirmware();
    checkServer();
}

void MaintenanceView::setBusy(QLabel *status, const QString &text, bool busy)
{
    status->setStyleSheet(QStringLiteral("color: %1;").arg(Theme::tokens().muted.name()));
    status->setText(busy ? text + QStringLiteral("…") : text);
    status->setVisible(!text.isEmpty());
}

void MaintenanceView::setResult(QLabel *status, const QString &text, bool ok)
{
    const ThemeTokens &t = Theme::tokens();
    status->setStyleSheet(QStringLiteral("color: %1;").arg((ok ? t.good : t.bad).name()));
    status->setText(text);
    status->setVisible(!text.isEmpty());
}

QString MaintenanceView::deviceStem() const
{
    return m_name.isEmpty() ? m_host : m_name;
}

// --- Backup page ------------------------------------------------------------------------------

QWidget *MaintenanceView::buildBackupPage()
{
    const ThemeTokens &t = Theme::tokens();
    auto *page = new QWidget;
    auto *v = new QVBoxLayout(page);
    v->setContentsMargins(0, 0, 6, 0);
    v->setSpacing(12);

    // Download
    auto *dl = new Card(tr("Download backup"), QStringLiteral("download"), page);
    dl->body()->addWidget(wrapLabel(tr("An archive with all of the router's settings. Keep it to undo changes, "
                                       "or to set up a replacement router of the same model."), dl));
    auto *encRow = new QHBoxLayout;
    m_encrypt = new QCheckBox(tr("Encrypt with password"), dl);
    m_encPassword = new QLineEdit(dl);
    m_encPassword->setEchoMode(QLineEdit::Password);
    m_encPassword->setPlaceholderText(tr("Password"));
    m_encPassword->setMaximumWidth(220);
    m_encPassword->setEnabled(false);
    encRow->addWidget(m_encrypt);
    encRow->addWidget(m_encPassword);
    encRow->addStretch();
    dl->body()->addLayout(encRow);
    auto *dlRow = new QHBoxLayout;
    m_downloadBtn = new QPushButton(Icons::get(QStringLiteral("download"), t.primaryText), tr("Download backup…"), dl);
    m_downloadBtn->setObjectName(QStringLiteral("Primary"));
    m_showFile = new QPushButton(tr("Show in folder"), dl);
    m_showFile->hide();
    dlRow->addWidget(m_downloadBtn);
    dlRow->addWidget(m_showFile);
    dlRow->addStretch();
    dl->body()->addLayout(dlRow);
    m_backupStatus = wrapLabel(QString(), dl);
    m_backupStatus->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_backupStatus->hide();
    dl->body()->addWidget(m_backupStatus);
    v->addWidget(dl);

    connect(m_encrypt, &QCheckBox::toggled, m_encPassword, [this](bool on) {
        m_encPassword->setEnabled(on);
        if (on)
            m_encPassword->setFocus();
    });
    connect(m_downloadBtn, &QPushButton::clicked, this, [this] {
        const QString password = m_encrypt->isChecked() ? m_encPassword->text() : QString();
        if (m_encrypt->isChecked() && password.isEmpty()) {
            setResult(m_backupStatus, tr("Enter a password for the encrypted backup."), false);
            m_encPassword->setFocus();
            return;
        }
        const QString name = Backup::fileName(deviceStem(), m_model, QDateTime::currentDateTime(),
                                              password.isEmpty() ? QStringLiteral(".tar.gz") : QStringLiteral(".7z"));
        const QString path = QFileDialog::getSaveFileName(this, tr("Save backup"),
                                                          QDir(lastDir("backup/dir")).filePath(name),
                                                          tr("Backup archives (*.tar.gz *.tgz *.zip *.7z);;All files (*)"));
        if (path.isEmpty())
            return;
        QSettings().setValue(QStringLiteral("backup/dir"), QFileInfo(path).absolutePath());
        downloadBackup(path, password);
    });
    connect(m_showFile, &QPushButton::clicked, this, [this] {
        if (m_lastFile.isEmpty())
            return;
#ifdef Q_OS_WIN
        QProcess::startDetached(QStringLiteral("explorer.exe"),
                                {QStringLiteral("/select,"), QDir::toNativeSeparators(m_lastFile)});
#else
        QDesktopServices::openUrl(QUrl::fromLocalFile(QFileInfo(m_lastFile).absolutePath()));
#endif
    });

    // Restore
    auto *rs = new Card(tr("Restore from backup"), QStringLiteral("upload"), page);
    rs->body()->addWidget(wrapLabel(tr("Replaces all settings with the ones in the archive and restarts the router. "
                                       "The backup must come from the same model. If it has a different LAN address, "
                                       "the router will come up at that address."), rs));
    auto *fileRow = new QHBoxLayout;
    auto *choose = new QPushButton(Icons::get(QStringLiteral("upload")), tr("Choose file…"), rs);
    m_restoreFile = makeLabel(tr("No file chosen"), QStringLiteral("Muted"), rs);
    fileRow->addWidget(choose);
    fileRow->addWidget(m_restoreFile, 1);
    rs->body()->addLayout(fileRow);
    auto *rEncRow = new QHBoxLayout;
    m_restoreEncrypted = new QCheckBox(tr("Encrypted, password:"), rs);
    m_restorePassword = new QLineEdit(rs);
    m_restorePassword->setEchoMode(QLineEdit::Password);
    m_restorePassword->setMaximumWidth(220);
    m_restorePassword->setEnabled(false);
    rEncRow->addWidget(m_restoreEncrypted);
    rEncRow->addWidget(m_restorePassword);
    rEncRow->addStretch();
    rs->body()->addLayout(rEncRow);
    auto *rBtnRow = new QHBoxLayout;
    m_restoreBtn = new QPushButton(Icons::get(QStringLiteral("restore"), t.bad), tr("Restore…"), rs);
    m_restoreBtn->setObjectName(QStringLiteral("Danger"));
    m_restoreBtn->setEnabled(false);
    rBtnRow->addWidget(m_restoreBtn);
    rBtnRow->addStretch();
    rs->body()->addLayout(rBtnRow);
    m_restoreStatus = wrapLabel(QString(), rs);
    m_restoreStatus->hide();
    rs->body()->addWidget(m_restoreStatus);
    v->addWidget(rs);

    connect(m_restoreEncrypted, &QCheckBox::toggled, m_restorePassword, &QLineEdit::setEnabled);
    connect(choose, &QPushButton::clicked, this, [this] {
        const QString path = QFileDialog::getOpenFileName(this, tr("Choose backup"), lastDir("backup/dir"),
                                                          tr("Backup archives (*.tar.gz *.tgz *.zip *.7z *.tar);;All files (*)"));
        if (path.isEmpty())
            return;
        m_restorePath = path;
        m_restoreUploaded = false;
        m_restoreFile->setText(QStringLiteral("%1  ·  %2").arg(QFileInfo(path).fileName(),
                                                                Format::bytes(QFileInfo(path).size())));
        if (path.endsWith(QLatin1String(".7z"), Qt::CaseInsensitive))
            m_restoreEncrypted->setChecked(true);
        m_restoreBtn->setEnabled(true);
        setBusy(m_restoreStatus, QString(), false);
    });
    connect(m_restoreBtn, &QPushButton::clicked, this, [this] {
        if (m_restorePath.isEmpty())
            return;
        const QString password = m_restoreEncrypted->isChecked() ? m_restorePassword->text() : QString();
        if (!confirmDanger(this, tr("Restore backup"),
                           tr("Restore %1 on %2?").arg(QFileInfo(m_restorePath).fileName(), deviceStem()),
                           tr("All current settings are replaced and the router restarts. "
                              "This window reconnects when it is back."),
                           tr("Restore")))
            return;
        // Upload, then apply once the router has accepted the archive.
        auto once = std::make_shared<QMetaObject::Connection>();
        *once = connect(this, &MaintenanceView::backupUploaded, this, [this, once](bool ok) {
            disconnect(*once);
            if (ok)
                applyBackup();
        });
        uploadBackup(m_restorePath, password);
    });

    // User's default configuration
    auto *def = new Card(tr("User's default configuration"), QStringLiteral("bookmark"), page);
    def->body()->addWidget(wrapLabel(tr("Saved on the router itself. A reset to defaults then returns to these "
                                        "settings instead of the factory ones."), def));
    m_defaultInfo = makeLabel(tr("Checking…"), QString(), def);
    def->body()->addWidget(m_defaultInfo);
    auto *defRow = new QHBoxLayout;
    auto *saveDef = new QPushButton(Icons::get(QStringLiteral("bookmark")), tr("Save current settings as default"), def);
    m_removeDefaultBtn = new QPushButton(Icons::get(QStringLiteral("trash"), t.bad), tr("Remove"), def);
    m_removeDefaultBtn->setObjectName(QStringLiteral("Danger"));
    m_removeDefaultBtn->setEnabled(false);
    defRow->addWidget(saveDef);
    defRow->addWidget(m_removeDefaultBtn);
    defRow->addStretch();
    def->body()->addLayout(defRow);
    v->addWidget(def);
    connect(saveDef, &QPushButton::clicked, this, [this] {
        if (QMessageBox::question(this, tr("User's default configuration"),
                                  tr("Save the current settings of %1 as its default configuration?").arg(deviceStem()))
            == QMessageBox::Yes)
            saveAsDefault();
    });
    connect(m_removeDefaultBtn, &QPushButton::clicked, this, [this] {
        if (confirmDanger(this, tr("User's default configuration"), tr("Remove the saved default configuration?"),
                          tr("A reset to defaults will return to factory settings again."), tr("Remove")))
            removeDefault();
    });

    v->addStretch();
    return page;
}

void MaintenanceView::downloadBackup(const QString &filePath, const QString &password)
{
    m_downloadBtn->setEnabled(false);
    m_showFile->hide();
    setBusy(m_backupStatus, tr("Creating the backup on the router"), true);
    Backup::fetch(m_client, password, this, [this, filePath](const Backup::Archive &a) {
        m_downloadBtn->setEnabled(true);
        if (!a.ok) {
            setResult(m_backupStatus, tr("Backup failed: %1").arg(a.error), false);
            emit backupSaved(false, a.error);
            return;
        }
        // Fix the extension when the archive turned out to be of another kind.
        QString path = filePath;
        const QString ext = Backup::extensionFor(a.data, a.serverName);
        if (!path.endsWith(ext, Qt::CaseInsensitive)) {
            for (const char *known : {".tar.gz", ".tgz", ".zip", ".7z", ".tar"})
                if (path.endsWith(QLatin1String(known), Qt::CaseInsensitive)) {
                    path.chop(qstrlen(known));
                    break;
                }
            path += ext;
        }
        QSaveFile f(path);
        if (!f.open(QIODevice::WriteOnly) || f.write(a.data) != a.data.size() || !f.commit()) {
            const QString err = tr("Could not write %1: %2").arg(QDir::toNativeSeparators(path), f.errorString());
            setResult(m_backupStatus, err, false);
            emit backupSaved(false, err);
            return;
        }
        m_lastFile = path;
        m_showFile->show();
        QString text = tr("Saved %1 (%2)").arg(QDir::toNativeSeparators(path), Format::bytes(a.data.size()));
        if (!a.sha256.isEmpty())
            text += QStringLiteral("\nSHA-256 %1").arg(a.sha256);
        setResult(m_backupStatus, text, true);
        emit backupSaved(true, path);
    });
}

void MaintenanceView::uploadBackup(const QString &filePath, const QString &password)
{
    m_restorePath = filePath;
    m_restoreBtn->setEnabled(false);
    setBusy(m_restoreStatus, tr("Uploading %1").arg(QFileInfo(filePath).fileName()), true);
    QHash<QString, QString> fields{{QStringLiteral("encrypt"), password.isEmpty() ? QStringLiteral("0") : QStringLiteral("1")}};
    if (!password.isEmpty())
        fields.insert(QStringLiteral("password"), password);
    m_client->upload(kBackupUpload, fields, QStringLiteral("file"), filePath, this,
                     [this, password](const ApiResult &r) {
        m_restoreBtn->setEnabled(true);
        if (!r.ok) {
            setResult(m_restoreStatus, tr("The router did not accept the backup: %1").arg(r.error), false);
            emit backupUploaded(false, r.error);
            return;
        }
        m_restoreUploaded = true;
        m_restorePassword->setProperty("pending", password);
        const QString sha = r.data.toObject().value(u"sha256").toString();
        setBusy(m_restoreStatus, sha.isEmpty() ? tr("Backup uploaded") : tr("Backup uploaded · SHA-256 %1").arg(shortHash(sha)),
                false);
        emit backupUploaded(true, QString());
    });
}

void MaintenanceView::applyBackup()
{
    const QString password = m_restorePassword->property("pending").toString();
    QJsonObject data{{QStringLiteral("encrypt"), password.isEmpty() ? QStringLiteral("0") : QStringLiteral("1")}};
    if (!password.isEmpty())
        data.insert(QStringLiteral("password"), password);
    m_restoreBtn->setEnabled(false);
    setBusy(m_restoreStatus, tr("Applying the backup"), true);
    m_client->post(kBackupApply, QJsonObject{{QStringLiteral("data"), data}}, this, [this](const ApiResult &r) {
        m_restoreBtn->setEnabled(true);
        if (!r.ok) {
            setResult(m_restoreStatus, tr("Restore failed: %1").arg(r.error), false);
            // Don't leave the uploaded archive behind.
            m_client->post(kBackupDelete, QJsonValue::Undefined, this, [](const ApiResult &) {});
            emit backupApplied(false, r.error, QString());
            return;
        }
        m_restoreUploaded = false;
        const QString lan = r.data.toObject().value(u"lan_ipv4").toString();
        QString text = tr("Backup applied. The router is restarting.");
        if (!lan.isEmpty() && lan != m_host)
            text += QLatin1Char(' ') + tr("Its LAN address is now %1: reconnect there if this window can't.").arg(lan);
        setResult(m_restoreStatus, text, true);
        emit backupApplied(true, QString(), lan);
        emit restartExpected(tr("Restoring backup"));
    });
}

void MaintenanceView::refreshBackupStatus()
{
    m_client->get(kBackupStatus, this, [this](const ApiResult &r) {
        if (!r.ok) {
            m_defaultInfo->setText(r.errorCode == 122 || r.httpStatus == 404
                                       ? tr("Not supported by this firmware.")
                                       : tr("Could not read: %1").arg(r.error));
            return;
        }
        const QString date = r.data.toObject().value(u"date").toString().trimmed();
        m_defaultDate = date == QLatin1String("-") ? QString() : date;
        m_defaultInfo->setText(m_defaultDate.isEmpty() ? tr("Not set: a reset returns to factory settings.")
                                                       : tr("Saved %1").arg(m_defaultDate));
        m_removeDefaultBtn->setEnabled(!m_defaultDate.isEmpty());
    });
}

void MaintenanceView::saveAsDefault()
{
    m_defaultInfo->setText(tr("Saving…"));
    m_client->post(kCreateDefault, QJsonValue::Undefined, this, [this](const ApiResult &r) {
        if (!r.ok)
            m_defaultInfo->setText(tr("Could not save: %1").arg(r.error));
        else
            refreshBackupStatus();
        emit defaultChanged(r.ok, r.error);
    });
}

void MaintenanceView::removeDefault()
{
    m_client->post(kRemoveDefault, QJsonValue::Undefined, this, [this](const ApiResult &r) {
        if (!r.ok)
            m_defaultInfo->setText(tr("Could not remove: %1").arg(r.error));
        else
            refreshBackupStatus();
        emit defaultChanged(r.ok, r.error);
    });
}

// --- Firmware page ----------------------------------------------------------------------------

QWidget *MaintenanceView::buildFirmwarePage()
{
    const ThemeTokens &t = Theme::tokens();
    auto *page = new QWidget;
    auto *v = new QVBoxLayout(page);
    v->setContentsMargins(0, 0, 6, 0);
    v->setSpacing(12);

    // Installed
    auto *cur = new Card(tr("Installed firmware"), QStringLiteral("chip"), page);
    auto *curRow = new QHBoxLayout;
    m_fwVersion = makeLabel(QStringLiteral("—"), QStringLiteral("H2"), cur);
    m_fwVersion->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_fwChip = makeChip(QString(), {}, cur);
    m_fwChip->hide();
    curRow->addWidget(m_fwVersion);
    curRow->addSpacing(6);
    curRow->addWidget(m_fwChip);
    curRow->addStretch();
    cur->body()->addLayout(curRow);
    m_fwDetails = makeLabel(QString(), QStringLiteral("Muted"), cur);
    m_fwDetails->setTextInteractionFlags(Qt::TextSelectableByMouse);
    cur->body()->addWidget(m_fwDetails);
    v->addWidget(cur);

    // From server
    auto *srv = new Card(tr("Update from Teltonika's server"), QStringLiteral("globe"), page);
    m_serverInfo = wrapLabel(tr("Not checked yet."), srv, QString());
    srv->body()->addWidget(m_serverInfo);
    auto *srvRow = new QHBoxLayout;
    auto *check = new QPushButton(Icons::get(QStringLiteral("refresh")), tr("Check now"), srv);
    m_serverDownload = new QPushButton(Icons::get(QStringLiteral("download")), tr("Download update"), srv);
    m_serverDownload->setEnabled(false);
    m_serverCancel = new QPushButton(tr("Cancel"), srv);
    m_serverCancel->hide();
    srvRow->addWidget(check);
    srvRow->addWidget(m_serverDownload);
    srvRow->addWidget(m_serverCancel);
    srvRow->addStretch();
    srv->body()->addLayout(srvRow);
    m_serverProgress = new QProgressBar(srv);
    m_serverProgress->setRange(0, 100);
    m_serverProgress->setFixedHeight(6);
    m_serverProgress->setTextVisible(false);
    m_serverProgress->hide();
    srv->body()->addWidget(m_serverProgress);
    m_serverStatus = wrapLabel(QString(), srv);
    m_serverStatus->hide();
    srv->body()->addWidget(m_serverStatus);
    srv->body()->addWidget(wrapLabel(tr("The router downloads the image itself, so it needs internet access."), srv));
    v->addWidget(srv);
    connect(check, &QPushButton::clicked, this, &MaintenanceView::checkServer);
    connect(m_serverDownload, &QPushButton::clicked, this, &MaintenanceView::downloadFromServer);
    connect(m_serverCancel, &QPushButton::clicked, this, &MaintenanceView::cancelServerDownload);

    // From file
    auto *file = new Card(tr("Update from file"), QStringLiteral("upload"), page);
    file->body()->addWidget(wrapLabel(tr("A firmware image (*.bin) for this model from Teltonika's wiki. "
                                         "It is checked by the router before anything is installed."), file));
    auto *fileRow = new QHBoxLayout;
    m_uploadBtn = new QPushButton(Icons::get(QStringLiteral("upload")), tr("Upload image…"), file);
    fileRow->addWidget(m_uploadBtn);
    fileRow->addStretch();
    file->body()->addLayout(fileRow);
    m_uploadProgress = new QProgressBar(file);
    m_uploadProgress->setRange(0, 100);
    m_uploadProgress->setFixedHeight(6);
    m_uploadProgress->setTextVisible(false);
    m_uploadProgress->hide();
    file->body()->addWidget(m_uploadProgress);
    m_uploadStatus = wrapLabel(QString(), file);
    m_uploadStatus->hide();
    file->body()->addWidget(m_uploadStatus);
    v->addWidget(file);
    connect(m_uploadBtn, &QPushButton::clicked, this, [this] {
        const QString path = QFileDialog::getOpenFileName(this, tr("Firmware image"), lastDir("firmware/dir"),
                                                          tr("Firmware images (*.bin *.img);;All files (*)"));
        if (path.isEmpty())
            return;
        QSettings().setValue(QStringLiteral("firmware/dir"), QFileInfo(path).absolutePath());
        uploadFirmware(path);
    });

    // Ready to install
    m_imageCard = new Card(tr("Ready to install"), QStringLiteral("shield"), page);
    m_imageInfo = wrapLabel(QString(), m_imageCard, QString());
    m_imageInfo->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_imageCard->body()->addWidget(m_imageInfo);
    m_imageChecks = wrapLabel(QString(), m_imageCard, QString());
    m_imageChecks->setTextFormat(Qt::RichText);
    m_imageCard->body()->addWidget(m_imageChecks);
    m_keepSettings = new QCheckBox(tr("Keep settings"), m_imageCard);
    m_keepSettings->setChecked(true);
    m_imageCard->body()->addWidget(m_keepSettings);
    auto *upRow = new QHBoxLayout;
    m_upgradeBtn = new QPushButton(Icons::get(QStringLiteral("power"), t.primaryText), tr("Upgrade…"), m_imageCard);
    m_upgradeBtn->setObjectName(QStringLiteral("Primary"));
    m_discardBtn = new QPushButton(Icons::get(QStringLiteral("trash")), tr("Discard image"), m_imageCard);
    upRow->addWidget(m_upgradeBtn);
    upRow->addWidget(m_discardBtn);
    upRow->addStretch();
    m_imageCard->body()->addLayout(upRow);
    m_upgradeStatus = wrapLabel(QString(), m_imageCard);
    m_upgradeStatus->hide();
    m_imageCard->body()->addWidget(m_upgradeStatus);
    m_imageCard->hide();
    v->addWidget(m_imageCard);
    connect(m_discardBtn, &QPushButton::clicked, this, &MaintenanceView::discardFirmware);
    connect(m_upgradeBtn, &QPushButton::clicked, this, [this] {
        const bool keep = m_keepSettings->isChecked() && m_keepSettings->isEnabled();
        QString info = keep ? tr("Settings are kept.") : tr("All settings are reset to factory defaults!");
        info += QLatin1Char(' ')
                + tr("Flashing takes a few minutes and the router restarts. Do not power it off meanwhile.");
        if (!m_image.newer)
            info += QStringLiteral("\n\n") + tr("This image is not newer than the installed firmware.");
        if (confirmDanger(this, tr("Firmware upgrade"),
                          tr("Install %1 on %2?").arg(m_image.version.isEmpty() ? tr("the uploaded image") : m_image.version,
                                                      deviceStem()),
                          info, tr("Upgrade")))
            startUpgrade(keep);
    });

    v->addStretch();
    return page;
}

bool MaintenanceView::updateAvailable() const
{
    return !m_serverVersion.isEmpty() && m_serverVersion.compare(QLatin1String("newest"), Qt::CaseInsensitive) != 0
           && m_serverVersion != m_installed;
}

void MaintenanceView::refreshFirmware()
{
    m_client->get(kFwStatus, this, [this](const ApiResult &r) {
        if (!r.ok) {
            m_fwVersion->setText(tr("Unknown"));
            m_fwDetails->setText(r.error);
            return;
        }
        const QJsonObject o = r.data.toObject();
        m_installed = o.value(u"version").toString();
        m_fwVersion->setText(m_installed.isEmpty() ? tr("Unknown") : m_installed);
        QStringList details;
        if (!o.value(u"build_date").toString().isEmpty())
            details << tr("Built %1").arg(o.value(u"build_date").toString());
        if (!o.value(u"kernel_version").toString().isEmpty())
            details << tr("Kernel %1").arg(o.value(u"kernel_version").toString());
        m_fwDetails->setText(details.join(QStringLiteral("  ·  ")));
        emit firmwareLoaded();
    });
}

void MaintenanceView::checkServer()
{
    m_serverInfo->setText(tr("Asking Teltonika's server…"));
    m_serverDownload->setEnabled(false);
    m_client->get(kFwUpdates, this, [this](const ApiResult &r) {
        const ThemeTokens &t = Theme::tokens();
        if (!r.ok) {
            m_serverInfo->setText(tr("Could not check: %1").arg(r.error));
            m_fwChip->hide();
            emit serverChecked(false);
            return;
        }
        const QJsonObject d = r.data.toObject().value(u"device").toObject();
        m_serverVersion = d.value(u"version").toString().trimmed();
        m_stableVersion = d.value(u"stable_version").toString().trimmed();
        const bool newest = m_serverVersion.compare(QLatin1String("newest"), Qt::CaseInsensitive) == 0
                            || m_serverVersion == m_installed;
        QStringList lines;
        if (m_serverVersion.isEmpty() || m_serverVersion == QLatin1String("-")) {
            lines << tr("The server did not answer (does the router have internet access?).");
        } else if (newest) {
            lines << tr("The installed firmware is the newest one.");
        } else {
            const QString size = sizeText(d.value(u"size"));
            lines << (size.isEmpty() ? tr("Latest: <b>%1</b>").arg(m_serverVersion)
                                     : tr("Latest: <b>%1</b> (%2)").arg(m_serverVersion, size));
        }
        if (!m_stableVersion.isEmpty() && m_stableVersion != m_serverVersion && m_stableVersion != m_installed
            && m_stableVersion != QLatin1String("-")) {
            const QString size = sizeText(d.value(u"stable_size"));
            lines << (size.isEmpty() ? tr("Stable: %1").arg(m_stableVersion)
                                     : tr("Stable: %1 (%2)").arg(m_stableVersion, size));
        }
        m_serverInfo->setTextFormat(Qt::RichText);
        m_serverInfo->setText(lines.join(QStringLiteral("<br>")));
        const bool update = updateAvailable() && m_serverVersion != QLatin1String("-");
        m_serverDownload->setEnabled(update && !m_fotaTimer->isActive());
        if (update)
            setChip(m_fwChip, tr("Update available: %1").arg(m_serverVersion), t.accent);
        else if (newest)
            setChip(m_fwChip, tr("Up to date"), t.good);
        m_fwChip->setVisible(update || newest);
        emit serverChecked(true);
    });
}

void MaintenanceView::downloadFromServer()
{
    m_serverDownload->setEnabled(false);
    m_serverProgress->setValue(0);
    m_serverProgress->show();
    setBusy(m_serverStatus, tr("Starting the download"), true);
    m_client->post(kFotaDownload, QJsonValue::Undefined, this, [this](const ApiResult &r) {
        if (!r.ok) {
            m_serverProgress->hide();
            m_serverDownload->setEnabled(updateAvailable());
            setResult(m_serverStatus, tr("Download failed: %1").arg(r.error), false);
            emit imageReady(false, r.error);
            return;
        }
        m_serverCancel->show();
        m_fotaPolls = 0;
        m_fotaTimer->start();
    });
}

void MaintenanceView::pollFota()
{
    // Give up after ~20 minutes.
    if (++m_fotaPolls > 1200) {
        m_fotaTimer->stop();
        m_serverCancel->hide();
        setResult(m_serverStatus, tr("The download takes too long; check the router's internet connection."), false);
        emit imageReady(false, QStringLiteral("timeout"));
        return;
    }
    m_client->get(kFwProgress, this, [this](const ApiResult &r) {
        if (!m_fotaTimer->isActive() || !r.ok)
            return;
        QString text;
        const int p = fotaProgress(r.data.toObject(), &text);
        if (p < 0) {
            m_fotaTimer->stop();
            m_serverCancel->hide();
            m_serverProgress->hide();
            m_serverDownload->setEnabled(updateAvailable());
            setResult(m_serverStatus, tr("Download failed: %1").arg(text), false);
            emit imageReady(false, text);
            return;
        }
        if (p > 100) {
            m_fotaTimer->stop();
            m_serverCancel->hide();
            m_serverProgress->setValue(100);
            setBusy(m_serverStatus, tr("Downloaded, checking the image"), true);
            verifyImage(QStringLiteral("server"));
            return;
        }
        m_serverProgress->setValue(p);
        setBusy(m_serverStatus, tr("Downloading %1 %").arg(p), false);
    });
}

void MaintenanceView::cancelServerDownload()
{
    m_fotaTimer->stop();
    m_serverCancel->hide();
    m_serverProgress->hide();
    m_client->post(kFotaCancel, QJsonValue::Undefined, this, [this](const ApiResult &r) {
        m_serverDownload->setEnabled(updateAvailable());
        if (r.ok)
            setBusy(m_serverStatus, tr("Download cancelled"), false);
        else
            setResult(m_serverStatus, tr("Could not cancel: %1").arg(r.error), false);
    });
}

void MaintenanceView::verifyImage(const QString &origin)
{
    QLabel *status = origin == QLatin1String("server") ? m_serverStatus : m_uploadStatus;
    m_client->post(kFwVerify, QJsonValue::Undefined, this, [this, status](const ApiResult &r) {
        if (!r.ok) {
            setResult(status, tr("The router could not check the image: %1").arg(r.error), false);
            emit imageReady(false, r.error);
            return;
        }
        const ImageCheck c = parseCheck(r.data.toObject());
        setBusy(status, c.installable() ? tr("Image checked") : tr("Image rejected"), false);
        showImage(c);
        emit imageReady(c.installable(), c.installable() ? QString() : c.message);
    });
}

void MaintenanceView::uploadFirmware(const QString &filePath)
{
    m_uploadBtn->setEnabled(false);
    m_imageCard->hide();
    m_uploadProgress->setValue(0);
    m_uploadProgress->show();
    const qint64 size = QFileInfo(filePath).size();
    setBusy(m_uploadStatus, tr("Uploading %1 (%2)").arg(QFileInfo(filePath).fileName(), Format::bytes(size)), true);
    m_client->upload(kFwUpload, {}, QStringLiteral("file"), filePath, this,
        [this](const ApiResult &r) {
            m_uploadBtn->setEnabled(true);
            m_uploadProgress->hide();
            if (!r.ok) {
                setResult(m_uploadStatus, tr("Upload failed: %1").arg(r.error), false);
                emit imageReady(false, r.error);
                return;
            }
            // The upload answer already carries the check; ask again only when it doesn't.
            const QJsonObject o = r.data.toObject();
            if (o.contains(u"valid")) {
                const ImageCheck c = parseCheck(o);
                setBusy(m_uploadStatus, c.installable() ? tr("Image uploaded and checked") : tr("Image rejected"), false);
                showImage(c);
                emit imageReady(c.installable(), c.installable() ? QString() : c.message);
            } else {
                setBusy(m_uploadStatus, tr("Uploaded, checking the image"), true);
                verifyImage(QStringLiteral("file"));
            }
        },
        [this, filePath](qint64 sent, qint64 total) {
            if (total <= 0)
                return;
            const int p = int(sent * 100 / total);
            m_uploadProgress->setValue(p);
            setBusy(m_uploadStatus, tr("Uploading %1: %2 %").arg(QFileInfo(filePath).fileName()).arg(p), false);
        });
}

void MaintenanceView::showImage(const ImageCheck &c)
{
    const ThemeTokens &t = Theme::tokens();
    m_image = c;
    QStringList info;
    info << tr("Version: %1").arg(c.version.isEmpty() ? tr("unknown") : c.version);
    if (c.size > 0)
        info << tr("Size: %1").arg(Format::bytes(double(c.size)));
    if (!c.md5.isEmpty())
        info << QStringLiteral("MD5: %1").arg(c.md5);
    m_imageInfo->setText(info.join(u'\n'));

    auto line = [&t](bool ok, const QString &good, const QString &bad, bool warnOnly = false) {
        const QColor col = ok ? t.good : (warnOnly ? t.warn : t.bad);
        return QStringLiteral("<span style='color:%1'>%2</span> %3")
            .arg(col.name(), ok ? QStringLiteral("✓") : (warnOnly ? QStringLiteral("!") : QStringLiteral("✗")),
                 (ok ? good : bad).toHtmlEscaped());
    };
    QStringList checks;
    checks << line(c.valid, tr("Valid firmware image"), tr("Not a valid firmware image"));
    checks << line(c.hwSupport, tr("Made for this hardware"), tr("Not for this hardware"));
    checks << line(c.authorized, tr("Signed by Teltonika"), tr("Not signed by Teltonika"), true);
    checks << line(c.newer, tr("Newer than the installed firmware"), tr("Not newer than the installed firmware"), true);
    if (c.passwordWarning)
        checks << line(false, QString(), tr("The router will ask for a new password after the upgrade"), true);
    if (!c.message.isEmpty() && !c.installable())
        checks << line(false, QString(), tr("Router says: %1").arg(c.message));
    m_imageChecks->setText(checks.join(QStringLiteral("<br>")));

    m_keepSettings->setEnabled(c.allowKeepSettings);
    m_keepSettings->setChecked(c.allowKeepSettings);
    m_keepSettings->setToolTip(c.allowKeepSettings ? QString()
                                                   : tr("This image can't keep the current settings: they will be reset."));
    m_upgradeBtn->setEnabled(c.installable());
    m_upgradeStatus->hide();
    m_imageCard->setVisible(c.present);
}

void MaintenanceView::discardFirmware()
{
    m_client->post(kFwDelete, QJsonValue::Undefined, this, [this](const ApiResult &r) {
        if (!r.ok) {
            setResult(m_upgradeStatus, tr("Could not discard: %1").arg(r.error), false);
            return;
        }
        m_image = {};
        m_imageCard->hide();
        setBusy(m_uploadStatus, QString(), false);
        setBusy(m_serverStatus, QString(), false);
        m_serverProgress->hide();
        m_serverDownload->setEnabled(updateAvailable());
    });
}

void MaintenanceView::startUpgrade(bool keepSettings)
{
    m_upgradeBtn->setEnabled(false);
    m_discardBtn->setEnabled(false);
    setBusy(m_upgradeStatus, tr("Starting the upgrade"), true);
    const QJsonObject data{{QStringLiteral("keep_settings"), keepSettings ? QStringLiteral("1") : QStringLiteral("0")}};
    m_client->post(kFwUpgrade, QJsonObject{{QStringLiteral("data"), data}}, this, [this](const ApiResult &r) {
        m_discardBtn->setEnabled(true);
        if (!r.ok) {
            m_upgradeBtn->setEnabled(m_image.installable());
            setResult(m_upgradeStatus, tr("Upgrade failed: %1").arg(r.error), false);
            emit upgradeStarted(false, r.error);
            return;
        }
        m_discardBtn->setEnabled(false);
        setResult(m_upgradeStatus,
                  tr("Flashing the firmware. Do not power off the router. It restarts in a few minutes and this "
                     "window reconnects by itself."),
                  true);
        emit upgradeStarted(true, QString());
        emit restartExpected(tr("Firmware upgrade"));
    });
}
