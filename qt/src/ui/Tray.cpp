#include "Tray.h"
#include "DeviceWindow.h"
#include "Icons.h"
#include "LauncherWindow.h"

#include <QAction>
#include <QApplication>
#include <QMenu>
#include <QSettings>
#include <QSystemTrayIcon>
#include <QWidget>

Tray *Tray::instance()
{
    static QPointer<Tray> tray;
    if (!tray)
        tray = new Tray(qApp);
    return tray;
}

Tray::Tray(QObject *parent)
    : QObject(parent)
{
    if (!QSystemTrayIcon::isSystemTrayAvailable())
        return;
    m_icon = new QSystemTrayIcon(Icons::appIcon(), this);
    m_icon->setToolTip(QStringLiteral("TeltoBox"));

    auto *menu = new QMenu();
    connect(this, &QObject::destroyed, menu, &QObject::deleteLater);
    connect(menu, &QMenu::aboutToShow, this, [this, menu] {
        menu->clear();
        auto bringUp = [](QWidget *w) {
            w->showNormal();
            w->raise();
            w->activateWindow();
        };
        // The router list and every router connected in it, then any other open window.
        for (QWidget *w : QApplication::topLevelWidgets()) {
            if (!w->isWindow() || w->windowTitle().isEmpty() || qobject_cast<QMenu *>(w) || !w->isVisible())
                continue;
            if (auto *main = qobject_cast<LauncherWindow *>(w)) {
                QPointer<LauncherWindow> pm(main);
                menu->addAction(Icons::get(QStringLiteral("list")), tr("Routers"), this, [pm, bringUp] {
                    if (!pm)
                        return;
                    pm->showHome();
                    bringUp(pm);
                });
                for (DeviceWindow *s : main->sessions()) {
                    QString title = s->windowTitle();
                    title = title.left(title.indexOf(QStringLiteral(" — "))).trimmed();
                    if (title.isEmpty())
                        title = s->device().address;
                    QPointer<DeviceWindow> ps(s);
                    QAction *a = menu->addAction(Icons::get(QStringLiteral("router")), title, this, [pm, ps, bringUp] {
                        if (!pm || !ps)
                            return;
                        pm->showSession(ps);
                        bringUp(pm);
                    });
                    a->setCheckable(true);
                    a->setChecked(main->currentSession() == s);
                }
                continue;
            }
            QPointer<QWidget> pw(w);
            menu->addAction(w->windowIcon(), w->windowTitle(), this, [pw, bringUp] {
                if (pw)
                    bringUp(pw);
            });
        }
        menu->addSeparator();
        menu->addAction(m_notifyAction);
        menu->addSeparator();
        menu->addAction(tr("Quit TeltoBox"), qApp, [] {
            QApplication::closeAllWindows();
            QApplication::quit();
        });
    });
    m_notifyAction = new QAction(tr("Notifications"), this);
    m_notifyAction->setCheckable(true);
    m_notifyAction->setChecked(notificationsEnabled());
    connect(m_notifyAction, &QAction::toggled, this, &Tray::setNotificationsEnabled);
    m_icon->setContextMenu(menu);

    connect(m_icon, &QSystemTrayIcon::messageClicked, this, [this] {
        if (m_lastSource) {
            QWidget *w = m_lastSource->window();
            // One-window app: bring the router's session page forward too.
            QMetaObject::invokeMethod(w, "showSession", Q_ARG(QWidget *, m_lastSource.data()));
            w->showNormal();
            w->raise();
            w->activateWindow();
        }
        if (m_lastClick)
            m_lastClick();
    });
    connect(m_icon, &QSystemTrayIcon::activated, this, [](QSystemTrayIcon::ActivationReason r) {
        if (r != QSystemTrayIcon::Trigger && r != QSystemTrayIcon::DoubleClick)
            return;
        // Bring the most recent window forward.
        QWidget *target = QApplication::activeWindow();
        if (!target)
            for (QWidget *w : QApplication::topLevelWidgets())
                if (w->isWindow() && w->isVisible() && !w->windowTitle().isEmpty() && !qobject_cast<QMenu *>(w))
                    target = w;
        if (target) {
            target->showNormal();
            target->raise();
            target->activateWindow();
        }
    });
    m_icon->show();
}

bool Tray::notificationsEnabled() const
{
    return QSettings().value(QStringLiteral("tray/notify"), true).toBool();
}

void Tray::setNotificationsEnabled(bool on)
{
    QSettings().setValue(QStringLiteral("tray/notify"), on);
    if (m_notifyAction && m_notifyAction->isChecked() != on)
        m_notifyAction->setChecked(on);
}

void Tray::notify(QWidget *source, const QString &title, const QString &text, std::function<void()> onClick,
                  bool warning)
{
    ++m_count;
    m_lastText = title + QStringLiteral(": ") + text;
    if (!m_icon || !notificationsEnabled())
        return;
    // Already in front of the user. (In the one window a router that is not on screen is hidden.)
    if (source && source->isVisible() && source->window()->isActiveWindow() && !source->window()->isMinimized())
        return;
    m_lastSource = source;
    m_lastClick = std::move(onClick);
    m_icon->showMessage(title, text, warning ? QSystemTrayIcon::Warning : QSystemTrayIcon::Information, 8000);
}
