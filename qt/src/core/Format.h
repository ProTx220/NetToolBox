#pragma once

#include <QDateTime>
#include <QJsonValue>
#include <QString>
#include <QVariant>

namespace Format {

QString bytes(double b);                 // 1.2 GB
QString bitrate(double bitsPerSecond);   // 12.4 Mbit/s
QString duration(qint64 seconds);        // 3d 4h 12m
QString relative(const QDateTime &when); // 5 min ago
QString humanizeKey(const QString &key); // "rx_bytes" -> "Rx bytes", "a.b" -> "A · B"

enum class Tone { Normal, Good, Muted, Bad, Warn };

struct Cell {
    QString text;
    QVariant sort;
    Qt::Alignment align = Qt::AlignLeft | Qt::AlignVCenter;
    Tone tone = Tone::Normal;
};

// Display formatting for a JSON value based on its key name
// (bytes, uptime/expires seconds, booleans, states).
Cell cell(const QString &key, const QJsonValue &v);

} // namespace Format
