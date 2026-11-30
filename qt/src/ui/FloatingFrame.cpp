#include "FloatingFrame.h"
#include "Icons.h"
#include "Theme.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QMdiArea>
#include <QMdiSubWindow>
#include <QMouseEvent>
#include <QPainter>
#include <QPainterPath>
#include <QToolButton>
#include <QVBoxLayout>

#include <algorithm>
#include <cstdlib>

namespace {
constexpr int kTitleH = 34;
constexpr int kSnap = 10;
constexpr QSize kMinSize(360, 220);

QIcon twoToneIcon(const QString &name, const QColor &normal, const QColor &hover)
{
    QIcon icon;
    for (int s : {14, 16}) {
        icon.addPixmap(Icons::pixmap(name, normal, s), QIcon::Normal);
        icon.addPixmap(Icons::pixmap(name, hover, s), QIcon::Active);
    }
    return icon;
}
} // namespace

FloatingFrame::FloatingFrame(QWidget *content, const QString &title, const QIcon &icon, QWidget *parent)
    : QWidget(parent)
    , m_content(content)
    , m_pageIcon(icon)
{
    const ThemeTokens &t = Theme::tokens();
    setMouseTracking(true);
    setAttribute(Qt::WA_Hover);

    m_titleBar = new QWidget(this);
    m_titleBar->setObjectName(QStringLiteral("FrameTitleBar"));
    m_titleBar->setFixedHeight(kTitleH);
    m_titleBar->setMouseTracking(true);
    m_titleBar->installEventFilter(this);
    auto *tb = new QHBoxLayout(m_titleBar);
    tb->setContentsMargins(12, 0, 6, 0);
    tb->setSpacing(8);
    m_icon = new QLabel(m_titleBar);
    m_icon->setPixmap(icon.pixmap(16, 16));
    m_icon->setAttribute(Qt::WA_TransparentForMouseEvents);
    m_title = new QLabel(title, m_titleBar);
    m_title->setAttribute(Qt::WA_TransparentForMouseEvents);
    QFont f = m_title->font();
    f.setWeight(QFont::Medium);
    m_title->setFont(f);

    auto makeBtn = [this](const QString &objectName) {
        auto *b = new QToolButton(m_titleBar);
        b->setObjectName(objectName);
        b->setAutoRaise(true);
        b->setFocusPolicy(Qt::NoFocus);
        b->setFixedSize(28, 24);
        b->setIconSize(QSize(14, 14));
        return b;
    };
    m_maxBtn = makeBtn(QStringLiteral("FrameButton"));
    m_maxBtn->setIcon(twoToneIcon(QStringLiteral("maximize"), t.muted, t.text));
    m_maxBtn->setToolTip(tr("Maximize"));
    m_closeBtn = makeBtn(QStringLiteral("FrameClose"));
    m_closeBtn->setIcon(twoToneIcon(QStringLiteral("x"), t.muted, QColor(Qt::white)));
    m_closeBtn->setToolTip(tr("Close (Ctrl+W)"));

    tb->addWidget(m_icon);
    tb->addWidget(m_title, 1);
    tb->addWidget(m_maxBtn);
    tb->addWidget(m_closeBtn);

    auto *v = new QVBoxLayout(this);
    v->setSpacing(0);
    v->addWidget(m_titleBar);
    v->addWidget(m_content, 1);
    m_content->setParent(this);

    connect(m_maxBtn, &QToolButton::clicked, this, &FloatingFrame::toggleMaximized);
    connect(m_closeBtn, &QToolButton::clicked, this, [this] {
        if (QMdiSubWindow *s = sub())
            s->close();
    });
    applyLayout();
}

QMdiSubWindow *FloatingFrame::sub() const
{
    return qobject_cast<QMdiSubWindow *>(parentWidget());
}

void FloatingFrame::setChrome(bool on)
{
    m_chrome = on;
    applyLayout();
}

void FloatingFrame::setActive(bool active)
{
    if (m_active == active)
        return;
    m_active = active;
    const ThemeTokens &t = Theme::tokens();
    m_title->setStyleSheet(QStringLiteral("color: %1;").arg(Theme::css(active ? t.text : t.muted)));
    update();
}

void FloatingFrame::setMaximizedLook(bool maximized)
{
    if (m_maximized == maximized)
        return;
    m_maximized = maximized;
    const ThemeTokens &t = Theme::tokens();
    m_maxBtn->setIcon(twoToneIcon(maximized ? QStringLiteral("restore") : QStringLiteral("maximize"), t.muted, t.text));
    m_maxBtn->setToolTip(maximized ? tr("Restore") : tr("Maximize"));
    applyLayout();
}

void FloatingFrame::applyLayout()
{
    m_titleBar->setVisible(m_chrome);
    const int m = (m_chrome && !m_maximized) ? Shadow : 0;
    // Inset the content a little so its square corners stay inside the rounded border.
    const int inset = (m_chrome && !m_maximized) ? 2 : 0;
    layout()->setContentsMargins(m + inset, m + 1, m + inset, m + inset);
    update();
}

void FloatingFrame::paintEvent(QPaintEvent *)
{
    const ThemeTokens &t = Theme::tokens();
    if (!m_chrome) {
        // Tabs: QMdiArea keeps the other pages underneath, so this one must be opaque or
        // they show through wherever the page itself is transparent.
        QPainter(this).fillRect(rect(), t.bg);
        return;
    }
    QPainter p(this);
    p.setRenderHint(QPainter::Antialiasing);

    const int m = m_maximized ? 0 : Shadow;
    const QRectF body = QRectF(rect()).adjusted(m, m, -m, -m);
    const qreal r = m_maximized ? 0 : Radius;

    if (!m_maximized) {
        // Soft shadow: stacked translucent rounded rects, stronger when active.
        const int strength = m_active ? (t.dark ? 22 : 12) : (t.dark ? 12 : 7);
        for (int i = Shadow; i > 0; --i) {
            QColor c(0, 0, 0, qMax(0, strength * (Shadow - i + 1) / Shadow));
            p.setPen(Qt::NoPen);
            p.setBrush(c);
            p.drawRoundedRect(body.adjusted(-i, -i + 2, i, i + 2), r + i, r + i);
        }
    }

    QPainterPath shape;
    shape.addRoundedRect(body, r, r);
    p.fillPath(shape, t.bg);

    // Title bar background, clipped to the rounded shape.
    p.save();
    p.setClipPath(shape);
    p.fillRect(QRectF(body.left(), body.top(), body.width(), kTitleH + 1), m_active ? t.surface : t.sidebar);
    p.setPen(QPen(t.border, 1));
    p.drawLine(QPointF(body.left(), body.top() + kTitleH + 0.5), QPointF(body.right(), body.top() + kTitleH + 0.5));
    p.restore();

    if (!m_maximized) {
        QColor border = m_active ? t.accent : t.borderStrong;
        if (m_active)
            border.setAlpha(170);
        p.setPen(QPen(border, 1));
        p.setBrush(Qt::NoBrush);
        p.drawRoundedRect(body.adjusted(0.5, 0.5, -0.5, -0.5), r, r);
    }
}

int FloatingFrame::edgesAt(const QPoint &pos) const
{
    if (!m_chrome || m_maximized)
        return None;
    const int grip = Shadow + 3;
    int e = None;
    if (pos.x() < grip)
        e |= Left;
    else if (pos.x() > width() - grip)
        e |= Right;
    if (pos.y() < grip - 4) // keep the top grip thin, the title bar is right below
        e |= Top;
    else if (pos.y() > height() - grip)
        e |= Bottom;
    return e;
}

void FloatingFrame::updateCursor(int edges)
{
    if (edges == (Left | Top) || edges == (Right | Bottom))
        setCursor(Qt::SizeFDiagCursor);
    else if (edges == (Right | Top) || edges == (Left | Bottom))
        setCursor(Qt::SizeBDiagCursor);
    else if (edges & (Left | Right))
        setCursor(Qt::SizeHorCursor);
    else if (edges & (Top | Bottom))
        setCursor(Qt::SizeVerCursor);
    else
        unsetCursor();
}

void FloatingFrame::beginOp(Op op, int edges, const QPoint &globalPos)
{
    QMdiSubWindow *s = sub();
    if (!s)
        return;
    if (QMdiArea *area = s->mdiArea())
        area->setActiveSubWindow(s);
    s->raise();
    m_op = op;
    m_edges = edges;
    m_pressGlobal = globalPos;
    m_startGeom = s->geometry();
}

QRect FloatingFrame::snapped(QRect g) const
{
    QMdiSubWindow *s = sub();
    QWidget *area = s ? s->parentWidget() : nullptr;
    if (!area)
        return g;

    // Visual rect = geometry minus the shadow margin.
    const QRect vis = g.adjusted(Shadow, Shadow, -Shadow, -Shadow);
    QList<int> xs{0, area->width()};
    QList<int> ys{0, area->height()};
    if (QMdiArea *mdi = s->mdiArea()) {
        for (QMdiSubWindow *o : mdi->subWindowList()) {
            if (o == s || !o->isVisible() || o->isMaximized())
                continue;
            const QRect ov = o->geometry().adjusted(Shadow, Shadow, -Shadow, -Shadow);
            const bool vOverlap = ov.top() < vis.bottom() + kSnap && ov.bottom() > vis.top() - kSnap;
            const bool hOverlap = ov.left() < vis.right() + kSnap && ov.right() > vis.left() - kSnap;
            if (vOverlap)
                xs << ov.left() << ov.right() + 1;
            if (hOverlap)
                ys << ov.top() << ov.bottom() + 1;
        }
    }
    auto nearest = [](int v, const QList<int> &lines) {
        int best = 0, bestDist = kSnap + 1;
        for (int l : lines)
            if (std::abs(l - v) < bestDist) {
                bestDist = std::abs(l - v);
                best = l - v;
            }
        return bestDist <= kSnap ? best : 0;
    };

    if (m_op == Op::Move) {
        int dx = nearest(vis.left(), xs);
        if (dx == 0)
            dx = nearest(vis.right() + 1, xs);
        int dy = nearest(vis.top(), ys);
        if (dy == 0)
            dy = nearest(vis.bottom() + 1, ys);
        g.translate(dx, dy);
        // Keep the title bar reachable.
        g.moveLeft(std::clamp(g.left(), -g.width() + 120, area->width() - 120));
        g.moveTop(std::clamp(g.top(), -Shadow, area->height() - kTitleH - Shadow));
    } else {
        if (m_edges & Left)
            g.setLeft(g.left() + nearest(vis.left(), xs));
        if (m_edges & Right)
            g.setRight(g.right() + nearest(vis.right() + 1, xs));
        if (m_edges & Top)
            g.setTop(g.top() + nearest(vis.top(), ys));
        if (m_edges & Bottom)
            g.setBottom(g.bottom() + nearest(vis.bottom() + 1, ys));
    }
    return g;
}

void FloatingFrame::continueOp(const QPoint &globalPos)
{
    QMdiSubWindow *s = sub();
    if (!s || m_op == Op::None)
        return;
    const QPoint d = globalPos - m_pressGlobal;
    QRect g = m_startGeom;
    if (m_op == Op::Move) {
        g.translate(d);
    } else {
        const int minW = kMinSize.width() + 2 * Shadow, minH = kMinSize.height() + 2 * Shadow;
        if (m_edges & Left)
            g.setLeft(qMin(g.left() + d.x(), g.right() - minW));
        if (m_edges & Right)
            g.setRight(qMax(g.right() + d.x(), g.left() + minW));
        if (m_edges & Top)
            g.setTop(qMin(g.top() + d.y(), g.bottom() - minH));
        if (m_edges & Bottom)
            g.setBottom(qMax(g.bottom() + d.y(), g.top() + minH));
    }
    s->setGeometry(snapped(g));
}

void FloatingFrame::endOp()
{
    if (m_op == Op::None)
        return;
    m_op = Op::None;
    emit geometryCommitted();
}

void FloatingFrame::toggleMaximized()
{
    QMdiSubWindow *s = sub();
    if (!s)
        return;
    if (s->isMaximized())
        s->showNormal();
    else
        s->showMaximized();
    emit geometryCommitted();
}

void FloatingFrame::mousePressEvent(QMouseEvent *e)
{
    const int edges = edgesAt(e->position().toPoint());
    if (e->button() == Qt::LeftButton && edges != None) {
        beginOp(Op::Resize, edges, e->globalPosition().toPoint());
        return;
    }
    if (QMdiSubWindow *s = sub(); s && s->mdiArea())
        s->mdiArea()->setActiveSubWindow(s);
    QWidget::mousePressEvent(e);
}

void FloatingFrame::mouseMoveEvent(QMouseEvent *e)
{
    if (m_op != Op::None) {
        continueOp(e->globalPosition().toPoint());
        return;
    }
    updateCursor(edgesAt(e->position().toPoint()));
    QWidget::mouseMoveEvent(e);
}

void FloatingFrame::mouseReleaseEvent(QMouseEvent *e)
{
    endOp();
    QWidget::mouseReleaseEvent(e);
}

void FloatingFrame::leaveEvent(QEvent *e)
{
    if (m_op == Op::None)
        unsetCursor();
    QWidget::leaveEvent(e);
}

bool FloatingFrame::eventFilter(QObject *watched, QEvent *e)
{
    if (watched != m_titleBar || !m_chrome)
        return QWidget::eventFilter(watched, e);
    switch (e->type()) {
    case QEvent::MouseButtonPress: {
        auto *me = static_cast<QMouseEvent *>(e);
        if (me->button() == Qt::LeftButton) {
            if (m_maximized) {
                beginOp(Op::None, None, me->globalPosition().toPoint());
            } else {
                beginOp(Op::Move, None, me->globalPosition().toPoint());
                m_titleBar->setCursor(Qt::SizeAllCursor);
            }
            return true;
        }
        break;
    }
    case QEvent::MouseMove:
        if (m_op == Op::Move) {
            continueOp(static_cast<QMouseEvent *>(e)->globalPosition().toPoint());
            return true;
        }
        break;
    case QEvent::MouseButtonRelease:
        m_titleBar->unsetCursor();
        endOp();
        break;
    case QEvent::MouseButtonDblClick:
        if (static_cast<QMouseEvent *>(e)->button() == Qt::LeftButton) {
            m_op = Op::None;
            toggleMaximized();
            return true;
        }
        break;
    default:
        break;
    }
    return QWidget::eventFilter(watched, e);
}
