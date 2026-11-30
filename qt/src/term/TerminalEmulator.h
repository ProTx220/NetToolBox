#pragma once

#include <QByteArray>
#include <QList>
#include <QObject>
#include <QPoint>
#include <QString>
#include <QStringDecoder>

// Screen model of a VT100 / xterm terminal: feed it the bytes a program writes, read back
// the cells. Covers what shells and the usual full-screen tools (top, vi, nano, htop, less)
// use: cursor movement, erase, insert / delete, scroll regions, 16 / 256 / true colours,
// the alternate screen, DEC line drawing, title (OSC 0/2) and status reports.
class TerminalEmulator : public QObject
{
    Q_OBJECT
public:
    // Colour: Default, 0..255 palette index, or TrueColor | 0xRRGGBB.
    static constexpr quint32 Default = 0xFFFFFFFFu;
    static constexpr quint32 TrueColor = 0x01000000u;

    struct Attr {
        quint32 fg = Default;
        quint32 bg = Default;
        bool bold = false;
        bool dim = false;
        bool italic = false;
        bool underline = false;
        bool inverse = false;
        bool operator==(const Attr &o) const
        {
            return fg == o.fg && bg == o.bg && bold == o.bold && dim == o.dim && italic == o.italic
                   && underline == o.underline && inverse == o.inverse;
        }
    };
    struct Cell {
        char32_t ch = U' ';
        Attr attr;
    };
    using Line = QList<Cell>;

    explicit TerminalEmulator(int cols = 80, int rows = 24, QObject *parent = nullptr);

    void feed(const QByteArray &data);
    void resize(int cols, int rows);
    void reset();

    int columns() const { return m_cols; }
    int rows() const { return m_rows; }
    QPoint cursor() const { return {m_col, m_row}; } // x = column, y = row on screen
    bool cursorVisible() const { return m_cursorVisible; }
    bool applicationCursorKeys() const { return m_appCursor; }
    bool bracketedPaste() const { return m_bracketedPaste; }
    bool altScreen() const { return m_alt; }
    QString title() const { return m_title; }

    // Lines = scrollback (oldest first) followed by the screen.
    int scrollbackLines() const { return int(m_scrollback.size()); }
    int totalLines() const { return scrollbackLines() + m_rows; }
    const Line &line(int index) const; // 0 .. totalLines()-1
    const Line &screenLine(int row) const { return m_screen.at(row); }
    QString lineText(int index) const;   // without trailing blanks
    QString screenText() const;          // the visible screen, lines joined by '\n'
    // Lines dropped from the top of the scrollback since the start (to keep selections in place).
    qint64 droppedLines() const { return m_dropped; }
    void setScrollbackLimit(int lines) { m_scrollbackLimit = qMax(0, lines); }
    void clearScrollback();
    // Moves what is on screen into the history and starts on a blank screen (a new session:
    // Windows' pseudo console clears the screen when it starts).
    void pushScreenToHistory();

signals:
    void changed();
    void reply(const QByteArray &data); // answers to status queries, to be written to the program
    void titleChanged(const QString &title);
    void bell();

private:
    enum class State { Ground, Escape, EscIntermediate, Csi, Osc, OscEscape, Ignore };

    void process(char32_t c);
    void print(char32_t c);
    void control(char32_t c);
    void escDispatch(char32_t c);
    void csiDispatch(char32_t final);
    void sgr();
    void oscDispatch();
    void setMode(bool on);

    void index();        // LF: down, scrolling at the bottom margin
    void reverseIndex(); // ESC M
    void scrollUp(int n, int top, int bottom);
    void scrollDown(int n, int top, int bottom);
    void eraseCells(int row, int from, int to); // inclusive, current background
    Cell blank() const;
    Line blankLine() const;
    void setCursor(int col, int row);
    int param(int i, int def) const;
    void switchScreen(bool alt, bool saveCursor);
    void pushScrollback(const Line &l);

    int m_cols, m_rows;
    QList<Line> m_screen;
    QList<Line> m_scrollback;
    QList<Line> m_savedMain; // main screen while the alternate one is shown
    int m_scrollbackLimit = 5000;
    qint64 m_dropped = 0;

    int m_col = 0, m_row = 0;
    bool m_wrapPending = false;
    Attr m_attr;
    int m_top = 0, m_bottom = 0; // scroll region (inclusive)
    bool m_autowrap = true;
    bool m_insert = false;
    bool m_origin = false;
    bool m_cursorVisible = true;
    bool m_appCursor = false;
    bool m_bracketedPaste = false;
    bool m_alt = false;
    bool m_g0Graphics = false, m_g1Graphics = false, m_useG1 = false;
    char32_t m_lastPrinted = U' ';
    QList<bool> m_tabs;

    struct Saved {
        int col = 0, row = 0;
        Attr attr;
        bool origin = false, g0Graphics = false;
    } m_saved, m_savedAltCursor;

    // Parser
    State m_state = State::Ground;
    QList<int> m_params;
    bool m_paramStarted = false;
    QString m_intermediate;
    char32_t m_private = 0;
    char32_t m_escIntermediate = 0;
    QString m_osc;
    QString m_title;
    QStringDecoder m_decoder{QStringDecoder::Utf8};
};
