#include "TerminalEmulator.h"

#include <algorithm>

namespace {
// DEC Special Graphics (ESC ( 0): line drawing used by some curses programs.
char32_t decGraphics(char32_t c)
{
    switch (c) {
    case U'`': return U'◆';
    case U'a': return U'▒';
    case U'f': return U'°';
    case U'g': return U'±';
    case U'j': return U'┘';
    case U'k': return U'┐';
    case U'l': return U'┌';
    case U'm': return U'└';
    case U'n': return U'┼';
    case U'o': return U'⎺';
    case U'p': return U'⎻';
    case U'q': return U'─';
    case U'r': return U'⎼';
    case U's': return U'⎽';
    case U't': return U'├';
    case U'u': return U'┤';
    case U'v': return U'┴';
    case U'w': return U'┬';
    case U'x': return U'│';
    case U'y': return U'≤';
    case U'z': return U'≥';
    case U'{': return U'π';
    case U'|': return U'≠';
    case U'}': return U'£';
    case U'~': return U'·';
    default: return c;
    }
}
} // namespace

TerminalEmulator::TerminalEmulator(int cols, int rows, QObject *parent)
    : QObject(parent)
    , m_cols(qMax(2, cols))
    , m_rows(qMax(1, rows))
{
    reset();
}

void TerminalEmulator::reset()
{
    m_attr = {};
    m_screen.clear();
    for (int r = 0; r < m_rows; ++r)
        m_screen << blankLine();
    m_savedMain.clear();
    m_alt = false;
    m_col = m_row = 0;
    m_wrapPending = false;
    m_top = 0;
    m_bottom = m_rows - 1;
    m_autowrap = true;
    m_insert = m_origin = false;
    m_cursorVisible = true;
    m_appCursor = m_bracketedPaste = false;
    m_g0Graphics = m_g1Graphics = m_useG1 = false;
    m_tabs = QList<bool>(m_cols, false);
    for (int i = 8; i < m_cols; i += 8)
        m_tabs[i] = true;
    m_saved = m_savedAltCursor = {};
    m_state = State::Ground;
}

void TerminalEmulator::clearScrollback()
{
    m_dropped += m_scrollback.size();
    m_scrollback.clear();
    emit changed();
}

void TerminalEmulator::pushScreenToHistory()
{
    if (m_alt)
        switchScreen(false, true);
    int last = -1;
    for (int r = 0; r < m_rows; ++r)
        if (!lineText(scrollbackLines() + r).isEmpty())
            last = r;
    for (int r = 0; r <= last; ++r)
        pushScrollback(m_screen.at(r));
    m_attr = {};
    for (Line &l : m_screen)
        l = Line(m_cols, Cell{});
    m_col = m_row = 0;
    m_top = 0;
    m_bottom = m_rows - 1;
    m_wrapPending = false;
    emit changed();
}

const TerminalEmulator::Line &TerminalEmulator::line(int index) const
{
    if (index < m_scrollback.size())
        return m_scrollback.at(index);
    return m_screen.at(qBound(0, index - int(m_scrollback.size()), m_rows - 1));
}

QString TerminalEmulator::lineText(int index) const
{
    const Line &l = line(index);
    QString s;
    for (const Cell &c : l)
        s += c.ch < 0x10000 ? QString(QChar(char16_t(c.ch))) : QString::fromUcs4(&c.ch, 1);
    while (s.endsWith(u' '))
        s.chop(1);
    return s;
}

QString TerminalEmulator::screenText() const
{
    QStringList lines;
    for (int r = 0; r < m_rows; ++r)
        lines << lineText(scrollbackLines() + r);
    while (!lines.isEmpty() && lines.last().isEmpty())
        lines.removeLast();
    return lines.join(u'\n');
}

TerminalEmulator::Cell TerminalEmulator::blank() const
{
    Cell c;
    c.attr.bg = m_attr.bg; // erase with the current background (BCE), like xterm
    c.attr.inverse = false;
    return c;
}

TerminalEmulator::Line TerminalEmulator::blankLine() const
{
    return Line(m_cols, blank());
}

void TerminalEmulator::pushScrollback(const Line &l)
{
    if (m_scrollbackLimit == 0)
        return;
    m_scrollback.append(l);
    while (m_scrollback.size() > m_scrollbackLimit) {
        m_scrollback.removeFirst();
        ++m_dropped;
    }
}

void TerminalEmulator::resize(int cols, int rows)
{
    cols = qMax(2, cols);
    rows = qMax(1, rows);
    if (cols == m_cols && rows == m_rows)
        return;
    const Cell b = Cell{};
    auto fit = [cols, b](Line &l) { l.resize(cols, b); };
    for (Line &l : m_screen)
        fit(l);
    for (Line &l : m_savedMain)
        fit(l);
    // Fewer rows: keep the cursor line on screen, the lines above it go to the scrollback.
    if (rows < m_rows) {
        const int drop = qMax(0, m_row - (rows - 1));
        for (int i = 0; i < drop; ++i) {
            if (!m_alt)
                pushScrollback(m_screen.first());
            m_screen.removeFirst();
        }
        m_row -= drop;
        while (m_screen.size() > rows)
            m_screen.removeLast();
    } else {
        // More rows: bring lines back from the scrollback (main screen), else add blank ones.
        int add = rows - m_rows;
        while (add > 0 && !m_alt && !m_scrollback.isEmpty()) {
            Line l = m_scrollback.takeLast();
            fit(l);
            m_screen.prepend(l);
            ++m_row;
            --add;
        }
        while (m_screen.size() < rows)
            m_screen.append(Line(cols, b));
    }
    while (m_savedMain.size() > rows)
        m_savedMain.removeFirst();
    while (!m_savedMain.isEmpty() && m_savedMain.size() < rows)
        m_savedMain.append(Line(cols, b));
    m_cols = cols;
    m_rows = rows;
    m_top = 0;
    m_bottom = rows - 1;
    m_tabs = QList<bool>(cols, false);
    for (int i = 8; i < cols; i += 8)
        m_tabs[i] = true;
    m_col = qBound(0, m_col, cols - 1);
    m_row = qBound(0, m_row, rows - 1);
    m_wrapPending = false;
    emit changed();
}

void TerminalEmulator::feed(const QByteArray &data)
{
    const QString text = m_decoder.decode(data); // keeps split UTF-8 sequences for the next call
    for (qsizetype i = 0; i < text.size(); ++i) {
        char32_t c = text.at(i).unicode();
        if (QChar::isHighSurrogate(c) && i + 1 < text.size() && text.at(i + 1).isLowSurrogate()) {
            c = QChar::surrogateToUcs4(text.at(i), text.at(i + 1));
            ++i;
        }
        process(c);
    }
    emit changed();
}

void TerminalEmulator::process(char32_t c)
{
    // C0 controls act in (almost) every state.
    if (c < 0x20 || c == 0x7f) {
        if (m_state == State::Osc || m_state == State::OscEscape) {
            if (c == 0x07) { // BEL ends an OSC
                oscDispatch();
                m_state = State::Ground;
                return;
            }
            if (c == 0x1b) {
                m_state = State::OscEscape;
                return;
            }
            return;
        }
        if (c == 0x1b) {
            m_state = State::Escape;
            m_escIntermediate = 0;
            return;
        }
        if (c == 0x18 || c == 0x1a) { // CAN / SUB abort a sequence
            m_state = State::Ground;
            return;
        }
        if (c != 0x7f)
            control(c);
        return;
    }

    switch (m_state) {
    case State::Ground:
        print(c);
        return;
    case State::Escape:
        if (c == U'[') {
            m_state = State::Csi;
            m_params.clear();
            m_paramStarted = false;
            m_intermediate.clear();
            m_private = 0;
        } else if (c == U']') {
            m_state = State::Osc;
            m_osc.clear();
        } else if (c == U'P' || c == U'X' || c == U'^' || c == U'_') {
            m_state = State::Osc; // DCS / SOS / PM / APC: swallowed like an OSC
            m_osc = QStringLiteral("ignore;");
        } else if (c >= 0x20 && c <= 0x2f) {
            m_escIntermediate = c;
            m_state = State::EscIntermediate;
        } else {
            m_state = State::Ground;
            escDispatch(c);
        }
        return;
    case State::EscIntermediate:
        m_state = State::Ground;
        if (m_escIntermediate == U'(' || m_escIntermediate == U')') {
            const bool graphics = c == U'0';
            (m_escIntermediate == U'(' ? m_g0Graphics : m_g1Graphics) = graphics;
        } else if (m_escIntermediate == U'#' && c == U'8') { // DECALN: fill with 'E'
            for (Line &l : m_screen)
                for (Cell &cell : l)
                    cell = Cell{U'E', {}};
        }
        return;
    case State::Csi:
        if (c >= U'0' && c <= U'9') {
            if (!m_paramStarted) {
                m_params << 0;
                m_paramStarted = true;
            }
            m_params.last() = qMin(m_params.last() * 10 + int(c - U'0'), 99999);
        } else if (c == U';' || c == U':') {
            if (!m_paramStarted)
                m_params << -1; // empty = default
            m_paramStarted = false;
        } else if (c >= U'<' && c <= U'?') {
            m_private = c;
        } else if (c >= 0x20 && c <= 0x2f) {
            m_intermediate += QChar(char16_t(c));
        } else if (c >= 0x40 && c <= 0x7e) {
            if (m_paramStarted == false && !m_params.isEmpty())
                m_params << -1;
            m_state = State::Ground;
            csiDispatch(c);
        } else {
            m_state = State::Ground;
        }
        return;
    case State::Osc:
        if (m_osc.size() < 4096)
            m_osc += c < 0x10000 ? QString(QChar(char16_t(c))) : QString::fromUcs4(&c, 1);
        return;
    case State::OscEscape:
        // ESC \ (ST) ends the OSC; anything else: treat as end too and reprocess.
        oscDispatch();
        m_state = State::Ground;
        if (c != U'\\') {
            m_state = State::Escape;
            process(c);
        }
        return;
    case State::Ignore:
        return;
    }
}

void TerminalEmulator::control(char32_t c)
{
    switch (c) {
    case 0x07:
        emit bell();
        break;
    case 0x08: // BS
        if (m_col > 0)
            --m_col;
        m_wrapPending = false;
        break;
    case 0x09: { // HT
        int col = m_col + 1;
        while (col < m_cols - 1 && !m_tabs.value(col))
            ++col;
        m_col = qMin(col, m_cols - 1);
        m_wrapPending = false;
        break;
    }
    case 0x0a: case 0x0b: case 0x0c: // LF VT FF
        index();
        break;
    case 0x0d:
        m_col = 0;
        m_wrapPending = false;
        break;
    case 0x0e: // SO
        m_useG1 = true;
        break;
    case 0x0f: // SI
        m_useG1 = false;
        break;
    default:
        break;
    }
}

void TerminalEmulator::print(char32_t c)
{
    if (m_useG1 ? m_g1Graphics : m_g0Graphics)
        c = decGraphics(c);
    if (m_wrapPending && m_autowrap) {
        m_col = 0;
        index();
    }
    m_wrapPending = false;
    Line &l = m_screen[m_row];
    if (m_insert) {
        l.insert(m_col, Cell{});
        l.removeLast();
    }
    l[m_col] = Cell{c, m_attr};
    m_lastPrinted = c;
    if (m_col == m_cols - 1)
        m_wrapPending = true;
    else
        ++m_col;
}

void TerminalEmulator::index()
{
    if (m_row == m_bottom)
        scrollUp(1, m_top, m_bottom);
    else if (m_row < m_rows - 1)
        ++m_row;
}

void TerminalEmulator::reverseIndex()
{
    if (m_row == m_top)
        scrollDown(1, m_top, m_bottom);
    else if (m_row > 0)
        --m_row;
}

void TerminalEmulator::scrollUp(int n, int top, int bottom)
{
    n = qBound(0, n, bottom - top + 1);
    for (int i = 0; i < n; ++i) {
        Line gone = m_screen.takeAt(top);
        if (top == 0 && !m_alt)
            pushScrollback(gone);
        m_screen.insert(bottom, blankLine());
    }
}

void TerminalEmulator::scrollDown(int n, int top, int bottom)
{
    n = qBound(0, n, bottom - top + 1);
    for (int i = 0; i < n; ++i) {
        m_screen.removeAt(bottom);
        m_screen.insert(top, blankLine());
    }
}

void TerminalEmulator::eraseCells(int row, int from, int to)
{
    if (row < 0 || row >= m_rows)
        return;
    Line &l = m_screen[row];
    const Cell b = blank();
    for (int c = qMax(0, from); c <= qMin(to, m_cols - 1); ++c)
        l[c] = b;
}

void TerminalEmulator::setCursor(int col, int row)
{
    const int top = m_origin ? m_top : 0;
    const int bottom = m_origin ? m_bottom : m_rows - 1;
    m_col = qBound(0, col, m_cols - 1);
    m_row = qBound(top, row + top, bottom);
    m_wrapPending = false;
}

int TerminalEmulator::param(int i, int def) const
{
    if (i >= m_params.size() || m_params.at(i) < 0)
        return def;
    return m_params.at(i);
}

void TerminalEmulator::escDispatch(char32_t c)
{
    switch (c) {
    case U'7':
        m_saved = {m_col, m_row, m_attr, m_origin, m_g0Graphics};
        break;
    case U'8':
        m_col = qMin(m_saved.col, m_cols - 1);
        m_row = qMin(m_saved.row, m_rows - 1);
        m_attr = m_saved.attr;
        m_origin = m_saved.origin;
        m_g0Graphics = m_saved.g0Graphics;
        m_wrapPending = false;
        break;
    case U'D':
        index();
        break;
    case U'E':
        m_col = 0;
        index();
        break;
    case U'M':
        reverseIndex();
        break;
    case U'H':
        if (m_col < m_cols)
            m_tabs[m_col] = true;
        break;
    case U'c':
        reset();
        m_scrollback.clear();
        break;
    default: // ESC = / ESC > (keypad modes) and the rest: nothing to draw
        break;
    }
}

void TerminalEmulator::csiDispatch(char32_t f)
{
    const int n1 = qMax(1, param(0, 1));
    if (!m_intermediate.isEmpty()) // DECSCUSR (cursor style) and friends: ignored
        return;
    if (m_private == U'>' || m_private == U'=') {
        if (f == U'c')
            emit reply(QByteArrayLiteral("\x1b[>0;10;0c"));
        return;
    }
    if (m_private == U'?') {
        if (f == U'h' || f == U'l')
            setMode(f == U'h');
        return;
    }
    switch (f) {
    case U'@': { // ICH
        Line &l = m_screen[m_row];
        for (int i = 0; i < n1 && m_col < m_cols; ++i) {
            l.insert(m_col, blank());
            l.removeLast();
        }
        m_wrapPending = false;
        break;
    }
    case U'A': m_row = qMax(m_row >= m_top ? m_top : 0, m_row - n1); m_wrapPending = false; break;
    case U'B': m_row = qMin(m_row <= m_bottom ? m_bottom : m_rows - 1, m_row + n1); m_wrapPending = false; break;
    case U'C': case U'a': m_col = qMin(m_cols - 1, m_col + n1); m_wrapPending = false; break;
    case U'D': m_col = qMax(0, m_col - n1); m_wrapPending = false; break;
    case U'E': m_col = 0; m_row = qMin(m_rows - 1, m_row + n1); m_wrapPending = false; break;
    case U'F': m_col = 0; m_row = qMax(0, m_row - n1); m_wrapPending = false; break;
    case U'G': case U'`': m_col = qBound(0, n1 - 1, m_cols - 1); m_wrapPending = false; break;
    case U'H': case U'f': setCursor(param(1, 1) - 1, param(0, 1) - 1); break;
    case U'I':
        for (int i = 0; i < n1; ++i)
            control(0x09);
        break;
    case U'J': {
        const int mode = param(0, 0);
        if (mode == 0) {
            eraseCells(m_row, m_col, m_cols - 1);
            for (int r = m_row + 1; r < m_rows; ++r)
                eraseCells(r, 0, m_cols - 1);
        } else if (mode == 1) {
            for (int r = 0; r < m_row; ++r)
                eraseCells(r, 0, m_cols - 1);
            eraseCells(m_row, 0, m_col);
        } else if (mode == 2) {
            for (int r = 0; r < m_rows; ++r)
                eraseCells(r, 0, m_cols - 1);
        } else if (mode == 3) {
            m_dropped += m_scrollback.size();
            m_scrollback.clear();
        }
        m_wrapPending = false;
        break;
    }
    case U'K': {
        const int mode = param(0, 0);
        if (mode == 0)
            eraseCells(m_row, m_col, m_cols - 1);
        else if (mode == 1)
            eraseCells(m_row, 0, m_col);
        else
            eraseCells(m_row, 0, m_cols - 1);
        m_wrapPending = false;
        break;
    }
    case U'L':
        if (m_row >= m_top && m_row <= m_bottom)
            scrollDown(n1, m_row, m_bottom);
        m_col = 0;
        m_wrapPending = false;
        break;
    case U'M':
        if (m_row >= m_top && m_row <= m_bottom)
            for (int i = 0; i < qMin(n1, m_bottom - m_row + 1); ++i) {
                m_screen.removeAt(m_row);
                m_screen.insert(m_bottom, blankLine());
            }
        m_col = 0;
        m_wrapPending = false;
        break;
    case U'P': { // DCH
        Line &l = m_screen[m_row];
        for (int i = 0; i < n1 && m_col < l.size(); ++i) {
            l.removeAt(m_col);
            l.append(blank());
        }
        m_wrapPending = false;
        break;
    }
    case U'S': scrollUp(n1, m_top, m_bottom); break;
    case U'T': scrollDown(n1, m_top, m_bottom); break;
    case U'X': eraseCells(m_row, m_col, m_col + n1 - 1); m_wrapPending = false; break;
    case U'Z': // CBT: back tab
        for (int i = 0; i < n1; ++i) {
            int col = m_col - 1;
            while (col > 0 && !m_tabs.value(col))
                --col;
            m_col = qMax(0, col);
        }
        break;
    case U'b': // REP
        for (int i = 0; i < qMin(n1, 4096); ++i)
            print(m_lastPrinted);
        break;
    case U'c':
        emit reply(QByteArrayLiteral("\x1b[?62;22c")); // VT220 with ANSI colour
        break;
    case U'd': m_row = qBound(0, n1 - 1, m_rows - 1); m_wrapPending = false; break;
    case U'e': m_row = qMin(m_rows - 1, m_row + n1); m_wrapPending = false; break;
    case U'g':
        if (param(0, 0) == 3)
            m_tabs.fill(false);
        else if (m_col < m_tabs.size())
            m_tabs[m_col] = false;
        break;
    case U'h': case U'l':
        if (param(0, 0) == 4)
            m_insert = f == U'h';
        break;
    case U'm':
        sgr();
        break;
    case U'n':
        if (param(0, 0) == 5)
            emit reply(QByteArrayLiteral("\x1b[0n"));
        else if (param(0, 0) == 6)
            emit reply(QStringLiteral("\x1b[%1;%2R").arg(m_row + 1 - (m_origin ? m_top : 0)).arg(m_col + 1).toLatin1());
        break;
    case U'r': {
        const int top = param(0, 1) - 1;
        const int bottom = param(1, m_rows) - 1;
        if (top < bottom && bottom < m_rows && top >= 0) {
            m_top = top;
            m_bottom = bottom;
            setCursor(0, 0);
        }
        break;
    }
    case U's':
        m_saved = {m_col, m_row, m_attr, m_origin, m_g0Graphics};
        break;
    case U'u':
        m_col = qMin(m_saved.col, m_cols - 1);
        m_row = qMin(m_saved.row, m_rows - 1);
        m_attr = m_saved.attr;
        m_wrapPending = false;
        break;
    default: // t (window ops), q, ...: nothing to do
        break;
    }
}

void TerminalEmulator::setMode(bool on)
{
    for (int i = 0; i < qMax<qsizetype>(1, m_params.size()); ++i) {
        switch (param(i, 0)) {
        case 1: m_appCursor = on; break;
        case 6: m_origin = on; setCursor(0, 0); break;
        case 7: m_autowrap = on; break;
        case 25: m_cursorVisible = on; break;
        case 47: case 1047: switchScreen(on, false); break;
        case 1048:
            if (on)
                m_savedAltCursor = {m_col, m_row, m_attr, m_origin, m_g0Graphics};
            else {
                m_col = qMin(m_savedAltCursor.col, m_cols - 1);
                m_row = qMin(m_savedAltCursor.row, m_rows - 1);
                m_attr = m_savedAltCursor.attr;
            }
            break;
        case 1049: switchScreen(on, true); break;
        case 2004: m_bracketedPaste = on; break;
        default: break; // mouse reporting, focus events, ...: not supported
        }
    }
}

void TerminalEmulator::switchScreen(bool alt, bool saveCursor)
{
    if (alt == m_alt)
        return;
    if (alt) {
        if (saveCursor)
            m_savedAltCursor = {m_col, m_row, m_attr, m_origin, m_g0Graphics};
        m_savedMain = m_screen;
        m_screen.clear();
        for (int r = 0; r < m_rows; ++r)
            m_screen << Line(m_cols, Cell{});
        m_alt = true;
    } else {
        m_screen = m_savedMain;
        m_savedMain.clear();
        while (m_screen.size() < m_rows)
            m_screen << Line(m_cols, Cell{});
        m_alt = false;
        if (saveCursor) {
            m_col = qMin(m_savedAltCursor.col, m_cols - 1);
            m_row = qMin(m_savedAltCursor.row, m_rows - 1);
            m_attr = m_savedAltCursor.attr;
        }
    }
    m_top = 0;
    m_bottom = m_rows - 1;
    m_wrapPending = false;
}

void TerminalEmulator::sgr()
{
    if (m_params.isEmpty()) {
        m_attr = {};
        return;
    }
    for (int i = 0; i < m_params.size(); ++i) {
        const int p = param(i, 0);
        auto extended = [&](quint32 &target) {
            const int kind = param(i + 1, -1);
            if (kind == 5) {
                target = quint32(qBound(0, param(i + 2, 0), 255));
                i += 2;
            } else if (kind == 2) {
                const int r = qBound(0, param(i + 2, 0), 255), g = qBound(0, param(i + 3, 0), 255),
                          b = qBound(0, param(i + 4, 0), 255);
                target = TrueColor | quint32((r << 16) | (g << 8) | b);
                i += 4;
            }
        };
        switch (p) {
        case 0: m_attr = {}; break;
        case 1: m_attr.bold = true; break;
        case 2: m_attr.dim = true; break;
        case 3: m_attr.italic = true; break;
        case 4: m_attr.underline = true; break;
        case 7: m_attr.inverse = true; break;
        case 21: case 22: m_attr.bold = m_attr.dim = false; break;
        case 23: m_attr.italic = false; break;
        case 24: m_attr.underline = false; break;
        case 27: m_attr.inverse = false; break;
        case 38: extended(m_attr.fg); break;
        case 39: m_attr.fg = Default; break;
        case 48: extended(m_attr.bg); break;
        case 49: m_attr.bg = Default; break;
        default:
            if (p >= 30 && p <= 37)
                m_attr.fg = quint32(p - 30);
            else if (p >= 40 && p <= 47)
                m_attr.bg = quint32(p - 40);
            else if (p >= 90 && p <= 97)
                m_attr.fg = quint32(p - 90 + 8);
            else if (p >= 100 && p <= 107)
                m_attr.bg = quint32(p - 100 + 8);
            break;
        }
    }
}

void TerminalEmulator::oscDispatch()
{
    const qsizetype semi = m_osc.indexOf(u';');
    const QString code = semi < 0 ? m_osc : m_osc.left(semi);
    if ((code == QLatin1String("0") || code == QLatin1String("2")) && semi >= 0) {
        m_title = m_osc.mid(semi + 1);
        emit titleChanged(m_title);
    }
    m_osc.clear();
}
