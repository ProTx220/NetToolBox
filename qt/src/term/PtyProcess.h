#pragma once

#include <QByteArray>
#include <QObject>
#include <QStringList>

#include <memory>

// A program running in a pseudo terminal: what it prints comes out of readyRead (with all
// its escape sequences), what we write is its keyboard.
//   Windows: ConPTY (CreatePseudoConsole, Windows 10 1809+).
//   Linux / macOS: forkpty().
class PtyProcess : public QObject
{
    Q_OBJECT
public:
    explicit PtyProcess(QObject *parent = nullptr);
    ~PtyProcess() override;

    // `env`: extra "NAME=value" entries for the child (TERM is set to xterm-256color).
    bool start(const QString &program, const QStringList &args, int cols, int rows,
               const QStringList &env = {});
    void write(const QByteArray &data);
    void resize(int cols, int rows);
    void terminate();
    bool isRunning() const;
    int exitCode() const { return m_exitCode; }
    QString errorString() const { return m_error; }

    // Full path of the ssh client, or empty when none is installed.
    static QString findSsh();

signals:
    void readyRead(const QByteArray &data);
    void finished(int exitCode);

private:
    struct Impl;
    std::unique_ptr<Impl> d;
    int m_exitCode = -1;
    QString m_error;
    friend struct Impl;
};
