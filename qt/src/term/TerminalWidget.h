#pragma once

#include "TerminalEmulator.h"

#include <QAbstractScrollArea>
#include <QColor>
#include <QFont>

class QTimer;

// Draws a TerminalEmulator and turns keys, paste and mouse selection into terminal input.
// The keyboard bytes come out of sendData(); feed the program's output into emulator().
class TerminalWidget : public QAbstractScrollArea
{
    Q_OBJECT
public:
    explicit TerminalWidget(QWidget *parent = nullptr);

    TerminalEmulator *emulator() const { return m_emu; }
    void setTerminalFont(const QFont &font);
    QFont terminalFont() const { return m_font; }
    void zoom(int steps); // font size +/- steps
    QSize cellSize() const { return {m_cellW, m_cellH}; }

    QString selectedText() const;
    bool hasSelection() const { return m_selStart != m_selEnd; }
    void selectAll();
    void clearSelection();
    void copy();
    void paste();
    void pasteText(const QString &text);

    // Keys -> bytes, as xterm sends them (public for tests).
    static QByteArray keyBytes(int key, Qt::KeyboardModifiers mods, const QString &text, bool appCursor);

    // The 256-colour palette entry (0..15 follow the theme's light / dark variant).
    static QColor paletteColor(int index, bool dark);

signals:
    void sendData(const QByteArray &data);
    void sizeChanged(int cols, int rows);

protected:
    void paintEvent(QPaintEvent *e) override;
    void resizeEvent(QResizeEvent *e) override;
    void keyPressEvent(QKeyEvent *e) override;
    void mousePressEvent(QMouseEvent *e) override;
    void mouseMoveEvent(QMouseEvent *e) override;
    void mouseReleaseEvent(QMouseEvent *e) override;
    void mouseDoubleClickEvent(QMouseEvent *e) override;
    void wheelEvent(QWheelEvent *e) override;
    void focusInEvent(QFocusEvent *e) override;
    void focusOutEvent(QFocusEvent *e) override;
    void contextMenuEvent(QContextMenuEvent *e) override;
    bool focusNextPrevChild(bool) override { return false; } // Tab belongs to the shell
    bool event(QEvent *e) override;

private:
    struct Pos {
        qint64 line = 0; // absolute: emulator droppedLines() + index
        int col = 0;
        bool operator==(const Pos &o) const { return line == o.line && col == o.col; }
        bool operator!=(const Pos &o) const { return !(*this == o); }
        bool operator<(const Pos &o) const { return line < o.line || (line == o.line && col < o.col); }
    };
    Pos posAt(const QPoint &p) const;
    bool isSelected(qint64 absLine, int col) const;
    void updateMetrics();
    void updateScrollBar();
    void onChanged();
    QColor color(quint32 c, bool fg, const TerminalEmulator::Attr &a) const;
    int topLine() const; // index of the first visible line

    TerminalEmulator *m_emu;
    QFont m_font;
    int m_cellW = 8, m_cellH = 16, m_ascent = 12;
    bool m_follow = true;
    bool m_cursorOn = true;
    QTimer *m_blink = nullptr;
    Pos m_selStart, m_selEnd;
    bool m_selecting = false;
};
