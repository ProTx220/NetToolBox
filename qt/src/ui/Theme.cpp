#include "Theme.h"
#include "Icons.h"

#include <QApplication>
#include <QFontDatabase>
#include <QHash>
#include <QPalette>
#include <QRegularExpression>
#include <QStyleFactory>
#include <QStyleHints>

namespace {
ThemeTokens g_tokens;

ThemeTokens darkTokens()
{
    ThemeTokens t;
    t.dark = true;
    t.bg = QColor("#141415");
    t.sidebar = QColor("#0f0f10");
    t.surface = QColor("#19191b");
    t.surface2 = QColor("#212123");
    t.zebra = QColor("#1c1c1e");
    t.border = QColor("#262628");
    t.borderStrong = QColor("#333336");
    t.text = QColor("#ededed");
    t.muted = QColor("#8a8a90");
    t.accent = QColor("#3cc0cf");
    t.accentHover = QColor("#5fd0dc");
    t.accentText = QColor("#0d1112");
    t.good = QColor("#4cc38a");
    t.warn = QColor("#d9a441");
    t.bad = QColor("#e5484d");
    t.hover = QColor("#1f1f21");
    t.selection = QColor(60, 192, 207, 38);
    t.active = QColor("#29292c");
    t.primary = QColor("#ededed");
    t.primaryText = QColor("#141415");
    t.chart1 = QColor("#3cc0cf");
    t.chart2 = QColor("#a1a1a6");
    t.chart3 = QColor("#6e6e73");
    return t;
}

ThemeTokens lightTokens()
{
    ThemeTokens t;
    t.dark = false;
    t.bg = QColor("#fafafa");
    t.sidebar = QColor("#f4f4f5");
    t.surface = QColor("#ffffff");
    t.surface2 = QColor("#ffffff");
    t.zebra = QColor("#fafafa");
    t.border = QColor("#e7e7e9");
    t.borderStrong = QColor("#d4d4d8");
    t.text = QColor("#171717");
    t.muted = QColor("#737373");
    t.accent = QColor("#0e7d8b");
    t.accentHover = QColor("#0b6874");
    t.accentText = QColor("#ffffff");
    t.good = QColor("#16a34a");
    t.warn = QColor("#b7791f");
    t.bad = QColor("#dc2626");
    t.hover = QColor("#efeff0");
    t.selection = QColor(14, 125, 139, 26);
    t.active = QColor("#e6e6e8");
    t.primary = QColor("#171717");
    t.primaryText = QColor("#ffffff");
    t.chart1 = QColor("#0e7d8b");
    t.chart2 = QColor("#737373");
    t.chart3 = QColor("#a1a1aa");
    return t;
}

const char *kQss = R"QSS(
QMainWindow, QDialog, QMessageBox, QInputDialog { background: @bg; }
QWidget { color: @text; }
QToolTip { background: @surface2; color: @text; border: 1px solid @borderStrong; padding: 4px 8px; }

QFrame#Sidebar { background: @sidebar; border: none; border-right: 1px solid @border; }
QWidget#Content { background: @bg; }
QFrame#Card { background: @surface; border: 1px solid @border; border-radius: 10px; }
QFrame#Plain { background: transparent; border: none; }
QLabel#CardTitle { color: @muted; font-weight: 500; }
QLabel#Muted { color: @muted; }
QLabel#Caption { color: @muted; font-weight: 500; }
QLabel#H1 { font-size: 15pt; font-weight: 600; }
QLabel#H2 { font-size: 11pt; font-weight: 500; }
QLabel#MetricValue { font-size: 19pt; font-weight: 500; }
QLabel#Error { color: @bad; }
QLabel#EmptyState { color: @muted; font-size: 10pt; }

QLineEdit, QComboBox, QAbstractSpinBox, QPlainTextEdit, QTextEdit {
    background: @surface2; border: 1px solid @borderStrong; border-radius: 6px; padding: 5px 8px;
    selection-background-color: @accent; selection-color: @accentText;
}
QLineEdit:focus, QComboBox:focus, QAbstractSpinBox:focus, QPlainTextEdit:focus, QTextEdit:focus { border: 1px solid @accent; }
QLineEdit:disabled, QComboBox:disabled { color: @muted; }
QLineEdit[error="true"], QComboBox[error="true"] { border: 1px solid @bad; }
QComboBox::drop-down { border: none; width: 22px; }
QComboBox::down-arrow { image: url(@iconChevronDown); width: 12px; height: 12px; }
QComboBox QAbstractItemView {
    background: @surface; border: 1px solid @borderStrong; outline: 0; padding: 4px;
    selection-background-color: @hover; selection-color: @text;
}
QAbstractSpinBox { padding-right: 18px; }
QAbstractSpinBox::up-button, QAbstractSpinBox::down-button { border: none; background: transparent; width: 16px; }
QAbstractSpinBox::up-arrow { image: url(@iconChevronUp); width: 10px; height: 10px; }
QAbstractSpinBox::down-arrow { image: url(@iconChevronDown); width: 10px; height: 10px; }

QPushButton { background: @surface2; border: 1px solid @borderStrong; border-radius: 6px; padding: 6px 14px; min-height: 18px; }
QPushButton:hover { background: @hover; }
QPushButton:pressed { background: @border; }
QPushButton:disabled { color: @muted; }
QPushButton#Primary { background: @primary; color: @primaryText; border: 1px solid @primary; font-weight: 500; }
QPushButton#Primary:hover { background: @primaryHover; border-color: @primaryHover; }
QPushButton#Primary:disabled { background: @border; border-color: @border; color: @muted; }
QPushButton#Danger { color: @bad; }

QToolButton { background: transparent; border: 1px solid transparent; border-radius: 6px; padding: 4px 6px; }
QToolButton:hover { background: @hover; }
QToolButton:checked { background: @active; color: @text; border-color: @borderStrong; }
QToolButton#SidebarButton { padding: 6px 10px; text-align: left; }
QToolButton#FrameButton, QToolButton#FrameClose { border: none; border-radius: 5px; padding: 0px; }
QToolButton#FrameButton:hover { background: @hover; }
QToolButton#FrameClose:hover { background: @bad; color: #ffffff; }
QToolButton::menu-indicator { image: none; }

QCheckBox { spacing: 8px; }
QCheckBox::indicator { width: 16px; height: 16px; border-radius: 4px; border: 1px solid @borderStrong; background: @surface2; }
QCheckBox::indicator:hover { border-color: @muted; }
QCheckBox::indicator:checked { background: @primary; border-color: @primary; image: url(@iconCheck); }
QCheckBox:disabled { color: @muted; }
QCheckBox::indicator:disabled { background: @border; border-color: @border; }
QCheckBox::indicator:checked:disabled { background: @borderStrong; border-color: @borderStrong; }

QTableView {
    background: @surface; alternate-background-color: @zebra; border: none; gridline-color: @border;
    selection-background-color: @selection; selection-color: @text; outline: 0;
}
QTableView::item { padding: 0px 8px; }
QHeaderView { background: @surface; }
QHeaderView::section {
    background: @surface; color: @muted; border: none; border-bottom: 1px solid @border;
    padding: 8px 8px; font-weight: 500;
}
QHeaderView::section:hover { color: @text; }
QHeaderView::down-arrow { image: url(@iconChevronDown); width: 10px; height: 10px; }
QHeaderView::up-arrow { image: url(@iconChevronUp); width: 10px; height: 10px; }
QTableCornerButton::section { background: @surface; border: none; }

QScrollBar:vertical { background: transparent; width: 10px; margin: 2px; }
QScrollBar::handle:vertical { background: @borderStrong; border-radius: 3px; min-height: 30px; }
QScrollBar::handle:vertical:hover { background: @muted; }
QScrollBar:horizontal { background: transparent; height: 10px; margin: 2px; }
QScrollBar::handle:horizontal { background: @borderStrong; border-radius: 3px; min-width: 30px; }
QScrollBar::handle:horizontal:hover { background: @muted; }
QScrollBar::add-line, QScrollBar::sub-line { width: 0px; height: 0px; }
QScrollBar::add-page, QScrollBar::sub-page { background: none; }

QTabBar { qproperty-drawBase: 0; }
QTabBar::tab { background: transparent; color: @muted; padding: 8px 14px; border: none; border-bottom: 2px solid transparent; }
QTabBar::tab:hover { color: @text; }
QTabBar::tab:selected { color: @text; border-bottom: 2px solid @accent; }
QTabBar::close-button { image: url(@iconClose); subcontrol-position: right; border-radius: 4px; width: 12px; height: 12px; padding: 2px; margin-left: 6px; }
QTabBar::close-button:hover { background: @hover; }
QTabWidget::pane { border: none; }
QFrame#SegmentedFrame { background: @surface2; border: 1px solid @border; border-radius: 8px; }
QTabBar#Segmented::tab { background: transparent; color: @muted; border: none; border-radius: 6px; padding: 5px 14px; margin: 3px; }
QTabBar#Segmented::tab:selected { background: @active; color: @text; }
QTabBar#Segmented::tab:hover { color: @text; }

QListView#NavList { background: transparent; border: none; outline: 0; }
QListView#NavList::item { padding: 6px 10px; margin: 0px 8px; border-radius: 6px; color: @text; }
QListView#NavList::item:hover { background: @hover; }
QListView#NavList::item:selected { background: @active; color: @text; }
QListView#NavList::item:disabled { background: transparent; color: @muted; padding: 14px 10px 4px 10px; }
QListView#NavList[density="compact"]::item { padding: 3px 10px; }
QListView#NavList[density="compact"]::item:disabled { padding: 10px 10px 2px 10px; }
QListView#NavList[density="tight"]::item { padding: 1px 10px; }
QListView#NavList[density="tight"]::item:disabled { padding: 6px 10px 0px 10px; }
QListView#CardList { background: transparent; border: none; outline: 0; }
QTreeView#NavList { background: transparent; border: none; outline: 0; show-decoration-selected: 0; selection-background-color: transparent; }
QTreeView#NavList::item { padding: 5px 4px; border-radius: 6px; color: @text; }
QTreeView#NavList::item:hover { background: @hover; }
QTreeView#NavList::item:selected { background: @active; color: @text; }
QTreeView#NavList::branch { background: transparent; }
QTreeView#NavList::branch:has-children:closed { image: url(@iconChevronRight); }
QTreeView#NavList::branch:has-children:open { image: url(@iconChevronDown); }

QStatusBar { background: @sidebar; color: @muted; border-top: 1px solid @border; }
QStatusBar::item { border: none; }
QStatusBar QLabel { color: @muted; padding: 0px 6px; }
QSplitter::handle { background: transparent; }
QMenu { background: @surface; border: 1px solid @borderStrong; padding: 4px; }
QMenu::item { padding: 6px 24px 6px 10px; border-radius: 4px; }
QMenu::item:selected { background: @active; }
QMenu::separator { height: 1px; background: @border; margin: 4px 6px; }
QProgressBar { background: @border; border: none; border-radius: 2px; }
QProgressBar::chunk { background: @accent; border-radius: 2px; }
QDockWidget { color: @muted; }
QDockWidget::title { background: @sidebar; padding: 6px 10px; border-top: 1px solid @border; }
QScrollArea { background: transparent; border: none; }
QMdiArea QTabBar::tab { min-width: 90px; }
)QSS";

QString buildQss(const ThemeTokens &t)
{
    const QHash<QString, QString> vars{
        {"bg", Theme::css(t.bg)},
        {"sidebar", Theme::css(t.sidebar)},
        {"surface", Theme::css(t.surface)},
        {"surface2", Theme::css(t.surface2)},
        {"zebra", Theme::css(t.zebra)},
        {"border", Theme::css(t.border)},
        {"borderStrong", Theme::css(t.borderStrong)},
        {"text", Theme::css(t.text)},
        {"muted", Theme::css(t.muted)},
        {"accent", Theme::css(t.accent)},
        {"accentHover", Theme::css(t.accentHover)},
        {"accentText", Theme::css(t.accentText)},
        {"good", Theme::css(t.good)},
        {"warn", Theme::css(t.warn)},
        {"bad", Theme::css(t.bad)},
        {"hover", Theme::css(t.hover)},
        {"selection", Theme::css(t.selection)},
        {"active", Theme::css(t.active)},
        {"primary", Theme::css(t.primary)},
        {"primaryText", Theme::css(t.primaryText)},
        {"primaryHover", Theme::css(t.dark ? t.primary.lighter(110) : t.primary.lighter(160))},
        {"iconChevronDown", Icons::file("chevron-down", t.muted)},
        {"iconChevronUp", Icons::file("chevron-up", t.muted)},
        {"iconChevronRight", Icons::file("chevron-right", t.muted)},
        {"iconCheck", Icons::file("check", t.primaryText)},
        {"iconClose", Icons::file("x", t.muted)},
    };
    static const QRegularExpression token(QStringLiteral("@([A-Za-z0-9]+)"));
    const QString src = QString::fromUtf8(kQss);
    QString out;
    out.reserve(src.size() + 2048);
    qsizetype last = 0;
    auto it = token.globalMatch(src);
    while (it.hasNext()) {
        const auto m = it.next();
        out += src.mid(last, m.capturedStart() - last);
        out += vars.value(m.captured(1), m.captured(0));
        last = m.capturedEnd();
    }
    out += src.mid(last);
    return out;
}

QPalette buildPalette(const ThemeTokens &t)
{
    QPalette p;
    p.setColor(QPalette::Window, t.bg);
    p.setColor(QPalette::WindowText, t.text);
    p.setColor(QPalette::Base, t.surface);
    p.setColor(QPalette::AlternateBase, t.zebra);
    p.setColor(QPalette::Text, t.text);
    p.setColor(QPalette::Button, t.surface2);
    p.setColor(QPalette::ButtonText, t.text);
    p.setColor(QPalette::Highlight, t.accent);
    p.setColor(QPalette::HighlightedText, t.accentText);
    p.setColor(QPalette::ToolTipBase, t.surface2);
    p.setColor(QPalette::ToolTipText, t.text);
    p.setColor(QPalette::PlaceholderText, t.muted);
    p.setColor(QPalette::Light, t.surface2);
    p.setColor(QPalette::Midlight, t.borderStrong);
    p.setColor(QPalette::Mid, t.border);
    p.setColor(QPalette::Dark, t.borderStrong);
    p.setColor(QPalette::Shadow, QColor(0, 0, 0, 120));
    p.setColor(QPalette::Link, t.accent);
    p.setColor(QPalette::BrightText, t.bad);
    for (auto role : {QPalette::Text, QPalette::WindowText, QPalette::ButtonText})
        p.setColor(QPalette::Disabled, role, t.muted);
    return p;
}
} // namespace

namespace Theme {

const ThemeTokens &tokens()
{
    return g_tokens;
}

QString css(const QColor &c)
{
    if (c.alpha() == 255)
        return c.name();
    return QStringLiteral("rgba(%1,%2,%3,%4)").arg(c.red()).arg(c.green()).arg(c.blue()).arg(c.alpha());
}

void apply(QApplication &app, Mode mode)
{
    const bool dark = mode == Mode::Dark
                      || (mode == Mode::System
                          && QGuiApplication::styleHints()->colorScheme() != Qt::ColorScheme::Light);
    g_tokens = dark ? darkTokens() : lightTokens();

    QApplication::setStyle(QStyleFactory::create(QStringLiteral("Fusion")));
    QApplication::setPalette(buildPalette(g_tokens));

    QFont font = QApplication::font();
    const QStringList families = QFontDatabase::families();
    for (const QString &f : {QStringLiteral("Segoe UI Variable Text"), QStringLiteral("Segoe UI"),
                             QStringLiteral("Inter")}) {
        if (families.contains(f)) {
            font.setFamily(f);
            break;
        }
    }
    font.setPointSizeF(9.5);
#if QT_VERSION >= QT_VERSION_CHECK(6, 7, 0)
    // Tabular figures everywhere: counters, uptimes and table columns stop jittering.
    font.setFeature(QFont::Tag("tnum"), 1);
#endif
    QApplication::setFont(font);

    app.setStyleSheet(buildQss(g_tokens));
}

} // namespace Theme
