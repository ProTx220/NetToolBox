#pragma once

#include <QColor>
#include <QList>
#include <QString>
#include <QWidget>

#include <functional>

// Lightweight live line graph (no QtCharts dependency).
// Fixed mode: each series is normalised to its own range, so RSRP (dBm) and SINR (dB) share one plot,
// and the scale on the right belongs to the first series.
// Auto-scale mode: all series share a 0..max scale that follows the data (traffic graphs).
class SignalGraph : public QWidget
{
    Q_OBJECT
public:
    explicit SignalGraph(QWidget *parent = nullptr);

    void addSeries(const QString &name, const QColor &color, double lo, double hi,
                   const QString &unit);
    // NaN = no value for this sample.
    void addSample(const QList<double> &values);
    void clear();

    void setAutoScale(bool on, double minimumTop = 1.0);
    void setValueFormatter(std::function<QString(double)> f) { m_formatter = std::move(f); }
    void setSampleInterval(double seconds) { m_intervalSec = seconds; }
    void setCapacity(int samples) { m_capacity = qMax(2, samples); update(); } // samples across the width

    QSize sizeHint() const override { return {520, 200}; }

protected:
    void paintEvent(QPaintEvent *) override;

private:
    struct Series {
        QString name;
        QColor color;
        double lo;
        double hi;
        QString unit;
        QList<double> values;
    };
    QString valueText(const Series &s, double v) const;
    QString spanText(double seconds) const;

    QList<Series> m_series;
    int m_capacity = 150;
    bool m_autoScale = false;
    double m_autoMinTop = 1.0;
    double m_intervalSec = 2.0;
    std::function<QString(double)> m_formatter;
};
