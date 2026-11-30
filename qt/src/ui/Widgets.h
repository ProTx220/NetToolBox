#pragma once

#include <QColor>
#include <QFrame>
#include <QString>

class QHBoxLayout;
class QLabel;
class QProgressBar;
class QVBoxLayout;

// Rounded panel with an optional caption row.
class Card : public QFrame
{
    Q_OBJECT
public:
    explicit Card(const QString &title = {}, const QString &icon = {}, QWidget *parent = nullptr);
    QVBoxLayout *body() const { return m_body; }
    QHBoxLayout *header() const { return m_header; }
    QLabel *titleLabel() const { return m_title; }

private:
    QVBoxLayout *m_body = nullptr;
    QHBoxLayout *m_header = nullptr;
    QLabel *m_title = nullptr;
};

// 4-bar signal meter.
class SignalBars : public QWidget
{
    Q_OBJECT
public:
    explicit SignalBars(QWidget *parent = nullptr);
    void setLevel(int level, const QColor &color); // 0..4
    QSize sizeHint() const override { return {30, 22}; }

protected:
    void paintEvent(QPaintEvent *) override;

private:
    int m_level = 0;
    QColor m_color;
};

// Small coloured circle (online / offline / up / down).
class StatusDot : public QWidget
{
    Q_OBJECT
public:
    explicit StatusDot(QWidget *parent = nullptr);
    void setColor(const QColor &c);
    QSize sizeHint() const override { return {10, 10}; }

protected:
    void paintEvent(QPaintEvent *) override;

private:
    QColor m_color;
};

// Card with caption, big value + unit, a sub line and an optional thin progress bar.
class MetricCard : public Card
{
    Q_OBJECT
public:
    MetricCard(const QString &title, const QString &icon, QWidget *parent = nullptr);
    void setValue(const QString &value, const QString &unit = {}, const QColor &color = {});
    void setSub(const QString &text, const QColor &color = {});
    void setProgress(int percent, const QColor &color = {}); // < 0 hides the bar
    void setSideWidget(QWidget *w);

private:
    QLabel *m_value = nullptr;
    QLabel *m_unit = nullptr;
    QLabel *m_sub = nullptr;
    QProgressBar *m_bar = nullptr;
    QHBoxLayout *m_valueRow = nullptr;
};

// Centered icon + title + explanation, for empty lists and unavailable data.
class EmptyState : public QWidget
{
    Q_OBJECT
public:
    explicit EmptyState(QWidget *parent = nullptr);
    void set(const QString &icon, const QString &title, const QString &text, const QColor &tint = {});

private:
    QLabel *m_icon = nullptr;
    QLabel *m_title = nullptr;
    QLabel *m_text = nullptr;
};

QLabel *makeLabel(const QString &text, const QString &objectName, QWidget *parent = nullptr);
// Pill-shaped label; empty color = muted.
QLabel *makeChip(const QString &text, const QColor &color = {}, QWidget *parent = nullptr);
void setChip(QLabel *chip, const QString &text, const QColor &color = {});

namespace SignalQuality {
struct Q {
    int level;     // 0..4
    QString text;  // Excellent / Good / Fair / Poor / No signal
    QColor color;
};
Q rsrp(double dbm);
Q sinr(double db);
Q rssi(double dbm);
} // namespace SignalQuality
