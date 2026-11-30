// Mouse-gesture tests for the floating window frame (move, snap, resize, maximize).
// Runs offscreen: QT_QPA_PLATFORM=offscreen teltobox-tests

#include "ui/FloatingFrame.h"
#include "ui/Theme.h"

#include <QApplication>
#include <QLabel>
#include <QMdiArea>
#include <QMdiSubWindow>
#include <QTest>

class FloatingFrameTest : public QObject
{
    Q_OBJECT

    QMdiArea *m_area = nullptr;
    QMdiSubWindow *m_sub = nullptr;
    FloatingFrame *m_frame = nullptr;

    QWidget *titleBar() const { return m_frame->findChild<QWidget *>(QStringLiteral("FrameTitleBar")); }

private slots:
    void initTestCase() { Theme::apply(*qApp, Theme::Mode::Dark); }

    void init()
    {
        m_area = new QMdiArea;
        m_area->resize(1000, 700);
        m_area->show();
        QVERIFY(QTest::qWaitForWindowExposed(m_area));
        m_frame = new FloatingFrame(new QLabel(QStringLiteral("page")), QStringLiteral("Page"), QIcon());
        m_sub = m_area->addSubWindow(m_frame, Qt::FramelessWindowHint);
        m_frame->setChrome(true);
        m_sub->setGeometry(100, 100, 500, 400);
        m_sub->show();
        QCoreApplication::processEvents();
    }

    void cleanup()
    {
        delete m_area;
        m_area = nullptr;
    }

    void dragTitleMovesWindow()
    {
        QWidget *bar = titleBar();
        QVERIFY(bar);
        const QPoint p(80, 15);
        QTest::mousePress(bar, Qt::LeftButton, {}, p);
        QTest::mouseMove(bar, p + QPoint(150, 80));
        QTest::mouseRelease(bar, Qt::LeftButton, {}, p + QPoint(150, 80));
        QCOMPARE(m_sub->pos(), QPoint(250, 180));
    }

    void dragSnapsToAreaEdge()
    {
        QWidget *bar = titleBar();
        // Visible left edge = x + Shadow = 110; drag it to 6 px from the area edge.
        const QPoint p(80, 15);
        QTest::mousePress(bar, Qt::LeftButton, {}, p);
        QTest::mouseMove(bar, p + QPoint(-104, 0));
        QTest::mouseRelease(bar, Qt::LeftButton, {}, p + QPoint(-104, 0));
        QCOMPARE(m_sub->x(), -FloatingFrame::Shadow); // visible edge exactly on 0
    }

    void dragRightEdgeResizes()
    {
        const QPoint edge(m_frame->width() - 4, 200);
        QTest::mousePress(m_frame, Qt::LeftButton, {}, edge);
        QTest::mouseMove(m_frame, edge + QPoint(120, 0));
        QTest::mouseRelease(m_frame, Qt::LeftButton, {}, edge + QPoint(120, 0));
        QCOMPARE(m_sub->width(), 620);
        QCOMPARE(m_sub->x(), 100);
    }

    void resizeRespectsMinimumSize()
    {
        const QPoint edge(m_frame->width() - 4, 200);
        QTest::mousePress(m_frame, Qt::LeftButton, {}, edge);
        QTest::mouseMove(m_frame, edge + QPoint(-480, 0));
        QTest::mouseRelease(m_frame, Qt::LeftButton, {}, edge + QPoint(-480, 0));
        QVERIFY(m_sub->width() >= 360 + 2 * FloatingFrame::Shadow);
    }

    void doubleClickTitleToggleMaximize()
    {
        QTest::mouseDClick(titleBar(), Qt::LeftButton, {}, QPoint(80, 15));
        QVERIFY(m_sub->isMaximized());
        QTest::mouseDClick(titleBar(), Qt::LeftButton, {}, QPoint(80, 15));
        QVERIFY(!m_sub->isMaximized());
        QCOMPARE(m_sub->geometry(), QRect(100, 100, 500, 400));
    }
};

QTEST_MAIN(FloatingFrameTest)
#include "tst_floatingframe.moc"
