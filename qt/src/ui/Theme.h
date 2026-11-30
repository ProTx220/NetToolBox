#pragma once

#include <QColor>
#include <QString>

class QApplication;

struct ThemeTokens {
    bool dark = true;
    QColor bg;           // window background
    QColor sidebar;      // side panels, status bar
    QColor surface;      // cards, tables
    QColor surface2;     // inputs, secondary buttons
    QColor zebra;        // alternate table rows
    QColor border;
    QColor borderStrong;
    QColor text;
    QColor muted;
    QColor accent;
    QColor accentHover;
    QColor accentText;
    QColor good;
    QColor warn;
    QColor bad;
    QColor hover;
    QColor selection;
    QColor active;       // selected nav row / checked tool: one surface step up
    QColor primary;      // primary button fill (off-white on dark, ink on light)
    QColor primaryText;
    QColor chart1, chart2, chart3;
};

namespace Theme {
enum class Mode { System, Dark, Light };

// Sets Fusion style, palette, font and the application style sheet.
void apply(QApplication &app, Mode mode);
const ThemeTokens &tokens();
QString css(const QColor &c);
} // namespace Theme
