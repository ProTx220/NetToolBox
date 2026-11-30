#include "TerminalWidget.h"

#include <QApplication>
#include <QClipboard>
#include <QContextMenuEvent>
#include <QFontDatabase>
#include <QKeyEvent>
#include <QMenu>
#include <QPainter>
#include <QScrollBar>
#include <QTimer>

namespace {
bool isDarkPalette(const QPalette &p)
{
    return p.color(QPalette::Base).lightness() < 128;
}

QFont defaultFont()
{
    QFont f = QFontDatabase::systemFont(QFontDatabase::FixedFont);
    for (const char *family : {"Cascadia Mono", "Consolas", "DejaVu Sans Mono", "Ubuntu Mono", "Liberation Mono",
                               "Noto Sans Mono", "Menlo"}) {
        if (QFontDatabase::hasFamily(QLatin1String(family))) {
            f = QFont(QLatin1String(family));
            break;
        }
    }
    f.setStyleHint(QFont::Monospace);
    f.setFixedPitch(true);
    f.setPointSizeF(10.5);
    f.setKerning(false);
    return f;
}

bool isWordChar(char32_t c)
{
    return QChar::isLetterOrNumber(c) || c == U'_' || c == U'-' || c == U'.' || c == U'/' || c == U'~'
           || c == U':' || c == U'@';
}
} // namespace

TerminalWidget::TerminalWidget(QWidget *parent)
    : QAbstractScrollArea(parent)
    , m_emu(new TerminalEmulator(80, 24, this))
{
    setFocusPolicy(Qt::StrongFocus);
    setAttribute(Qt::WA_InputMethodEnabled, true);
    setFrameShape(QFrame::NoFrame);
    setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    setVerticalScrollBarPolicy(Qt::ScrollBarAsNeeded);
    viewport()->setCursor(Qt::IBeamCursor);
    viewport()->setAutoFillBackground(false);
    m_font = defaultFont();
    updateMetrics();

    m_blink = new QTimer(this);
    m_blink->setInterval(530);
    connect(m_blink, &QTimer::timeout, this, [this] {
        m_cursorOn = !m_cursorOn;
        viewport()->update();
    });
    connect(m_emu, &TerminalEmulator::changed, this, &TerminalWidget::onChanged);
    connect(m_emu, &TerminalEmulator::reply, this, &TerminalWidget::sendData);
    connect(verticalScrollBar(), &QScrollBar::valueChanged, this, [this](int v) {
        m_follow = v >= verticalScrollBar()->maximum();
        viewport()->update();
    });
}

void TerminalWidget::setTerminalFont(const QFont &font)
{
    m_font = font;
    m_font.setFixedPitch(true);
    m_font.setKerning(false);
    updateMetrics();
    QResizeEvent ev(size(), size());
    resizeEvent(&ev);
    viewport()->update();
}

void TerminalWidget::zoom(int steps)
{
    QFont f = m_font;
    f.setPointSizeF(qBound(6.0, f.pointSizeF() + steps, 32.0));
    setTerminalFont(f);
}

void TerminalWidget::updateMetrics()
{
    const QFontMetrics fm(m_font);
    m_cellW = qMax(1, fm.horizontalAdvance(QLatin1Char('M')));
    m_cellH = qMax(1, fm.height());
    m_ascent = fm.ascent();
    verticalScrollBar()->setSingleStep(1);
}

void TerminalWidget::resizeEvent(QResizeEvent *e)
{
    QAbstractScrollArea::resizeEvent(e);
    const int cols = qMax(2, (viewport()->width() - 8) / m_cellW);
    const int rows = qMax(1, (viewport()->height() - 4) / m_cellH);
    if (cols != m_emu->columns() || rows != m_emu->rows()) {
        m_emu->resize(cols, rows);
        emit sizeChanged(cols, rows);
    }
    updateScrollBar();
}

void TerminalWidget::updateScrollBar()
{
    QScrollBar *sb = verticalScrollBar();
    const QSignalBlocker b(sb);
    sb->setRange(0, m_emu->scrollbackLines());
    sb->setPageStep(m_emu->rows());
    if (m_follow)
        sb->setValue(sb->maximum());
}

int TerminalWidget::topLine() const
{
    return m_follow ? m_emu->scrollbackLines() : qMin(verticalScrollBar()->value(), m_emu->scrollbackLines());
}

void TerminalWidget::onChanged()
{
    m_cursorOn = true;
    if (hasFocus())
        m_blink->start();
    updateScrollBar();
    viewport()->update();
}

QColor TerminalWidget::paletteColor(int index, bool dark)
{
    // 0..15: tuned like Windows Terminal "Campbell" (dark) / "One Half Light" (light).
    static const QRgb darkBase[16] = {0x0c0c0c, 0xc50f1f, 0x13a10e, 0xc19c00, 0x3b78ff, 0x881798, 0x3a96dd, 0xcccccc,
                                      0x767676, 0xe74856, 0x16c60c, 0xf9f1a5, 0x6aa0ff, 0xb4009e, 0x61d6d6, 0xf2f2f2};
    static const QRgb lightBase[16] = {0x383a42, 0xe45649, 0x50a14f, 0xc18301, 0x0184bc, 0xa626a4, 0x0997b3, 0xa0a1a7,
                                       0x4f525e, 0xe06c75, 0x3d9a3c, 0xb88a00, 0x2f6fd8, 0xc678dd, 0x0c96a8, 0xffffff};
    if (index < 16)
        return QColor::fromRgb(dark ? darkBase[index] : lightBase[index]);
    if (index < 232) {
        const int i = index - 16;
        auto level = [](int v) { return v == 0 ? 0 : 55 + v * 40; };
        return QColor(level(i / 36), level((i / 6) % 6), level(i % 6));
    }
    const int g = 8 + (index - 232) * 10;
    return QColor(g, g, g);
}

QColor TerminalWidget::color(quint32 c, bool fg, const TerminalEmulator::Attr &a) const
{
    const bool dark = isDarkPalette(palette());
    if (c == TerminalEmulator::Default)
        return fg ? palette().color(QPalette::Text) : palette().color(QPalette::Base);
    if (c & TerminalEmulator::TrueColor)
        return QColor::fromRgb(c & 0xFFFFFF);
    int idx = int(c);
    if (fg && a.bold && idx < 8)
        idx += 8; // bold = bright, as most terminals do
    return paletteColor(idx, dark);
}

void TerminalWidget::paintEvent(QPaintEvent *)
{
    QPainter p(viewport());
    const QColor baseBg = palette().color(QPalette::Base);
    p.fillRect(viewport()->rect(), baseBg);
    const int x0 = 4, y0 = 2;
    const int top = topLine();
    const int rows = m_emu->rows();
    const int cols = m_emu->columns();
    const qint64 dropped = m_emu->droppedLines();
    QFont bold = m_font;
    bold.setBold(true);
    QFont italic = m_font;
    italic.setItalic(true);
    const QColor selBg = palette().color(QPalette::Highlight);
    const QColor selFg = palette().color(QPalette::HighlightedText);

    for (int r = 0; r < rows; ++r) {
        const int index = top + r;
        if (index >= m_emu->totalLines())
            break;
        const TerminalEmulator::Line &line = m_emu->line(index);
        const int y = y0 + r * m_cellH;
        const qint64 abs = dropped + index;
        for (int c = 0; c < cols && c < line.size(); ++c) {
            const TerminalEmulator::Cell &cell = line.at(c);
            const auto &a = cell.attr;
            QColor fg = color(a.fg, true, a);
            QColor bg = color(a.bg, false, a);
            if (a.inverse)
                std::swap(fg, bg);
            if (a.dim)
                fg.setAlphaF(0.6f);
            if (isSelected(abs, c)) {
                bg = selBg;
                fg = selFg;
            }
            const QRect rect(x0 + c * m_cellW, y, m_cellW, m_cellH);
            if (bg != baseBg)
                p.fillRect(rect, bg);
            if (cell.ch != U' ' && cell.ch != 0) {
                p.setFont(a.bold ? bold : a.italic ? italic : m_font);
                p.setPen(fg);
                const QString s = cell.ch < 0x10000 ? QString(QChar(char16_t(cell.ch))) : QString::fromUcs4(&cell.ch, 1);
                // Box drawing / blocks fill the whole cell so lines join up.
                if (cell.ch >= 0x2500 && cell.ch <= 0x259F)
                    p.drawText(rect, Qt::AlignCenter, s);
                else
                    p.drawText(QPoint(rect.x(), y + m_ascent), s);
            }
            if (a.underline) {
                p.setPen(fg);
                p.drawLine(rect.left(), y + m_ascent + 2, rect.right(), y + m_ascent + 2);
            }
        }
    }

    // Cursor (only when the bottom of the buffer is on screen).
    const QPoint cur = m_emu->cursor();
    const int curRow = m_emu->scrollbackLines() + cur.y() - top;
    if (m_emu->cursorVisible() && curRow >= 0 && curRow < rows) {
        const QRect rect(x0 + cur.x() * m_cellW, y0 + curRow * m_cellH, m_cellW, m_cellH);
        const QColor cc = palette().color(QPalette::Text);
        if (hasFocus()) {
            if (m_cursorOn) {
                p.fillRect(rect, cc);
                const TerminalEmulator::Cell &cell = m_emu->screenLine(cur.y()).value(cur.x());
                if (cell.ch != U' ') {
                    p.setPen(baseBg);
                    p.setFont(cell.attr.bold ? bold : m_font);
                    p.drawText(QPoint(rect.x(), rect.y() + m_ascent),
                               cell.ch < 0x10000 ? QString(QChar(char16_t(cell.ch))) : QString::fromUcs4(&cell.ch, 1));
                }
            }
        } else {
            p.setPen(cc);
            p.drawRect(rect.adjusted(0, 0, -1, -1));
        }
    }
}

// --- Keyboard -------------------------------------------------------------------------------

QByteArray TerminalWidget::keyBytes(int key, Qt::KeyboardModifiers mods, const QString &text, bool appCursor)
{
    const bool ctrl = mods & Qt::ControlModifier;
    const bool alt = mods & Qt::AltModifier;
    const bool shift = mods & Qt::ShiftModifier;
    const int mod = 1 + (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0); // xterm modifier code
    auto csi = [&](const char *plain, char final) -> QByteArray {
        if (mod > 1)
            return QByteArray("\x1b[1;") + QByteArray::number(mod) + final;
        return QByteArray(plain);
    };
    auto tilde = [&](int code) -> QByteArray {
        QByteArray b = "\x1b[" + QByteArray::number(code);
        if (mod > 1)
            b += ';' + QByteArray::number(mod);
        return b + '~';
    };
    switch (key) {
    case Qt::Key_Return: case Qt::Key_Enter: return alt ? QByteArray("\x1b\r") : QByteArray("\r");
    case Qt::Key_Backspace: return ctrl ? QByteArray("\x08") : alt ? QByteArray("\x1b\x7f") : QByteArray("\x7f");
    case Qt::Key_Tab: return shift ? QByteArray("\x1b[Z") : QByteArray("\t");
    case Qt::Key_Backtab: return QByteArray("\x1b[Z");
    case Qt::Key_Escape: return QByteArray("\x1b");
    case Qt::Key_Up: return csi(appCursor ? "\x1bOA" : "\x1b[A", 'A');
    case Qt::Key_Down: return csi(appCursor ? "\x1bOB" : "\x1b[B", 'B');
    case Qt::Key_Right: return csi(appCursor ? "\x1bOC" : "\x1b[C", 'C');
    case Qt::Key_Left: return csi(appCursor ? "\x1bOD" : "\x1b[D", 'D');
    case Qt::Key_Home: return csi(appCursor ? "\x1bOH" : "\x1b[H", 'H');
    case Qt::Key_End: return csi(appCursor ? "\x1bOF" : "\x1b[F", 'F');
    case Qt::Key_Insert: return tilde(2);
    case Qt::Key_Delete: return tilde(3);
    case Qt::Key_PageUp: return tilde(5);
    case Qt::Key_PageDown: return tilde(6);
    case Qt::Key_F1: return csi("\x1bOP", 'P');
    case Qt::Key_F2: return csi("\x1bOQ", 'Q');
    case Qt::Key_F3: return csi("\x1bOR", 'R');
    case Qt::Key_F4: return csi("\x1bOS", 'S');
    case Qt::Key_F5: return tilde(15);
    case Qt::Key_F6: return tilde(17);
    case Qt::Key_F7: return tilde(18);
    case Qt::Key_F8: return tilde(19);
    case Qt::Key_F9: return tilde(20);
    case Qt::Key_F10: return tilde(21);
    case Qt::Key_F11: return tilde(23);
    case Qt::Key_F12: return tilde(24);
    default: break;
    }
    if (ctrl && !alt) {
        if (key >= Qt::Key_A && key <= Qt::Key_Z)
            return QByteArray(1, char(key - Qt::Key_A + 1));
        switch (key) {
        case Qt::Key_Space: case Qt::Key_At: case Qt::Key_2: return QByteArray(1, '\0');
        case Qt::Key_BracketLeft: case Qt::Key_3: return QByteArray("\x1b");
        case Qt::Key_Backslash: case Qt::Key_4: return QByteArray("\x1c");
        case Qt::Key_BracketRight: case Qt::Key_5: return QByteArray("\x1d");
        case Qt::Key_AsciiCircum: case Qt::Key_6: return QByteArray("\x1e");
        case Qt::Key_Underscore: case Qt::Key_Minus: case Qt::Key_7: return QByteArray("\x1f");
        case Qt::Key_Question: case Qt::Key_8: return QByteArray("\x7f");
        default: break;
        }
    }
    if (text.isEmpty())
        return {};
    QByteArray bytes = text.toUtf8();
    if (alt && !ctrl)
        bytes.prepend('\x1b'); // Meta = ESC prefix
    return bytes;
}

bool TerminalWidget::event(QEvent *e)
{
    // Shortcuts must not steal Ctrl+letters from the shell (Ctrl+W, Ctrl+K, ...).
    if (e->type() == QEvent::ShortcutOverride) {
        auto *k = static_cast<QKeyEvent *>(e);
        const bool ownCopyPaste = (k->modifiers() == (Qt::ControlModifier | Qt::ShiftModifier)
                                   && (k->key() == Qt::Key_C || k->key() == Qt::Key_V))
                                  || (k->modifiers() == Qt::ShiftModifier && k->key() == Qt::Key_Insert);
        if (ownCopyPaste || (k->modifiers() & (Qt::ControlModifier | Qt::AltModifier)) || k->key() == Qt::Key_Tab
            || k->key() == Qt::Key_Escape || (k->key() >= Qt::Key_F1 && k->key() <= Qt::Key_F12)) {
            e->accept();
            return true;
        }
    }
    return QAbstractScrollArea::event(e);
}

void TerminalWidget::keyPressEvent(QKeyEvent *e)
{
    const auto mods = e->modifiers() & ~Qt::KeypadModifier;
    if (mods == (Qt::ControlModifier | Qt::ShiftModifier) && e->key() == Qt::Key_C) {
        copy();
        return;
    }
    if ((mods == (Qt::ControlModifier | Qt::ShiftModifier) && e->key() == Qt::Key_V)
        || (mods == Qt::ShiftModifier && e->key() == Qt::Key_Insert)) {
        paste();
        return;
    }
    if (mods == Qt::ShiftModifier && (e->key() == Qt::Key_PageUp || e->key() == Qt::Key_PageDown)) {
        QScrollBar *sb = verticalScrollBar();
        sb->setValue(sb->value() + (e->key() == Qt::Key_PageUp ? -1 : 1) * m_emu->rows());
        return;
    }
    const QByteArray bytes = keyBytes(e->key(), mods, e->text(), m_emu->applicationCursorKeys());
    if (bytes.isEmpty()) {
        QAbstractScrollArea::keyPressEvent(e);
        return;
    }
    clearSelection();
    m_follow = true;
    updateScrollBar();
    emit sendData(bytes);
}

// --- Selection / clipboard ------------------------------------------------------------------

TerminalWidget::Pos TerminalWidget::posAt(const QPoint &pt) const
{
    const int row = qBound(0, (pt.y() - 2) / m_cellH, m_emu->rows() - 1);
    const int col = qBound(0, (pt.x() - 4 + m_cellW / 2) / m_cellW, m_emu->columns());
    return {m_emu->droppedLines() + topLine() + row, col};
}

bool TerminalWidget::isSelected(qint64 absLine, int col) const
{
    if (m_selStart == m_selEnd)
        return false;
    const Pos a = qMin(m_selStart, m_selEnd), b = qMax(m_selStart, m_selEnd);
    const Pos p{absLine, col};
    return !(p < a) && p < b;
}

QString TerminalWidget::selectedText() const
{
    if (!hasSelection())
        return {};
    const Pos a = qMin(m_selStart, m_selEnd), b = qMax(m_selStart, m_selEnd);
    QStringList lines;
    for (qint64 abs = a.line; abs <= b.line; ++abs) {
        const qint64 index = abs - m_emu->droppedLines();
        if (index < 0 || index >= m_emu->totalLines())
            continue;
        const TerminalEmulator::Line &l = m_emu->line(int(index));
        const int from = abs == a.line ? a.col : 0;
        const int to = abs == b.line ? b.col : int(l.size());
        QString s;
        for (int c = from; c < to && c < l.size(); ++c) {
            const char32_t ch = l.at(c).ch;
            s += ch < 0x10000 ? QString(QChar(char16_t(ch))) : QString::fromUcs4(&ch, 1);
        }
        if (abs != b.line || to >= l.size())
            while (s.endsWith(u' '))
                s.chop(1);
        lines << s;
    }
    return lines.join(u'\n');
}

void TerminalWidget::selectAll()
{
    m_selStart = {m_emu->droppedLines(), 0};
    m_selEnd = {m_emu->droppedLines() + m_emu->totalLines() - 1, m_emu->columns()};
    viewport()->update();
}

void TerminalWidget::clearSelection()
{
    if (!hasSelection())
        return;
    m_selStart = m_selEnd = {};
    viewport()->update();
}

void TerminalWidget::copy()
{
    if (hasSelection())
        QApplication::clipboard()->setText(selectedText());
}

void TerminalWidget::paste()
{
    pasteText(QApplication::clipboard()->text());
}

void TerminalWidget::pasteText(const QString &text)
{
    if (text.isEmpty())
        return;
    QString t = text;
    t.replace(QLatin1String("\r\n"), QLatin1String("\r"));
    t.replace(u'\n', u'\r');
    QByteArray bytes = t.toUtf8();
    if (m_emu->bracketedPaste())
        bytes = "\x1b[200~" + bytes + "\x1b[201~";
    m_follow = true;
    emit sendData(bytes);
}

void TerminalWidget::mousePressEvent(QMouseEvent *e)
{
    setFocus();
    if (e->button() == Qt::LeftButton) {
        m_selStart = m_selEnd = posAt(e->position().toPoint());
        m_selecting = true;
        viewport()->update();
    } else if (e->button() == Qt::MiddleButton) {
        paste();
    }
}

void TerminalWidget::mouseMoveEvent(QMouseEvent *e)
{
    if (!m_selecting)
        return;
    m_selEnd = posAt(e->position().toPoint());
    // Drag past the edges scrolls the history.
    if (e->position().y() < 0)
        verticalScrollBar()->setValue(verticalScrollBar()->value() - 1);
    else if (e->position().y() > viewport()->height())
        verticalScrollBar()->setValue(verticalScrollBar()->value() + 1);
    viewport()->update();
}

void TerminalWidget::mouseReleaseEvent(QMouseEvent *)
{
    m_selecting = false;
}

void TerminalWidget::mouseDoubleClickEvent(QMouseEvent *e)
{
    const Pos p = posAt(e->position().toPoint());
    const qint64 index = p.line - m_emu->droppedLines();
    if (index < 0 || index >= m_emu->totalLines())
        return;
    const TerminalEmulator::Line &l = m_emu->line(int(index));
    int col = qMin(p.col, int(l.size()) - 1);
    if (col < 0 || !isWordChar(l.at(col).ch))
        return;
    int from = col, to = col;
    while (from > 0 && isWordChar(l.at(from - 1).ch))
        --from;
    while (to + 1 < l.size() && isWordChar(l.at(to + 1).ch))
        ++to;
    m_selStart = {p.line, from};
    m_selEnd = {p.line, to + 1};
    m_selecting = false;
    viewport()->update();
}

void TerminalWidget::wheelEvent(QWheelEvent *e)
{
    if (e->modifiers() & Qt::ControlModifier) {
        zoom(e->angleDelta().y() > 0 ? 1 : -1);
        return;
    }
    const int lines = -e->angleDelta().y() / 40;
    verticalScrollBar()->setValue(verticalScrollBar()->value() + lines);
}

void TerminalWidget::focusInEvent(QFocusEvent *e)
{
    QAbstractScrollArea::focusInEvent(e);
    m_cursorOn = true;
    m_blink->start();
    viewport()->update();
}

void TerminalWidget::focusOutEvent(QFocusEvent *e)
{
    QAbstractScrollArea::focusOutEvent(e);
    m_blink->stop();
    viewport()->update();
}

void TerminalWidget::contextMenuEvent(QContextMenuEvent *e)
{
    QMenu menu(this);
    QAction *copyAct = menu.addAction(tr("Copy"), QKeySequence(QStringLiteral("Ctrl+Shift+C")), this, &TerminalWidget::copy);
    copyAct->setEnabled(hasSelection());
    menu.addAction(tr("Paste"), QKeySequence(QStringLiteral("Ctrl+Shift+V")), this, &TerminalWidget::paste)
        ->setEnabled(!QApplication::clipboard()->text().isEmpty());
    menu.addAction(tr("Select all"), this, &TerminalWidget::selectAll);
    menu.addSeparator();
    menu.addAction(tr("Larger text (Ctrl+wheel)"), this, [this] { zoom(1); });
    menu.addAction(tr("Smaller text"), this, [this] { zoom(-1); });
    menu.addSeparator();
    menu.addAction(tr("Clear scrollback"), this, [this] {
        clearSelection();
        m_emu->clearScrollback();
    });
    menu.exec(e->globalPos());
}
