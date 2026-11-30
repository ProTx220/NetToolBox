#pragma once

#include <QColor>
#include <QIcon>
#include <QPixmap>
#include <QString>

// Built-in line icon set (24x24 SVG, stroked), tinted at runtime to match the theme.
namespace Icons {
// Normal = color (default: theme text), Selected = accent, Disabled = muted.
QIcon get(const QString &name, const QColor &color = {});
QPixmap pixmap(const QString &name, const QColor &color, int size, qreal dpr = 2.0);
// Icon drawn on a rounded square (avatars, app logo).
QPixmap badge(const QString &name, const QColor &bg, const QColor &fg, int size, int radius);
// SVG file on disk (for style sheet url()).
QString file(const QString &name, const QColor &color);
// TeltoBox mark ("Port T") in one colour; the app icon is the mark in brandColor().
QPixmap brandMark(int size, const QColor &color, qreal dpr = 2.0);
QColor brandColor();
QIcon appIcon();
} // namespace Icons
