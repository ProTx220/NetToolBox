#pragma once

#include "api/ApiSpec.h"
#include "core/DeviceStore.h"

#include <QSharedPointer>

#include <QHash>
#include <QSet>
#include <QMainWindow>
#include <QRect>
#include <QTime>

class QDockWidget;
class QLineEdit;
class QListWidgetItem;
class QMenu;
class QFrame;
class QTimer;
class QLabel;
class QListWidget;
class QMdiArea;
class QMdiSubWindow;
class QPlainTextEdit;
class QToolButton;
class FloatingFrame;
class RutosClient;
class SpecProvider;
class StatusDot;

// One window per connected router: sidebar navigation + pages as tabs
// or as floating windows (WinBox style).
class DeviceWindow : public QMainWindow
{
    Q_OBJECT
public:
    // Takes ownership of `client` (already logged in). With a parent the window is embedded as a
    // page of the main window (like WinBox: one window); without one it is a separate window.
    DeviceWindow(RutosClient *client, const DeviceEntry &device, QWidget *parent = nullptr);
    const DeviceEntry &device() const { return m_device; }
    bool isEmbedded() const { return m_embedded; }
    ~DeviceWindow() override;

    // Keys: overview, interfaces, mobile, wireless, gps, dhcp, packages, api, terminal, reboot,
    // and "settings:Network/Firewall/Port Forwards[#Tab]" for a router settings page.
    void openPage(const QString &key);
    // Tools page with ping / traceroute / nslookup of `host` started.
    void openTool(const QString &tool, const QString &host);
    // A page of the router's WebUI menu, e.g. {"Network", "Firewall", "Port Forwards"}.
    void openSpecPage(const QStringList &path, const QString &tab = {});
    int smsBadge() const; // unread SMS shown on the sidebar
    // The router is about to restart on purpose (reboot, firmware upgrade, restored backup):
    // the offline banner says so instead of raising an alarm.
    void expectRestart(const QString &reason);
    QString restartReason() const { return m_restartReason; }
    bool isOffline() const { return m_offline; }
    // Sidebar entry shown? (extension pages appear only when the router has the package)
    bool isNavVisible(const QString &key) const;
    // Re-check which router extensions (e.g. starlink-telemetry) are installed.
    void checkExtensions();

signals:
    void modelDetected(const QString &model);
    // "Routers" in the sidebar: show the router list, keep this session open.
    void homeRequested();
    void extensionsChecked();

protected:
    void closeEvent(QCloseEvent *e) override;
    bool eventFilter(QObject *watched, QEvent *e) override;

private:
    QWidget *buildSidebar();
    QWidget *buildBanner();
    QString workspaceGroup() const;
    void restoreWorkspace();
    // Router menu (from the API spec) as WinBox-style flyouts in the sidebar.
    void onSpecReady(QSharedPointer<ApiSpec> spec);
    void setSpecNavPlaceholder(const QString &text, const QString &key, const QString &tooltip = {});
    void showSpecMenu(QListWidgetItem *item);
    void fillSpecMenu(QMenu *menu, const SpecMenuNode &node);
    bool nodeUsable(const SpecMenuNode &node) const;
    const SpecMenuNode *nodeFor(const QStringList &path) const;
    // Quick search over all settings pages and their fields.
    void updateSearch(const QString &text);
    void openSearchResult(QListWidgetItem *item);
    QMdiSubWindow *showPage(const QString &key, QWidget *w, const QString &title, const QString &icon, QSize size);
    void setOffline(bool offline);
    QMdiSubWindow *showPage(const QString &key, QWidget *w);
    void setFloating(bool floating);
    bool isFloating() const;
    QRect defaultFloatGeometry(const QString &key) const;
    void rememberGeometry(QMdiSubWindow *sub);
    void showAreaMenu(const QPoint &pos);
    void tileWindows();
    void cascadeWindows();
    void syncNav();
    void fitNav();
    // Hides sidebar pages this router doesn't have (no GPS, no speed test package, ...).
    void checkOptionalPages();
    void openTerminal();
    void rebootDevice();
    void identify();
    void updateTitle();
    // SMS inbox watch: unread badge on the SMS item, notification for new messages.
    void pollMessages();
    void setSmsBadge(int unread);
    static FloatingFrame *frameOf(QMdiSubWindow *sub);

    RutosClient *m_client;
    DeviceEntry m_device;
    bool m_embedded = false;
    QString m_model;
    QString m_firmware;
    SpecProvider *m_specs = nullptr;
    bool m_specRequested = false;
    QSharedPointer<ApiSpec> m_spec;
    QListWidgetItem *m_configHeader = nullptr;   // nav section the router menu goes under
    QListWidgetItem *m_extHeader = nullptr;      // "Extensions" section (router packages)
    QList<QPair<QStringList, QString>> m_pendingSpecPages; // opened once the spec is ready
    QHash<QString, QSize> m_pageSizes;            // default floating size per page key
    QLineEdit *m_search = nullptr;
    QListWidget *m_searchPopup = nullptr;
    QHash<QString, QString> m_searchIndex;        // "Network/Firewall/Port Forwards" -> field words

    QListWidget *m_nav = nullptr;
    QMdiArea *m_mdi = nullptr;
    QHash<QString, QMdiSubWindow *> m_pages;
    QHash<QString, QRect> m_floatGeom; // last floating geometry per page (this session)
    QDockWidget *m_logDock = nullptr;
    QToolButton *m_logButton = nullptr;
    QToolButton *m_floatButton = nullptr;
    QPlainTextEdit *m_log = nullptr;
    QLabel *m_title = nullptr;
    QLabel *m_subtitle = nullptr;
    StatusDot *m_dot = nullptr;
    QLabel *m_sessionLabel = nullptr;
    QLabel *m_lastLabel = nullptr;

    // Link health
    QFrame *m_banner = nullptr;
    QLabel *m_bannerText = nullptr;
    QTimer *m_heartbeat = nullptr;
    int m_netFailures = 0;
    bool m_offline = false;
    QTime m_offlineSince;
    QString m_restartReason;
    bool m_optionalChecked = false;

    // SMS watch
    QTimer *m_smsTimer = nullptr;
    QSet<QString> m_smsSeen;
    bool m_smsLoaded = false;
};
