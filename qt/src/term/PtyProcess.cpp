#include "PtyProcess.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QPointer>
#include <QProcessEnvironment>
#include <QRegularExpression>
#include <QStandardPaths>

#include <atomic>
#include <thread>

#ifdef Q_OS_WIN
#include <QWinEventNotifier>
#include <windows.h>
#else
#include <QSocketNotifier>
#include <cerrno>
#include <csignal>
#include <cstring>
#include <fcntl.h>
#include <sys/ioctl.h>
#include <sys/wait.h>
#include <termios.h>
#include <unistd.h>
#if defined(Q_OS_MACOS) || defined(Q_OS_FREEBSD)
#include <util.h>
#else
#include <pty.h>
#endif
#endif

QString PtyProcess::findSsh()
{
#ifdef Q_OS_WIN
    // Windows' own OpenSSH client first (it is made for the Windows console / ConPTY).
    const QString system = QStringLiteral("C:/Windows/System32/OpenSSH/ssh.exe");
    if (QFileInfo::exists(system))
        return system;
#endif
    return QStandardPaths::findExecutable(QStringLiteral("ssh"));
}

#ifdef Q_OS_WIN
// --- Windows: ConPTY ------------------------------------------------------------------------
namespace {
QString quoteArg(const QString &a)
{
    if (!a.isEmpty() && !a.contains(QRegularExpression(QStringLiteral("[\\s\"]"))))
        return a;
    QString out = QStringLiteral("\"");
    int slashes = 0;
    for (QChar c : a) {
        if (c == u'\\') {
            ++slashes;
            continue;
        }
        if (c == u'"') {
            out += QString(slashes * 2 + 1, u'\\');
            out += c;
        } else {
            out += QString(slashes, u'\\');
            out += c;
        }
        slashes = 0;
    }
    out += QString(slashes * 2, u'\\');
    out += u'"';
    return out;
}
} // namespace

struct PtyProcess::Impl {
    HPCON pty = nullptr;
    HANDLE inWrite = INVALID_HANDLE_VALUE;  // our end: keyboard
    HANDLE outRead = INVALID_HANDLE_VALUE;  // our end: screen
    PROCESS_INFORMATION pi{};
    QWinEventNotifier *exitNotifier = nullptr;
    std::thread reader;
    bool running = false;

    void closePty()
    {
        if (pty) {
            ClosePseudoConsole(pty); // ends the reader's ReadFile once the output is drained
            pty = nullptr;
        }
    }
    void cleanup()
    {
        closePty();
        if (inWrite != INVALID_HANDLE_VALUE)
            CloseHandle(std::exchange(inWrite, INVALID_HANDLE_VALUE));
        if (reader.joinable())
            reader.join();
        if (outRead != INVALID_HANDLE_VALUE)
            CloseHandle(std::exchange(outRead, INVALID_HANDLE_VALUE));
        if (pi.hProcess)
            CloseHandle(std::exchange(pi.hProcess, nullptr));
        if (pi.hThread)
            CloseHandle(std::exchange(pi.hThread, nullptr));
    }
};

PtyProcess::PtyProcess(QObject *parent)
    : QObject(parent)
    , d(std::make_unique<Impl>())
{
}

PtyProcess::~PtyProcess()
{
    if (d->running && d->pi.hProcess)
        TerminateProcess(d->pi.hProcess, 1);
    delete d->exitNotifier;
    d->exitNotifier = nullptr;
    d->cleanup();
}

bool PtyProcess::start(const QString &program, const QStringList &args, int cols, int rows, const QStringList &env)
{
    if (d->running) {
        m_error = tr("Already running");
        return false;
    }
    d->cleanup();
    m_exitCode = -1;

    HANDLE inRead = INVALID_HANDLE_VALUE, outWrite = INVALID_HANDLE_VALUE;
    if (!CreatePipe(&inRead, &d->inWrite, nullptr, 0) || !CreatePipe(&d->outRead, &outWrite, nullptr, 0)) {
        m_error = tr("Could not create pipes");
        return false;
    }
    const COORD size{SHORT(qBound(2, cols, 32767)), SHORT(qBound(1, rows, 32767))};
    const HRESULT hr = CreatePseudoConsole(size, inRead, outWrite, 0, &d->pty);
    CloseHandle(inRead);
    CloseHandle(outWrite);
    if (FAILED(hr)) {
        m_error = tr("This Windows has no pseudo console (needs Windows 10 1809 or newer)");
        d->cleanup();
        return false;
    }

    SIZE_T attrSize = 0;
    InitializeProcThreadAttributeList(nullptr, 1, 0, &attrSize);
    QByteArray attrBuf(qsizetype(attrSize), 0);
    STARTUPINFOEXW si{};
    si.StartupInfo.cb = sizeof(STARTUPINFOEXW);
    // Without this the child inherits *our* std handles when they are redirected (tests, a
    // launcher that pipes output) and writes there instead of into the pseudo console.
    si.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
    si.StartupInfo.hStdInput = nullptr;
    si.StartupInfo.hStdOutput = nullptr;
    si.StartupInfo.hStdError = nullptr;
    si.lpAttributeList = reinterpret_cast<LPPROC_THREAD_ATTRIBUTE_LIST>(attrBuf.data());
    InitializeProcThreadAttributeList(si.lpAttributeList, 1, 0, &attrSize);
    UpdateProcThreadAttribute(si.lpAttributeList, 0, PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, d->pty, sizeof(HPCON),
                              nullptr, nullptr);

    QStringList parts{quoteArg(QDir::toNativeSeparators(program))};
    for (const QString &a : args)
        parts << quoteArg(a);
    std::wstring cmd = parts.join(u' ').toStdWString();

    // Environment: ours + TERM + the extras.
    QStringList vars = QProcessEnvironment::systemEnvironment().toStringList();
    QStringList extra = env;
    extra << QStringLiteral("TERM=xterm-256color");
    for (const QString &e : std::as_const(extra)) {
        const QString name = e.section(u'=', 0, 0) + u'=';
        vars.removeIf([&name](const QString &v) { return v.startsWith(name, Qt::CaseInsensitive); });
        vars << e;
    }
    std::wstring block;
    for (const QString &v : std::as_const(vars)) {
        block += v.toStdWString();
        block.push_back(L'\0');
    }
    block.push_back(L'\0');

    const BOOL ok = CreateProcessW(nullptr, cmd.data(), nullptr, nullptr, FALSE,
                                   EXTENDED_STARTUPINFO_PRESENT | CREATE_UNICODE_ENVIRONMENT, block.data(), nullptr,
                                   &si.StartupInfo, &d->pi);
    DeleteProcThreadAttributeList(si.lpAttributeList);
    if (!ok) {
        m_error = tr("Could not start %1 (error %2)").arg(program).arg(GetLastError());
        d->cleanup();
        return false;
    }
    d->running = true;

    // Reader thread: blocking ReadFile until the pseudo console closes.
    QPointer<PtyProcess> self(this);
    HANDLE out = d->outRead;
    d->reader = std::thread([self, out] {
        char buf[16384];
        DWORD n = 0;
        while (ReadFile(out, buf, sizeof buf, &n, nullptr) && n > 0) {
            QByteArray chunk(buf, qsizetype(n));
            QMetaObject::invokeMethod(
                self.data(),
                [self, chunk] {
                    if (self)
                        emit self->readyRead(chunk);
                },
                Qt::QueuedConnection);
        }
    });

    d->exitNotifier = new QWinEventNotifier(d->pi.hProcess, this);
    connect(d->exitNotifier, &QWinEventNotifier::activated, this, [this] {
        d->exitNotifier->setEnabled(false);
        DWORD code = 0;
        GetExitCodeProcess(d->pi.hProcess, &code);
        m_exitCode = int(code);
        d->running = false;
        // Close the console so the reader sees the end, then deliver what is still queued.
        d->closePty();
        if (d->reader.joinable())
            d->reader.join();
        QMetaObject::invokeMethod(this, [this] { emit finished(m_exitCode); }, Qt::QueuedConnection);
    });
    return true;
}

void PtyProcess::write(const QByteArray &data)
{
    if (!d->running || d->inWrite == INVALID_HANDLE_VALUE)
        return;
    DWORD written = 0;
    WriteFile(d->inWrite, data.constData(), DWORD(data.size()), &written, nullptr);
}

void PtyProcess::resize(int cols, int rows)
{
    if (d->pty)
        ResizePseudoConsole(d->pty, COORD{SHORT(qBound(2, cols, 32767)), SHORT(qBound(1, rows, 32767))});
}

void PtyProcess::terminate()
{
    if (d->running && d->pi.hProcess)
        TerminateProcess(d->pi.hProcess, 1);
}

bool PtyProcess::isRunning() const
{
    return d->running;
}

#else
// --- Linux / macOS: forkpty -----------------------------------------------------------------
struct PtyProcess::Impl {
    int master = -1;
    pid_t pid = -1;
    QSocketNotifier *notifier = nullptr;
    bool running = false;
};

PtyProcess::PtyProcess(QObject *parent)
    : QObject(parent)
    , d(std::make_unique<Impl>())
{
}

PtyProcess::~PtyProcess()
{
    delete d->notifier;
    if (d->running && d->pid > 0) {
        ::kill(d->pid, SIGHUP);
        int status = 0;
        if (::waitpid(d->pid, &status, WNOHANG) == 0) {
            ::kill(d->pid, SIGKILL);
            ::waitpid(d->pid, &status, 0);
        }
    }
    if (d->master >= 0)
        ::close(d->master);
}

bool PtyProcess::start(const QString &program, const QStringList &args, int cols, int rows, const QStringList &env)
{
    if (d->running) {
        m_error = tr("Already running");
        return false;
    }
    m_exitCode = -1;
    // Build everything the child needs before fork(): only async-signal-safe calls after it.
    QList<QByteArray> argStore{QFile::encodeName(program)};
    for (const QString &a : args)
        argStore << a.toLocal8Bit();
    std::vector<char *> argv;
    for (QByteArray &a : argStore)
        argv.push_back(a.data());
    argv.push_back(nullptr);
    QList<QByteArray> envStore{QByteArrayLiteral("TERM=xterm-256color")};
    for (const QString &e : env)
        envStore << e.toLocal8Bit();

    winsize ws{};
    ws.ws_col = static_cast<unsigned short>(qBound(2, cols, 32767));
    ws.ws_row = static_cast<unsigned short>(qBound(1, rows, 32767));
    int master = -1;
    const pid_t pid = ::forkpty(&master, nullptr, nullptr, &ws);
    if (pid < 0) {
        m_error = tr("forkpty failed: %1").arg(QString::fromLocal8Bit(std::strerror(errno)));
        return false;
    }
    if (pid == 0) {
        for (QByteArray &e : envStore)
            ::putenv(e.data());
        ::execvp(argv[0], argv.data());
        ::_exit(127);
    }
    d->master = master;
    d->pid = pid;
    d->running = true;
    ::fcntl(master, F_SETFL, ::fcntl(master, F_GETFL) | O_NONBLOCK);
    d->notifier = new QSocketNotifier(master, QSocketNotifier::Read, this);
    connect(d->notifier, &QSocketNotifier::activated, this, [this] {
        char buf[16384];
        for (;;) {
            const ssize_t n = ::read(d->master, buf, sizeof buf);
            if (n > 0) {
                emit readyRead(QByteArray(buf, qsizetype(n)));
                continue;
            }
            if (n < 0 && (errno == EAGAIN || errno == EINTR))
                return;
            // EOF / EIO: the child closed the terminal (it exited).
            d->notifier->setEnabled(false);
            int status = 0;
            ::waitpid(d->pid, &status, 0);
            m_exitCode = WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status);
            d->running = false;
            ::close(d->master);
            d->master = -1;
            emit finished(m_exitCode);
            return;
        }
    });
    return true;
}

void PtyProcess::write(const QByteArray &data)
{
    if (d->master < 0)
        return;
    qsizetype off = 0;
    while (off < data.size()) {
        const ssize_t n = ::write(d->master, data.constData() + off, size_t(data.size() - off));
        if (n > 0)
            off += n;
        else if (n < 0 && errno != EAGAIN && errno != EINTR)
            return;
    }
}

void PtyProcess::resize(int cols, int rows)
{
    if (d->master < 0)
        return;
    winsize ws{};
    ws.ws_col = static_cast<unsigned short>(qBound(2, cols, 32767));
    ws.ws_row = static_cast<unsigned short>(qBound(1, rows, 32767));
    ::ioctl(d->master, TIOCSWINSZ, &ws); // the kernel sends SIGWINCH to the program
}

void PtyProcess::terminate()
{
    if (d->running && d->pid > 0)
        ::kill(d->pid, SIGHUP);
}

bool PtyProcess::isRunning() const
{
    return d->running;
}
#endif
