#pragma once

#include <QObject>
#include <QPointer>

#include <functional>

class QAction;
class QSystemTrayIcon;
class QWidget;

// Tray icon + desktop notifications ("RUTX11 is offline", "New SMS from …").
// One per application; does nothing where the platform has no system tray (offscreen tests).
class Tray : public QObject
{
    Q_OBJECT
public:
    static Tray *instance();

    bool available() const { return m_icon != nullptr; }
    bool notificationsEnabled() const;
    void setNotificationsEnabled(bool on); // remembered in QSettings ("tray/notify")

    // Shows a notification unless `source`'s window is the active one (the user is looking at it).
    // Clicking the bubble raises `source` and runs `onClick`.
    void notify(QWidget *source, const QString &title, const QString &text, std::function<void()> onClick = {},
                bool warning = false);

    // How many notifications were requested (tests / diagnostics), shown or not.
    int notifyCount() const { return m_count; }
    QString lastText() const { return m_lastText; }

private:
    explicit Tray(QObject *parent = nullptr);
    void showMenu();

    QSystemTrayIcon *m_icon = nullptr;
    QAction *m_notifyAction = nullptr;
    QPointer<QWidget> m_lastSource;
    std::function<void()> m_lastClick;
    int m_count = 0;
    QString m_lastText;
};
