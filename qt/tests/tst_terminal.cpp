// Built-in SSH terminal: VT emulator, key mapping, programs in a pseudo terminal
// (ConPTY on Windows, forkpty on Linux), saved-password prompt, real ssh client.
#include "term/PtyProcess.h"
#include "term/TerminalEmulator.h"
#include "term/TerminalWidget.h"
#include "ui/SshView.h"
#include "ui/Theme.h"

#include <QApplication>
#include <QSignalSpy>
#include <QSpinBox>
#include <QTest>

class TerminalTest : public QObject
{
    Q_OBJECT
private slots:
    void initTestCase()
    {
        Theme::apply(*qApp, Theme::Mode::Dark);
    }

    void emulatorText()
    {
        TerminalEmulator t(20, 5);
        t.feed("hello\r\nworld");
        QCOMPARE(t.screenText(), QStringLiteral("hello\nworld"));
        QCOMPARE(t.cursor(), QPoint(5, 1));

        // Autowrap at the right edge.
        t.reset();
        t.feed(QByteArray(25, 'x'));
        QCOMPARE(t.lineText(t.scrollbackLines()), QString(20, u'x'));
        QCOMPARE(t.lineText(t.scrollbackLines() + 1), QString(5, u'x'));

        // Cursor position, erase to end of line / screen.
        t.reset();
        t.feed("abcdef\r\nghijkl\x1b[1;3H\x1b[K\x1b[2;2H\x1b[J");
        QCOMPARE(t.screenText(), QStringLiteral("ab\ng"));

        // Insert / delete characters.
        t.reset();
        t.feed("abcdef\x1b[1;2H\x1b[2P");
        QCOMPARE(t.lineText(t.scrollbackLines()), QStringLiteral("adef"));
        t.feed("\x1b[1;2H\x1b[2@");
        QCOMPARE(t.lineText(t.scrollbackLines()), QStringLiteral("a  def"));

        // UTF-8 split across two reads, DEC line drawing.
        t.reset();
        const QByteArray cyr = QStringLiteral("Привіт").toUtf8();
        t.feed(cyr.left(3));
        t.feed(cyr.mid(3));
        t.feed("\x1b(0lqk\x1b(B");
        QCOMPARE(t.lineText(t.scrollbackLines()), QStringLiteral("Привіт┌─┐"));
    }

    void emulatorColours()
    {
        TerminalEmulator t(20, 5);
        t.feed("\x1b[1;31mR\x1b[38;5;208mO\x1b[48;2;1;2;3mT\x1b[0mN");
        const auto &l = t.screenLine(0);
        QCOMPARE(l[0].attr.fg, 1u);
        QVERIFY(l[0].attr.bold);
        QCOMPARE(l[1].attr.fg, 208u);
        QCOMPARE(l[2].attr.bg, TerminalEmulator::TrueColor | 0x010203u);
        QCOMPARE(l[3].attr.fg, TerminalEmulator::Default);
        QVERIFY(!l[3].attr.bold);
    }

    void emulatorScrolling()
    {
        TerminalEmulator t(20, 5);
        for (int i = 1; i <= 8; ++i)
            t.feed(QByteArray::number(i) + "\r\n");
        QCOMPARE(t.scrollbackLines(), 4);
        QCOMPARE(t.lineText(0), QStringLiteral("1"));
        QCOMPARE(t.lineText(t.scrollbackLines()), QStringLiteral("5"));

        // Scroll region: only rows 2..4 move, nothing goes to the history.
        t.reset();
        t.clearScrollback();
        t.feed("top\r\na\r\nb\r\nc\r\nbottom\x1b[2;4r\x1b[4;1H\nnew");
        QCOMPARE(t.screenText(), QStringLiteral("top\nb\nc\nnew\nbottom"));
        QCOMPARE(t.scrollbackLines(), 0);

        // Smaller window keeps the cursor line; a bigger one brings the history back.
        t.reset();
        t.clearScrollback();
        t.feed("1\r\n2\r\n3\r\n4\r\n5");
        t.resize(20, 3);
        QCOMPARE(t.screenText(), QStringLiteral("3\n4\n5"));
        QCOMPARE(t.cursor().y(), 2);
        t.resize(20, 5);
        QCOMPARE(t.screenText(), QStringLiteral("1\n2\n3\n4\n5"));
    }

    void emulatorAltScreenAndReports()
    {
        TerminalEmulator t(20, 5);
        t.feed("$ prompt");
        t.feed("\x1b[?1049h\x1b[2J\x1b[Hfull screen app");
        QVERIFY(t.altScreen());
        QCOMPARE(t.screenText(), QStringLiteral("full screen app"));
        t.feed("\x1b[?1049l");
        QVERIFY(!t.altScreen());
        QCOMPARE(t.screenText(), QStringLiteral("$ prompt"));
        QCOMPARE(t.cursor(), QPoint(8, 0));

        QSignalSpy reply(&t, &TerminalEmulator::reply);
        t.reset();
        t.feed("ab\x1b[6n\x1b[c");
        QCOMPARE(reply.count(), 2);
        QCOMPARE(reply.at(0).at(0).toByteArray(), QByteArray("\x1b[1;3R"));
        t.feed("\x1b]0;root@RUTX11: ~\x07");
        QCOMPARE(t.title(), QStringLiteral("root@RUTX11: ~"));
        t.feed("\x1b]2;other\x1b\\x");
        QCOMPARE(t.title(), QStringLiteral("other"));
        QCOMPARE(t.lineText(t.scrollbackLines()), QStringLiteral("abx"));
    }

    void keys()
    {
        using W = TerminalWidget;
        QCOMPARE(W::keyBytes(Qt::Key_Up, Qt::NoModifier, {}, false), QByteArray("\x1b[A"));
        QCOMPARE(W::keyBytes(Qt::Key_Up, Qt::NoModifier, {}, true), QByteArray("\x1bOA"));
        QCOMPARE(W::keyBytes(Qt::Key_Up, Qt::ControlModifier, {}, false), QByteArray("\x1b[1;5A"));
        QCOMPARE(W::keyBytes(Qt::Key_C, Qt::ControlModifier, QStringLiteral("\x03"), false), QByteArray("\x03"));
        QCOMPARE(W::keyBytes(Qt::Key_X, Qt::AltModifier, QStringLiteral("x"), false), QByteArray("\x1bx"));
        QCOMPARE(W::keyBytes(Qt::Key_F5, Qt::NoModifier, {}, false), QByteArray("\x1b[15~"));
        QCOMPARE(W::keyBytes(Qt::Key_Delete, Qt::NoModifier, {}, false), QByteArray("\x1b[3~"));
        QCOMPARE(W::keyBytes(Qt::Key_Backspace, Qt::NoModifier, {}, false), QByteArray("\x7f"));
        QCOMPARE(W::keyBytes(Qt::Key_Return, Qt::NoModifier, QStringLiteral("\r"), false), QByteArray("\r"));
        QCOMPARE(W::keyBytes(Qt::Key_unknown, Qt::NoModifier, QStringLiteral("ї"), false), QStringLiteral("ї").toUtf8());
        QVERIFY(SshView::isPasswordPrompt(QStringLiteral("root@192.168.1.1's password: ")));
        QVERIFY(SshView::isPasswordPrompt(QStringLiteral("Password:")));
        QVERIFY(!SshView::isPasswordPrompt(QStringLiteral("root@RUTX11:~# echo password")));
    }

    void runsProgram()
    {
        SshView view(QStringLiteral("127.0.0.1"), QStringLiteral("root"), QString());
        view.resize(900, 500);
        QSignalSpy ended(&view, &SshView::sessionEnded);
#ifdef Q_OS_WIN
        QVERIFY(view.startProgram(QStringLiteral("cmd.exe"), {QStringLiteral("/c"), QStringLiteral("echo hello-pty")}));
#else
        QVERIFY(view.startProgram(QStringLiteral("/bin/sh"), {QStringLiteral("-c"), QStringLiteral("echo hello-pty")}));
#endif
        view.show();
        QTRY_COMPARE_WITH_TIMEOUT(ended.count(), 1, 15000);
        QCOMPARE(ended.at(0).at(0).toInt(), 0);
        QVERIFY2(view.screenText().contains(QLatin1String("hello-pty")), qPrintable(view.screenText()));
        QVERIFY(!view.isConnected());
    }

    void typesSavedPassword()
    {
        SshView view(QStringLiteral("127.0.0.1"), QStringLiteral("root"), QStringLiteral("s3cret"));
        view.resize(900, 500);
        view.setAutoPassword(true);
        QSignalSpy sent(&view, &SshView::passwordSent);
        QSignalSpy ended(&view, &SshView::sessionEnded);
#ifdef Q_OS_WIN
        QVERIFY(view.startProgram(QStringLiteral("cmd.exe"),
                                  {QStringLiteral("/v:on"), QStringLiteral("/c"),
                                   QStringLiteral("set /p x=root@router's password: & echo got:!x!")}));
#else
        QVERIFY(view.startProgram(QStringLiteral("/bin/sh"),
                                  {QStringLiteral("-c"),
                                   QStringLiteral("printf \"root@router's password: \"; read x; echo got:$x")}));
#endif
        view.show();
        QTRY_COMPARE_WITH_TIMEOUT(ended.count(), 1, 15000);
        QCOMPARE(sent.count(), 1);
        QVERIFY2(view.screenText().contains(QLatin1String("got:s3cret")), qPrintable(view.screenText()));
    }

    void sshToClosedPort()
    {
        if (PtyProcess::findSsh().isEmpty())
            QSKIP("no ssh client on this machine");
        SshView view(QStringLiteral("127.0.0.1"), QStringLiteral("root"), QString());
        view.resize(900, 500);
        view.findChild<QSpinBox *>()->setValue(1);
        QCOMPARE(view.sshArguments().last(), QStringLiteral("root@127.0.0.1"));
        QVERIFY(view.sshArguments().contains(QStringLiteral("1")));
        QSignalSpy ended(&view, &SshView::sessionEnded);
        view.show(); // starts ssh by itself
        QTRY_COMPARE_WITH_TIMEOUT(ended.count(), 1, 20000);
        QVERIFY(ended.at(0).at(0).toInt() != 0);
        QVERIFY2(view.screenText().contains(QLatin1String("refused"), Qt::CaseInsensitive),
                 qPrintable(view.screenText()));
        if (qEnvironmentVariableIsSet("TELTOBOX_TEST_GRAB"))
            view.grab().save(qEnvironmentVariable("TELTOBOX_TEST_GRAB") + QStringLiteral("/ssh.png"));
    }
};

QTEST_MAIN(TerminalTest)
#include "tst_terminal.moc"
