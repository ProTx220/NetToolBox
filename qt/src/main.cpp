#include "core/CrashHandler.h"
#include "core/SecretBox.h"
#include "term/PtyProcess.h"
#include "ui/Icons.h"
#include "ui/LauncherWindow.h"
#include "ui/Theme.h"
#include "ui/Tray.h"

#include <QApplication>
#include <QCommandLineParser>
#include <QFile>
#include <QImageReader>
#include <QSslSocket>
#include <QStyleFactory>
#include <QTime>
#include <QTimer>
#include <QWidget>

namespace {
// TELTOBOX_LOG=<file>: append all Qt log output to a file (GUI builds have no console).
void fileLogHandler(QtMsgType type, const QMessageLogContext &, const QString &msg)
{
    static QFile file(qEnvironmentVariable("TELTOBOX_LOG"));
    if (!file.isOpen() && !file.open(QIODevice::Append | QIODevice::Text))
        return;
    static const char *names[] = {"debug", "warning", "critical", "fatal", "info"};
    file.write(QStringLiteral("%1 [%2] %3\n")
                   .arg(QTime::currentTime().toString(QStringLiteral("HH:mm:ss.zzz")),
                        QLatin1String(names[qBound(0, int(type), 4)]), msg)
                   .toUtf8());
    file.flush();
}
// --diag <file>: what this build carries (useful for the single static exe, which has no
// plugin folders to look at).
bool writeDiagnostics(const QString &path)
{
    QStringList lines;
    lines << QStringLiteral("TeltoBox %1, Qt %2 (%3)")
                 .arg(QCoreApplication::applicationVersion(), QString::fromLatin1(qVersion()),
#ifdef QT_STATIC
                      QStringLiteral("static")
#else
                      QStringLiteral("shared")
#endif
                 );
    lines << QStringLiteral("platform: %1").arg(QGuiApplication::platformName());
    lines << QStringLiteral("styles: %1").arg(QStyleFactory::keys().join(u' '));
    QStringList formats;
    for (const QByteArray &f : QImageReader::supportedImageFormats())
        formats << QString::fromLatin1(f);
    lines << QStringLiteral("image formats: %1").arg(formats.join(u' '));
    lines << QStringLiteral("tls backends: %1 (active: %2, supported: %3, library: %4)")
                 .arg(QSslSocket::availableBackends().join(u' '), QSslSocket::activeBackend(),
                      QSslSocket::supportsSsl() ? QStringLiteral("yes") : QStringLiteral("no"),
                      QSslSocket::sslLibraryVersionString());
    lines << QStringLiteral("svg icons: %1").arg(Icons::get(QStringLiteral("router")).pixmap(32).isNull() ? QStringLiteral("no")
                                                                                                         : QStringLiteral("yes"));
    lines << QStringLiteral("ssh: %1").arg(PtyProcess::findSsh().isEmpty() ? QStringLiteral("not found") : PtyProcess::findSsh());
    lines << QStringLiteral("passwords: %1").arg(SecretBox::backend());
    QFile f(path);
    if (!f.open(QIODevice::WriteOnly | QIODevice::Text))
        return false;
    lines << QString();
    f.write(lines.join(QLatin1Char('\n')).toUtf8());
    return true;
}
} // namespace

int main(int argc, char *argv[])
{
    CrashHandler::install();
    if (qEnvironmentVariableIsSet("TELTOBOX_LOG"))
        qInstallMessageHandler(fileLogHandler);
    QApplication app(argc, argv);
    QApplication::setApplicationName(QStringLiteral("TeltoBox"));
    QApplication::setOrganizationName(QStringLiteral("TeltoBox"));
    QApplication::setApplicationVersion(QStringLiteral(TELTOBOX_VERSION));
    // Linux desktops (Wayland app id): match windows to teltobox.desktop and its icon.
    QGuiApplication::setDesktopFileName(QStringLiteral("teltobox"));

    QCommandLineParser cli;
    cli.setApplicationDescription(QStringLiteral("WinBox-style client for Teltonika RutOS routers"));
    cli.addHelpOption();
    cli.addVersionOption();
    QCommandLineOption httpOpt(QStringLiteral("http"), QStringLiteral("Use plain HTTP instead of HTTPS"));
    QCommandLineOption openOpt(QStringLiteral("open"),
                               QStringLiteral("Pages to open after connect, e.g. mobile,interfaces"),
                               QStringLiteral("pages"));
    QCommandLineOption themeOpt(QStringLiteral("theme"), QStringLiteral("system | dark | light"),
                                QStringLiteral("theme"), QStringLiteral("system"));
    cli.addOption(httpOpt);
    cli.addOption(openOpt);
    cli.addOption(themeOpt);
    // Dev helper: render every visible top-level window to <dir>/<n>.png after a few seconds, then quit.
    QCommandLineOption grabOpt(QStringLiteral("grab"), QStringLiteral("Save window screenshots to <dir> and quit"),
                               QStringLiteral("dir"));
    grabOpt.setFlags(QCommandLineOption::HiddenFromHelp);
    cli.addOption(grabOpt);
    QCommandLineOption diagOpt(QStringLiteral("diag"), QStringLiteral("Write build diagnostics to <file> and quit"),
                               QStringLiteral("file"));
    diagOpt.setFlags(QCommandLineOption::HiddenFromHelp);
    cli.addOption(diagOpt);
    QCommandLineOption iconOpt(QStringLiteral("export-icon"), QStringLiteral("Save the app icon as PNGs into <dir> and quit"),
                               QStringLiteral("dir"));
    iconOpt.setFlags(QCommandLineOption::HiddenFromHelp);
    cli.addOption(iconOpt);
    QCommandLineOption floatOpt(QStringLiteral("floating"), QStringLiteral("Start device windows in floating-windows mode"));
    floatOpt.setFlags(QCommandLineOption::HiddenFromHelp);
    cli.addOption(floatOpt);
    cli.addPositionalArgument(QStringLiteral("address"), QStringLiteral("Router address (ip or host:port)"),
                              QStringLiteral("[address"));
    cli.addPositionalArgument(QStringLiteral("user"), QStringLiteral("Login"), QStringLiteral("[user"));
    cli.addPositionalArgument(QStringLiteral("password"), QStringLiteral("Password"),
                              QStringLiteral("[password]]]"));
    cli.process(app);

    const QString theme = cli.value(themeOpt).toLower();
    Theme::apply(app, theme == QLatin1String("dark")    ? Theme::Mode::Dark
                      : theme == QLatin1String("light") ? Theme::Mode::Light
                                                        : Theme::Mode::System);
    QApplication::setWindowIcon(Icons::appIcon());
    Tray::instance(); // tray icon + notifications (offline routers, new SMS)

    if (cli.isSet(iconOpt)) { // packaging: source of packaging/windows/teltobox.ico
        for (int s : {16, 20, 24, 32, 40, 48, 64, 128, 256})
            Icons::brandMark(s, Icons::brandColor(), 4.0)
                .toImage()
                .scaled(s, s, Qt::IgnoreAspectRatio, Qt::SmoothTransformation)
                .save(QStringLiteral("%1/teltobox-%2.png").arg(cli.value(iconOpt)).arg(s));
        return 0;
    }
    if (cli.isSet(diagOpt))
        return writeDiagnostics(cli.value(diagOpt)) ? 0 : 1;

    if (cli.isSet(floatOpt))
        qputenv("TELTOBOX_FLOATING", "1");

    LauncherWindow w;
    w.show();

    const QStringList args = cli.positionalArguments();
    if (!args.isEmpty())
        w.quickConnect(args.value(0), args.value(1), args.value(2), !cli.isSet(httpOpt),
                       cli.value(openOpt).split(u',', Qt::SkipEmptyParts));

    if (cli.isSet(grabOpt)) {
        const QString dir = cli.value(grabOpt);
        const int delayMs = qEnvironmentVariableIntValue("TELTOBOX_GRAB_DELAY_MS") > 0
                                ? qEnvironmentVariableIntValue("TELTOBOX_GRAB_DELAY_MS")
                                : 9000;
        QTimer::singleShot(delayMs, &app, [dir] {
            int n = 0;
            for (QWidget *top : QApplication::topLevelWidgets())
                if (top->isVisible() && top->isWindow() && top->width() > 100)
                    top->grab().save(QStringLiteral("%1/grab%2.png").arg(dir).arg(n++));
            // Close windows normally so they save their state (workspace, geometry).
            QApplication::closeAllWindows();
            QApplication::quit();
        });
    }

    return app.exec();
}
