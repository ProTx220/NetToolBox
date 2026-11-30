#include "SshView.h"
#include "Icons.h"
#include "Theme.h"
#include "Widgets.h"

#include "term/PtyProcess.h"
#include "term/TerminalWidget.h"

#include <QCheckBox>
#include <QHBoxLayout>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QRegularExpression>
#include <QSettings>
#include <QShowEvent>
#include <QSpinBox>
#include <QStyle>
#include <QToolButton>
#include <QVBoxLayout>

namespace {
enum { Idle, Connecting, Connected, Closed };
}

bool SshView::isPasswordPrompt(const QString &line)
{
    static const QRegularExpression re(QStringLiteral(R"((password|passphrase)[^:\n]{0,60}:\s*$)"),
                                       QRegularExpression::CaseInsensitiveOption);
    return re.match(line).hasMatch();
}

SshView::SshView(const QString &host, const QString &user, const QString &password, QWidget *parent)
    : QWidget(parent)
    , m_password(password)
{
    const ThemeTokens &t = Theme::tokens();
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(14, 10, 14, 12);
    root->setSpacing(8);

    auto *bar = new QHBoxLayout;
    bar->setSpacing(6);
    m_dot = new StatusDot(this);
    m_state = makeLabel(tr("Not connected"), QStringLiteral("Muted"), this);
    m_state->setMinimumWidth(110);
    m_user = new QLineEdit(user.isEmpty() ? QStringLiteral("root") : user, this);
    m_user->setFixedWidth(90);
    m_user->setToolTip(tr("SSH user"));
    m_host = new QLineEdit(host, this);
    m_host->setMinimumWidth(130);
    m_host->setToolTip(tr("Router address"));
    m_port = new QSpinBox(this);
    m_port->setRange(1, 65535);
    m_port->setValue(QSettings().value(QStringLiteral("ssh/port/") + host, 22).toInt());
    m_port->setToolTip(tr("SSH port"));
    m_port->setFixedWidth(76);
    m_connectBtn = new QPushButton(Icons::get(QStringLiteral("plug"), t.primaryText), tr("Connect"), this);
    m_connectBtn->setObjectName(QStringLiteral("Primary"));
    m_autoPass = new QCheckBox(tr("Type saved password"), this);
    m_autoPass->setChecked(!password.isEmpty() && QSettings().value(QStringLiteral("ssh/autoPassword"), true).toBool());
    m_autoPass->setEnabled(!password.isEmpty());
    m_autoPass->setToolTip(password.isEmpty() ? tr("No password saved for this router")
                                              : tr("Answer the first password prompt with the router's saved password"));
    auto *external = new QToolButton(this);
    external->setIcon(Icons::get(QStringLiteral("terminal")));
    external->setToolTip(tr("Open the session in the system's terminal instead"));
    bar->addWidget(m_dot);
    bar->addWidget(m_state);
    bar->addSpacing(6);
    bar->addWidget(m_user);
    bar->addWidget(makeLabel(QStringLiteral("@"), QStringLiteral("Muted"), this));
    bar->addWidget(m_host, 1);
    bar->addWidget(makeLabel(QStringLiteral(":"), QStringLiteral("Muted"), this));
    bar->addWidget(m_port);
    bar->addWidget(m_connectBtn);
    bar->addSpacing(6);
    bar->addWidget(m_autoPass);
    bar->addWidget(external);
    root->addLayout(bar);

    auto *frame = new QFrame(this);
    frame->setObjectName(QStringLiteral("Card"));
    auto *fl = new QVBoxLayout(frame);
    fl->setContentsMargins(6, 6, 2, 6);
    m_term = new TerminalWidget(frame);
    fl->addWidget(m_term);
    root->addWidget(frame, 1);

    m_pty = new PtyProcess(this);
    connect(m_pty, &PtyProcess::readyRead, this, &SshView::onOutput);
    connect(m_pty, &PtyProcess::finished, this, &SshView::onFinished);
    connect(m_term, &TerminalWidget::sendData, this, [this](const QByteArray &data) {
        if (m_pty->isRunning()) {
            m_pty->write(data);
            return;
        }
        // Session over: Enter connects again.
        if (data == "\r" && !m_pty->isRunning())
            connectToHost();
    });
    connect(m_term, &TerminalWidget::sizeChanged, m_pty, &PtyProcess::resize);
    connect(m_connectBtn, &QPushButton::clicked, this, [this] {
        if (m_pty->isRunning())
            disconnectFromHost();
        else
            connectToHost();
    });
    connect(m_host, &QLineEdit::returnPressed, this, &SshView::connectToHost);
    connect(m_autoPass, &QCheckBox::toggled, this,
            [](bool on) { QSettings().setValue(QStringLiteral("ssh/autoPassword"), on); });
    connect(external, &QToolButton::clicked, this, &SshView::externalRequested);
    connect(m_term->emulator(), &TerminalEmulator::titleChanged, this, [this](const QString &title) {
        if (m_pty->isRunning() && !title.isEmpty())
            m_state->setText(title.left(40));
    });
    setState(Idle);
}

SshView::~SshView() = default;

void SshView::showEvent(QShowEvent *e)
{
    QWidget::showEvent(e);
    m_term->setFocus();
    if (!m_started) {
        m_started = true;
        // Start once the widget has its size, so ssh gets the right terminal size.
        QMetaObject::invokeMethod(this, &SshView::connectToHost, Qt::QueuedConnection);
    }
}

void SshView::setAutoPassword(bool on)
{
    m_autoPass->setChecked(on);
}

QStringList SshView::sshArguments() const
{
    return {QStringLiteral("-p"), QString::number(m_port->value()),
            // First connection: remember the router's key; a *changed* key is still refused.
            QStringLiteral("-o"), QStringLiteral("StrictHostKeyChecking=accept-new"),
            QStringLiteral("-o"), QStringLiteral("ServerAliveInterval=30"),
            QStringLiteral("-o"), QStringLiteral("ServerAliveCountMax=3"),
            QStringLiteral("-o"), QStringLiteral("ConnectTimeout=10"),
            QStringLiteral("%1@%2").arg(m_user->text().trimmed(), m_host->text().trimmed())};
}

void SshView::connectToHost()
{
    if (m_pty->isRunning())
        return;
    m_started = true;
    const QString ssh = PtyProcess::findSsh();
    if (ssh.isEmpty()) {
        notice(tr("The OpenSSH client (ssh) was not found.\r\n"
                  "  Windows: Settings > System > Optional features > add \"OpenSSH Client\".\r\n"
                  "  Linux: install the openssh-client package."));
        setState(Closed);
        return;
    }
    QSettings().setValue(QStringLiteral("ssh/port/") + m_host->text().trimmed(), m_port->value());
    m_passwordSent = false;
    m_sawOutput = false;
    if (!startProgram(ssh, sshArguments()))
        return;
}

bool SshView::startProgram(const QString &program, const QStringList &args)
{
    m_started = true; // no automatic ssh on show
    m_passwordSent = false;
    m_sawOutput = false;
    TerminalEmulator *emu = m_term->emulator();
    emu->pushScreenToHistory(); // the last session stays readable above
    if (!m_pty->start(program, args, emu->columns(), emu->rows())) {
        notice(tr("Could not start: %1").arg(m_pty->errorString()));
        setState(Closed);
        return false;
    }
    setState(Connecting);
    emit sessionStarted();
    return true;
}

void SshView::disconnectFromHost()
{
    m_pty->terminate();
}

bool SshView::isConnected() const
{
    return m_pty->isRunning();
}

QString SshView::screenText() const
{
    TerminalEmulator *emu = m_term->emulator();
    QStringList lines;
    for (int i = 0; i < emu->totalLines(); ++i)
        lines << emu->lineText(i);
    while (!lines.isEmpty() && lines.last().isEmpty())
        lines.removeLast();
    return lines.join(u'\n');
}

void SshView::onOutput(const QByteArray &data)
{
    TerminalEmulator *emu = m_term->emulator();
    emu->feed(data);
    if (!m_sawOutput) {
        m_sawOutput = true;
        setState(Connected);
    }
    if (m_autoPass->isChecked() && !m_passwordSent && !m_password.isEmpty()) {
        const QString line = emu->lineText(emu->scrollbackLines() + emu->cursor().y()).left(emu->cursor().x() + 1);
        if (isPasswordPrompt(line)) {
            m_passwordSent = true; // once: a second prompt means the saved one is wrong
            m_pty->write(m_password.toUtf8() + '\r');
            emit passwordSent();
        }
    }
}

void SshView::onFinished(int code)
{
    notice(code == 0 ? tr("Session closed. Press Enter to connect again.")
                     : tr("Session ended (exit code %1). Press Enter to connect again.").arg(code));
    setState(Closed);
    emit sessionEnded(code);
}

void SshView::notice(const QString &text)
{
    TerminalEmulator *emu = m_term->emulator();
    const bool atLineStart = emu->cursor().x() == 0;
    emu->feed((atLineStart ? QByteArray() : QByteArray("\r\n")) + "\x1b[0;2m" + text.toUtf8() + "\x1b[0m\r\n");
}

void SshView::setState(int state)
{
    const ThemeTokens &t = Theme::tokens();
    const bool running = state == Connecting || state == Connected;
    m_dot->setColor(state == Connected ? t.good : state == Connecting ? t.warn : state == Closed ? t.bad : t.muted);
    m_state->setText(state == Connected    ? tr("Connected")
                     : state == Connecting ? tr("Connecting…")
                     : state == Closed     ? tr("Disconnected")
                                           : tr("Not connected"));
    m_connectBtn->setText(running ? tr("Disconnect") : tr("Connect"));
    m_connectBtn->setObjectName(running ? QString() : QStringLiteral("Primary"));
    m_connectBtn->setIcon(Icons::get(QStringLiteral("plug"), running ? t.text : t.primaryText));
    m_connectBtn->style()->unpolish(m_connectBtn);
    m_connectBtn->style()->polish(m_connectBtn);
    m_user->setEnabled(!running);
    m_host->setEnabled(!running);
    m_port->setEnabled(!running);
}
