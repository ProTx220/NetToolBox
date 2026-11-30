#include "Widgets.h"
#include "Icons.h"
#include "Theme.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QProgressBar>
#include <QVBoxLayout>

#include <cmath>

Card::Card(const QString &title, const QString &icon, QWidget *parent)
    : QFrame(parent)
{
    setObjectName(QStringLiteral("Card"));
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(16, 14, 16, 14);
    root->setSpacing(8);

    m_header = new QHBoxLayout;
    m_header->setSpacing(8);
    if (!icon.isEmpty()) {
        auto *ic = new QLabel(this);
        ic->setPixmap(Icons::pixmap(icon, Theme::tokens().muted, 16));
        m_header->addWidget(ic);
    }
    m_title = makeLabel(title, QStringLiteral("CardTitle"), this);
    m_header->addWidget(m_title);
    m_header->addStretch();
    if (title.isEmpty() && icon.isEmpty())
        m_title->hide();
    else
        root->addLayout(m_header);

    m_body = new QVBoxLayout;
    m_body->setSpacing(6);
    root->addLayout(m_body, 1);
}

SignalBars::SignalBars(QWidget *parent)
    : QWidget(parent)
{
    setFixedSize(sizeHint());
}

void SignalBars::setLevel(int level, const QColor &color)
{
    m_level = std::clamp(level, 0, 4);
    m_color = color;
    update();
}

void SignalBars::paintEvent(QPaintEvent *)
{
    QPainter p(this);
    p.setRenderHint(QPainter::Antialiasing);
    const ThemeTokens &t = Theme::tokens();
    const qreal w = 5, gap = 3;
    for (int i = 0; i < 4; ++i) {
        const qreal h = height() * (0.3 + 0.7 * (i + 1) / 4.0);
        const QRectF r(i * (w + gap), height() - h, w, h);
        p.setPen(Qt::NoPen);
        p.setBrush(i < m_level ? m_color : t.borderStrong);
        p.drawRoundedRect(r, 1.5, 1.5);
    }
}

StatusDot::StatusDot(QWidget *parent)
    : QWidget(parent)
    , m_color(Theme::tokens().muted)
{
    setFixedSize(sizeHint());
}

void StatusDot::setColor(const QColor &c)
{
    m_color = c;
    update();
}

void StatusDot::paintEvent(QPaintEvent *)
{
    QPainter p(this);
    p.setRenderHint(QPainter::Antialiasing);
    // A small panel LED: dark bezel ring, the lit body, a soft highlight. No glow.
    const QRectF r = QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5);
    const ThemeTokens &t = Theme::tokens();
    p.setPen(QPen(t.dark ? QColor(0, 0, 0, 160) : QColor(0, 0, 0, 60), 1));
    p.setBrush(m_color);
    p.drawEllipse(r);
    QRadialGradient hl(r.center() - QPointF(r.width() * 0.18, r.height() * 0.22), r.width() * 0.5);
    hl.setColorAt(0, QColor(255, 255, 255, 120));
    hl.setColorAt(1, QColor(255, 255, 255, 0));
    p.setPen(Qt::NoPen);
    p.setBrush(hl);
    p.drawEllipse(r.adjusted(1, 1, -1, -1));
}

MetricCard::MetricCard(const QString &title, const QString &icon, QWidget *parent)
    : Card(title, icon, parent)
{
    m_valueRow = new QHBoxLayout;
    m_valueRow->setSpacing(6);
    m_value = makeLabel(QStringLiteral("—"), QStringLiteral("MetricValue"), this);
    m_unit = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_valueRow->addWidget(m_value, 0, Qt::AlignBottom);
    m_valueRow->addWidget(m_unit, 0, Qt::AlignBottom);
    m_valueRow->addStretch();
    body()->addLayout(m_valueRow);

    m_sub = makeLabel(QString(), QStringLiteral("Muted"), this);
    body()->addWidget(m_sub);

    m_bar = new QProgressBar(this);
    m_bar->setTextVisible(false);
    m_bar->setFixedHeight(4);
    m_bar->setRange(0, 100);
    m_bar->hide();
    body()->addWidget(m_bar);
    body()->addStretch();
    setMinimumWidth(170);
}

void MetricCard::setValue(const QString &value, const QString &unit, const QColor &color)
{
    m_value->setText(value);
    m_unit->setText(unit);
    m_value->setStyleSheet(color.isValid() ? QStringLiteral("color: %1;").arg(Theme::css(color))
                                           : QString());
}

void MetricCard::setSub(const QString &text, const QColor &color)
{
    m_sub->setText(text);
    m_sub->setStyleSheet(color.isValid() ? QStringLiteral("color: %1;").arg(Theme::css(color))
                                         : QString());
}

void MetricCard::setProgress(int percent, const QColor &color)
{
    if (percent < 0) {
        m_bar->hide();
        return;
    }
    m_bar->setValue(std::clamp(percent, 0, 100));
    const QColor c = color.isValid() ? color : Theme::tokens().accent;
    m_bar->setStyleSheet(QStringLiteral("QProgressBar { background: %1; border: none; border-radius: 2px; }"
                                        " QProgressBar::chunk { background: %2; border-radius: 2px; }")
                             .arg(Theme::css(Theme::tokens().border), Theme::css(c)));
    m_bar->show();
}

void MetricCard::setSideWidget(QWidget *w)
{
    m_valueRow->addWidget(w, 0, Qt::AlignBottom | Qt::AlignRight);
}

EmptyState::EmptyState(QWidget *parent)
    : QWidget(parent)
{
    auto *v = new QVBoxLayout(this);
    v->setSpacing(6);
    v->addStretch(2);
    m_icon = new QLabel(this);
    m_icon->setAlignment(Qt::AlignCenter);
    m_title = makeLabel(QString(), QStringLiteral("H2"), this);
    m_title->setAlignment(Qt::AlignCenter);
    m_text = makeLabel(QString(), QStringLiteral("Muted"), this);
    m_text->setAlignment(Qt::AlignCenter);
    m_text->setWordWrap(true);
    m_text->setMinimumWidth(280);
    m_text->setMaximumWidth(460);
    m_text->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Minimum);
    m_text->setTextInteractionFlags(Qt::TextSelectableByMouse);
    auto *textRow = new QHBoxLayout;
    textRow->addStretch();
    textRow->addWidget(m_text);
    textRow->addStretch();
    v->addWidget(m_icon);
    v->addSpacing(4);
    v->addWidget(m_title);
    v->addLayout(textRow);
    v->addStretch(3);
}

void EmptyState::set(const QString &icon, const QString &title, const QString &text, const QColor &tint)
{
    const ThemeTokens &t = Theme::tokens();
    m_icon->setPixmap(Icons::badge(icon, t.surface2, tint.isValid() ? tint : t.muted, 52, 14));
    m_title->setText(title);
    m_text->setText(text);
    m_text->setVisible(!text.isEmpty());
    // Word-wrapped labels under-report their height in stretchy layouts; reserve it explicitly.
    // Use the narrowest width it can get, so the reserved height is always enough.
    m_text->setMinimumHeight(text.isEmpty() ? 0 : m_text->heightForWidth(m_text->minimumWidth()));
}

QLabel *makeLabel(const QString &text, const QString &objectName, QWidget *parent)
{
    auto *l = new QLabel(text, parent);
    if (!objectName.isEmpty())
        l->setObjectName(objectName);
    return l;
}

void setChip(QLabel *chip, const QString &text, const QColor &color)
{
    const QColor c = color.isValid() ? color : Theme::tokens().muted;
    QColor fill = c;
    fill.setAlpha(Theme::tokens().dark ? 46 : 30);
    chip->setText(text);
    chip->setStyleSheet(QStringLiteral("QLabel { color: %1; background: %2; border-radius: 9px;"
                                       " padding: 2px 9px; font-weight: 600; }")
                            .arg(Theme::css(c), Theme::css(fill)));
}

QLabel *makeChip(const QString &text, const QColor &color, QWidget *parent)
{
    auto *l = new QLabel(parent);
    setChip(l, text, color);
    return l;
}

namespace SignalQuality {

Q rsrp(double v)
{
    const ThemeTokens &t = Theme::tokens();
    if (std::isnan(v))
        return {0, QStringLiteral("No signal"), t.muted};
    if (v >= -80)
        return {4, QStringLiteral("Excellent"), t.good};
    if (v >= -90)
        return {3, QStringLiteral("Good"), t.good};
    if (v >= -100)
        return {2, QStringLiteral("Fair"), t.warn};
    return {1, QStringLiteral("Poor"), t.bad};
}

Q sinr(double v)
{
    const ThemeTokens &t = Theme::tokens();
    if (std::isnan(v))
        return {0, QStringLiteral("—"), t.muted};
    if (v >= 20)
        return {4, QStringLiteral("Excellent"), t.good};
    if (v >= 13)
        return {3, QStringLiteral("Good"), t.good};
    if (v >= 0)
        return {2, QStringLiteral("Fair"), t.warn};
    return {1, QStringLiteral("Poor"), t.bad};
}

Q rssi(double v)
{
    const ThemeTokens &t = Theme::tokens();
    if (std::isnan(v))
        return {0, QStringLiteral("—"), t.muted};
    if (v >= -65)
        return {4, QStringLiteral("Excellent"), t.good};
    if (v >= -75)
        return {3, QStringLiteral("Good"), t.good};
    if (v >= -85)
        return {2, QStringLiteral("Fair"), t.warn};
    return {1, QStringLiteral("Poor"), t.bad};
}

} // namespace SignalQuality
