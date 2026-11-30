#include "SignalGraph.h"
#include "Theme.h"

#include <QLinearGradient>
#include <QPainter>
#include <QPainterPath>

#include <cmath>

namespace {
// Smallest 1/2/5 x 10^n that is >= v.
double niceCeil(double v)
{
    if (v <= 0)
        return 1;
    const double mag = std::pow(10.0, std::floor(std::log10(v)));
    for (double m : {1.0, 2.0, 5.0, 10.0})
        if (m * mag >= v)
            return m * mag;
    return 10 * mag;
}
} // namespace

SignalGraph::SignalGraph(QWidget *parent)
    : QWidget(parent)
{
    setMinimumHeight(140);
    setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
}

void SignalGraph::addSeries(const QString &name, const QColor &color, double lo, double hi,
                            const QString &unit)
{
    m_series.append({name, color, lo, hi, unit, {}});
}

void SignalGraph::setAutoScale(bool on, double minimumTop)
{
    m_autoScale = on;
    m_autoMinTop = minimumTop;
    update();
}

void SignalGraph::addSample(const QList<double> &values)
{
    for (int i = 0; i < m_series.size(); ++i) {
        auto &v = m_series[i].values;
        v.append(i < values.size() ? values[i] : std::nan(""));
        if (v.size() > m_capacity)
            v.removeFirst();
    }
    update();
}

void SignalGraph::clear()
{
    for (auto &s : m_series)
        s.values.clear();
    update();
}

QString SignalGraph::valueText(const Series &s, double v) const
{
    if (m_formatter)
        return m_formatter(v);
    return s.unit.isEmpty() ? QString::number(qRound(v)) : QStringLiteral("%1 %2").arg(qRound(v)).arg(s.unit);
}

QString SignalGraph::spanText(double seconds) const
{
    if (seconds < 120)
        return tr("%1 s ago").arg(qRound(seconds));
    const double min = seconds / 60.0;
    return tr("%1 min ago").arg(min, 0, 'g', min < 10 ? 2 : 3);
}

void SignalGraph::paintEvent(QPaintEvent *)
{
    const ThemeTokens &t = Theme::tokens();
    QPainter p(this);
    p.setRenderHint(QPainter::Antialiasing);

    QFont small = font();
    small.setPointSizeF(small.pointSizeF() - 1);
    p.setFont(small);
    const QFontMetricsF fm(small);

    // Effective ranges.
    QList<QPair<double, double>> ranges;
    double sharedTop = m_autoMinTop;
    if (m_autoScale) {
        for (const Series &s : std::as_const(m_series))
            for (double v : s.values)
                if (!std::isnan(v))
                    sharedTop = std::max(sharedTop, v);
        sharedTop = niceCeil(sharedTop * 1.1);
    }
    for (const Series &s : std::as_const(m_series))
        ranges << (m_autoScale ? qMakePair(0.0, sharedTop) : qMakePair(s.lo, s.hi));

    // Legend
    qreal x = 0;
    for (const Series &s : std::as_const(m_series)) {
        QString label = s.name;
        if (!s.values.isEmpty() && !std::isnan(s.values.last()))
            label += QStringLiteral("  ") + valueText(s, s.values.last());
        p.setPen(Qt::NoPen);
        p.setBrush(s.color);
        p.drawRoundedRect(QRectF(x, 5, 10, 4), 2, 2);
        p.setPen(t.muted);
        p.drawText(QPointF(x + 15, 11), label);
        x += 15 + fm.horizontalAdvance(label) + 20;
    }

    // Scale labels (first series, or the shared auto scale).
    QStringList scale;
    if (!m_series.isEmpty())
        for (int i = 0; i <= 4; ++i) {
            const auto [lo, hi] = ranges.first();
            const double v = hi - (hi - lo) * i / 4.0;
            scale << (m_formatter ? m_formatter(v) : QString::number(qRound(v)));
        }
    qreal axisW = fm.horizontalAdvance(QStringLiteral("-140"));
    for (const QString &s : std::as_const(scale))
        axisW = std::max(axisW, fm.horizontalAdvance(s));
    axisW += 8;

    const qreal labelH = fm.height() + 2;
    const QRectF area = QRectF(rect()).adjusted(0, 28, -axisW, -(labelH + 8));
    if (area.width() < 20 || area.height() < 20)
        return;

    // Time axis
    p.setPen(t.muted);
    const double span = m_capacity * m_intervalSec;
    const qreal ly = area.bottom() + 6;
    p.drawText(QRectF(area.left(), ly, 140, labelH), Qt::AlignLeft | Qt::AlignVCenter, spanText(span));
    p.drawText(QRectF(area.center().x() - 70, ly, 140, labelH), Qt::AlignCenter, spanText(span / 2));
    p.drawText(QRectF(area.right() - 140, ly, 140, labelH), Qt::AlignRight | Qt::AlignVCenter, tr("now"));

    // Grid
    for (int i = 0; i <= 4; ++i) {
        const qreal y = area.top() + area.height() * i / 4.0;
        p.setPen(QPen(t.border, 1, i == 4 ? Qt::SolidLine : Qt::DashLine));
        p.drawLine(QPointF(area.left(), y), QPointF(area.right(), y));
        if (i < scale.size()) {
            p.setPen(t.muted);
            p.drawText(QRectF(area.right() + 6, y - 8, axisW, 16), Qt::AlignLeft | Qt::AlignVCenter, scale[i]);
        }
    }

    const qreal step = area.width() / qMax(1, m_capacity - 1);
    for (int si = int(m_series.size()) - 1; si >= 0; --si) {
        const Series &s = m_series[si];
        const auto [lo, hi] = ranges[si];
        auto yOf = [&](double v) {
            const double norm = std::clamp((v - lo) / (hi - lo), 0.0, 1.0);
            return area.bottom() - norm * area.height();
        };
        QPainterPath line;
        QPainterPath fill;
        bool pen = false;
        qreal firstX = 0, lastX = 0;
        const int offset = m_capacity - int(s.values.size());
        for (int i = 0; i < s.values.size(); ++i) {
            const double v = s.values[i];
            if (std::isnan(v)) {
                pen = false;
                continue;
            }
            const QPointF pt(area.left() + (offset + i) * step, yOf(v));
            if (pen) {
                line.lineTo(pt);
                fill.lineTo(pt);
            } else {
                line.moveTo(pt);
                if (fill.isEmpty()) {
                    fill.moveTo(pt.x(), area.bottom());
                    firstX = pt.x();
                }
                fill.lineTo(pt);
            }
            lastX = pt.x();
            pen = true;
        }
        if (si == 0 && !fill.isEmpty()) {
            fill.lineTo(lastX, area.bottom());
            fill.lineTo(firstX, area.bottom());
            QLinearGradient g(area.topLeft(), area.bottomLeft());
            QColor c1 = s.color, c2 = s.color;
            c1.setAlpha(t.dark ? 80 : 60);
            c2.setAlpha(0);
            g.setColorAt(0, c1);
            g.setColorAt(1, c2);
            p.fillPath(fill, g);
        }
        p.setPen(QPen(s.color, si == 0 ? 2.0 : 1.5, Qt::SolidLine, Qt::RoundCap, Qt::RoundJoin));
        p.setBrush(Qt::NoBrush);
        p.drawPath(line);
        if (!s.values.isEmpty() && !std::isnan(s.values.last())) {
            const QPointF last(area.left() + (m_capacity - 1) * step, yOf(s.values.last()));
            p.setBrush(s.color);
            p.setPen(QPen(t.surface, 2));
            p.drawEllipse(last, 4, 4);
        }
    }
}
