#pragma once

#include <QStringList>
#include <QWidget>

class PtyProcess;
class QCheckBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QSpinBox;
class StatusDot;
class TerminalWidget;

// SSH session to the router inside the app: the system's OpenSSH client runs in a pseudo
// terminal (ConPTY on Windows, forkpty on Linux) and TerminalWidget draws it.
class SshView : public QWidget
{
    Q_OBJECT
public:
    SshView(const QString &host, const QString &user, const QString &password, QWidget *parent = nullptr);
    ~SshView() override;

    void connectToHost();
    void disconnectFromHost();
    // Runs any program in the terminal instead of ssh (tests, other tools).
    bool startProgram(const QString &program, const QStringList &args);
    bool isConnected() const;
    TerminalWidget *terminal() const { return m_term; }
    QString screenText() const;
    // ssh command line for the current fields (public for tests).
    QStringList sshArguments() const;
    void setAutoPassword(bool on);

    // "password:" style prompt at the end of the cursor line?
    static bool isPasswordPrompt(const QString &line);

signals:
    void sessionStarted();
    void sessionEnded(int exitCode);
    void passwordSent();
    void externalRequested(); // open the system's own terminal instead

protected:
    void showEvent(QShowEvent *e) override;

private:
    void onOutput(const QByteArray &data);
    void onFinished(int code);
    void setState(int state); // 0 idle, 1 connecting, 2 connected, 3 closed
    void notice(const QString &text);

    QString m_password;
    PtyProcess *m_pty = nullptr;
    TerminalWidget *m_term = nullptr;
    StatusDot *m_dot = nullptr;
    QLabel *m_state = nullptr;
    QLineEdit *m_user = nullptr;
    QLineEdit *m_host = nullptr;
    QSpinBox *m_port = nullptr;
    QPushButton *m_connectBtn = nullptr;
    QCheckBox *m_autoPass = nullptr;
    bool m_passwordSent = false;
    bool m_started = false;
    bool m_sawOutput = false;
};
