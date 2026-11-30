#pragma once

#include <QIcon>
#include <QRect>
#include <QWidget>

class QLabel;
class QMdiSubWindow;
class QToolButton;

// Content wrapper for a page inside a frameless QMdiSubWindow.
//  - tabbed mode (chrome off): invisible, the page fills the tab;
//  - floating mode (chrome on): own title bar, soft shadow, rounded border,
//    drag to move (snaps to area edges and other windows), drag edges to resize,
//    double-click title to maximize.
class FloatingFrame : public QWidget
{
    Q_OBJECT
public:
    FloatingFrame(QWidget *content, const QString &title, const QIcon &icon, QWidget *parent = nullptr);

    QWidget *content() const { return m_content; }
    void setChrome(bool on);
    bool chrome() const { return m_chrome; }
    void setActive(bool active);
    void setMaximizedLook(bool maximized);

    static constexpr int Shadow = 10; // transparent margin used for shadow + resize grip
    static constexpr int Radius = 8;

signals:
    // Emitted after the user finished moving / resizing the window.
    void geometryCommitted();

protected:
    void paintEvent(QPaintEvent *) override;
    void mousePressEvent(QMouseEvent *e) override;
    void mouseMoveEvent(QMouseEvent *e) override;
    void mouseReleaseEvent(QMouseEvent *e) override;
    void leaveEvent(QEvent *) override;
    bool eventFilter(QObject *watched, QEvent *e) override;

private:
    enum Edge { None = 0, Left = 1, Right = 2, Top = 4, Bottom = 8 };
    enum class Op { None, Move, Resize };

    QMdiSubWindow *sub() const;
    int edgesAt(const QPoint &pos) const;
    void updateCursor(int edges);
    void applyLayout();
    void beginOp(Op op, int edges, const QPoint &globalPos);
    void continueOp(const QPoint &globalPos);
    void endOp();
    QRect snapped(QRect geom) const;
    void toggleMaximized();

    QWidget *m_content;
    QWidget *m_titleBar = nullptr;
    QLabel *m_icon = nullptr;
    QLabel *m_title = nullptr;
    QToolButton *m_maxBtn = nullptr;
    QToolButton *m_closeBtn = nullptr;
    QIcon m_pageIcon;

    bool m_chrome = false;
    bool m_active = false;
    bool m_maximized = false;

    Op m_op = Op::None;
    int m_edges = None;
    QPoint m_pressGlobal;
    QRect m_startGeom;
};
