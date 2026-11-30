#include "Icons.h"
#include "Theme.h"

#include <QDir>
#include <QFile>
#include <QHash>
#include <QPainter>
#include <QStandardPaths>
#include <QSvgRenderer>

namespace {
const QHash<QString, const char *> &bodies()
{
    static const QHash<QString, const char *> map{
        {"router", R"(<rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 16.5h.01M10.5 16.5h.01"/><path d="M17 13V8"/><path d="M14.2 6.2a4 4 0 0 1 5.6 0"/><path d="M12.1 4.1a7 7 0 0 1 9.8 0"/>)"},
        {"dashboard", R"(<rect x="3" y="3" width="7.5" height="9" rx="1.5"/><rect x="13.5" y="3" width="7.5" height="5" rx="1.5"/><rect x="13.5" y="11" width="7.5" height="10" rx="1.5"/><rect x="3" y="15" width="7.5" height="6" rx="1.5"/>)"},
        {"network", R"(<rect x="9" y="2.5" width="6" height="5.5" rx="1"/><rect x="2.5" y="16" width="6" height="5.5" rx="1"/><rect x="15.5" y="16" width="6" height="5.5" rx="1"/><path d="M12 8v4M5.5 16v-2a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v2"/>)"},
        {"signal", R"(<path d="M4 20v-3M9 20v-7M14 20V9M19 20V4"/>)"},
        {"wifi", R"(<path d="M2.5 9a14 14 0 0 1 19 0"/><path d="M5.5 12.5a9.5 9.5 0 0 1 13 0"/><path d="M8.7 16a5 5 0 0 1 6.6 0"/><path d="M12 19.5h.01"/>)"},
        {"list", R"(<path d="M9 6h12M9 12h12M9 18h12"/><path d="M4 6h.01M4 12h.01M4 18h.01"/>)"},
        {"pin", R"(<path d="M12 21s-7-6.2-7-11.5a7 7 0 0 1 14 0C19 14.8 12 21 12 21z"/><circle cx="12" cy="9.5" r="2.5"/>)"},
        {"code", R"(<path d="M8 7l-5 5 5 5M16 7l5 5-5 5M14 4l-4 16"/>)"},
        {"terminal", R"(<rect x="2.5" y="4" width="19" height="16" rx="2"/><path d="M7 9.5l3 2.5-3 2.5M13 15h4"/>)"},
        {"power", R"(<path d="M12 3v8"/><path d="M6.4 6.6a8 8 0 1 0 11.2 0"/>)"},
        {"search", R"(<circle cx="11" cy="11" r="6.5"/><path d="M20 20l-4.2-4.2"/>)"},
        {"refresh", R"(<path d="M20 11a8 8 0 0 0-14.6-4.5L4 8"/><path d="M4 3.5V8h4.5"/><path d="M4 13a8 8 0 0 0 14.6 4.5L20 16"/><path d="M20 20.5V16h-4.5"/>)"},
        {"plus", R"(<path d="M12 5v14M5 12h14"/>)"},
        {"trash", R"(<path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/>)"},
        {"radar", R"(<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4.5"/><path d="M12 12l6.4-6.4"/>)"},
        {"log", R"(<rect x="4" y="3" width="16" height="18" rx="2"/><path d="M8 8h8M8 12h8M8 16h5"/>)"},
        {"logout", R"(<path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3"/><path d="M10 17l-5-5 5-5M5 12h11"/>)"},
        {"windows", R"(<rect x="3" y="3" width="13" height="11" rx="1.5"/><path d="M8 18v1.5A1.5 1.5 0 0 0 9.5 21h10a1.5 1.5 0 0 0 1.5-1.5v-8a1.5 1.5 0 0 0-1.5-1.5H19"/>)"},
        {"send", R"(<path d="M4 12l16-8-6 16-2.5-6.5z"/><path d="M11.5 13.5L20 4"/>)"},
        {"bookmark", R"(<path d="M6 3h12v18l-6-4-6 4z"/>)"},
        {"edit", R"(<path d="M4 20h4L19 9l-4-4L4 16z"/><path d="M13.5 6.5l4 4"/>)"},
        {"check", R"(<path d="M5 12.5l4.5 4.5L19 7.5"/>)"},
        {"chevron-down", R"(<path d="M6 9l6 6 6-6"/>)"},
        {"chevron-up", R"(<path d="M6 15l6-6 6 6"/>)"},
        {"chevron-right", R"(<path d="M9 6l6 6-6 6"/>)"},
        {"x", R"(<path d="M6 6l12 12M18 6L6 18"/>)"},
        {"activity", R"(<path d="M3 12h4l3-8 4 16 3-8h4"/>)"},
        {"route", R"(<circle cx="6" cy="19" r="2.5"/><circle cx="18" cy="5" r="2.5"/><path d="M8.5 19H16a3.5 3.5 0 0 0 0-7H8a3.5 3.5 0 0 1 0-7h7.5"/>)"},
        {"globe", R"(<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.7 3.8 5.7 3.8 9s-1.3 6.3-3.8 9c-2.5-2.7-3.8-5.7-3.8-9S9.5 5.7 12 3z"/>)"},
        {"tools", R"(<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/>)"},
        {"message", R"(<path d="M4 5h16a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H9l-5 4v-4H4a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1z"/><path d="M7.5 9.5h9M7.5 13h6"/>)"},
        {"chart", R"(<path d="M4 20h16"/><rect x="5.5" y="11" width="3" height="7" rx=".5"/><rect x="10.5" y="6" width="3" height="12" rx=".5"/><rect x="15.5" y="9" width="3" height="9" rx=".5"/>)"},
        {"stop", R"(<rect x="6" y="6" width="12" height="12" rx="2"/>)"},
        {"cpu", R"(<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx=".5"/><path d="M9 2.5V6M15 2.5V6M9 18v3.5M15 18v3.5M2.5 9H6M2.5 15H6M18 9h3.5M18 15h3.5"/>)"},
        {"clock", R"(<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>)"},
        {"memory", R"(<rect x="3" y="7" width="18" height="10" rx="1.5"/><path d="M7 11v2M11 11v2M15 11v2M7 17v3M17 17v3"/>)"},
        {"plug", R"(<path d="M9 2v5M15 2v5M6 7h12v4a6 6 0 0 1-12 0zM12 17v5"/>)"},
        {"eye", R"(<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>)"},
        {"info", R"(<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>)"},
        {"settings", R"(<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/>)"},
        {"package", R"(<path d="M21 8l-9-5-9 5v8l9 5 9-5z"/><path d="M3 8l9 5 9-5M12 13v8"/><path d="M7.5 5.5l9 5"/>)"},
        {"copy", R"(<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>)"},
        {"download",R"(<path d="M12 4v11M7 10l5 5 5-5M5 20h14"/>)"},
        {"upload", R"(<path d="M12 20V9M7 14l5-5 5 5M5 4h14"/>)"},
        {"maximize",R"(<rect x="5" y="5" width="14" height="14" rx="2"/>)"},
        {"restore", R"(<rect x="4" y="9" width="11" height="11" rx="2"/><path d="M9 9V6a2 2 0 0 1 2-2h7a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2h-3"/>)"},
        {"tile", R"(<rect x="3" y="3" width="8" height="8" rx="1.5"/><rect x="13" y="3" width="8" height="8" rx="1.5"/><rect x="3" y="13" width="8" height="8" rx="1.5"/><rect x="13" y="13" width="8" height="8" rx="1.5"/>)"},
        {"cascade", R"(<rect x="3" y="3" width="12" height="9" rx="1.5"/><rect x="9" y="12" width="12" height="9" rx="1.5"/><path d="M6 12v3a1.5 1.5 0 0 0 1.5 1.5H9"/>)"},
        {"tabs", R"(<rect x="3" y="5" width="18" height="15" rx="2"/><path d="M3 10h18M9 5v5"/>)"},
        {"gauge",R"(<path d="M4.5 18a9 9 0 1 1 15 0"/><path d="M12 13.5l4-5"/><circle cx="12" cy="14" r="1.2"/>)"},
        {"dot",R"(<circle cx="12" cy="12" r="3" stroke-width="5"/>)"},
        {"archive",R"(<rect x="3" y="4" width="18" height="5" rx="1"/><path d="M5 9v10a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V9"/><path d="M10 13h4"/>)"},
        {"chip",R"(<rect x="5" y="5" width="14" height="14" rx="2"/><path d="M9 9h6v6H9z"/><path d="M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3"/>)"},
        {"shield",R"(<path d="M12 3l8 3v6c0 4.5-3.4 8.2-8 9-4.6-.8-8-4.5-8-9V6z"/><path d="M8.5 12l2.5 2.5 4.5-5"/>)"},
        {"sim",R"(<path d="M6 3h8l4 4v14H6z"/><rect x="9" y="11" width="6" height="6" rx="1"/>)"},
        {"satellite",R"(<path d="M4 10a8 8 0 0 0 10 10z"/><path d="M9 15l4-4"/><circle cx="14" cy="10" r="1.2"/><path d="M15 3a6 6 0 0 1 6 6M15 6.5a2.5 2.5 0 0 1 2.5 2.5"/><path d="M8 20h7"/>)"},
    };
    return map;
}

QByteArray svgFor(const QString &name, const QColor &color)
{
    const char *body = bodies().value(name, bodies().value(QStringLiteral("info")));
    return QStringLiteral(R"(<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="%1" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">%2</svg>)")
        .arg(color.name(), QString::fromUtf8(body))
        .toUtf8();
}
} // namespace

namespace Icons {

QPixmap pixmap(const QString &name, const QColor &color, int size, qreal dpr)
{
    QSvgRenderer renderer(svgFor(name, color));
    QPixmap pm(QSize(size, size) * dpr);
    pm.fill(Qt::transparent);
    QPainter p(&pm);
    p.setRenderHint(QPainter::Antialiasing);
    renderer.render(&p, QRectF(0, 0, size * dpr, size * dpr));
    p.end();
    pm.setDevicePixelRatio(dpr);
    return pm;
}

QIcon get(const QString &name, const QColor &color)
{
    const ThemeTokens &t = Theme::tokens();
    const QColor normal = color.isValid() ? color : t.text;
    QIcon icon;
    for (int s : {16, 18, 20, 24, 32}) {
        icon.addPixmap(pixmap(name, normal, s), QIcon::Normal);
        icon.addPixmap(pixmap(name, normal == t.muted ? t.text : normal, s), QIcon::Selected);
        icon.addPixmap(pixmap(name, t.muted, s), QIcon::Disabled);
    }
    return icon;
}

QPixmap badge(const QString &name, const QColor &bg, const QColor &fg, int size, int radius)
{
    const qreal dpr = 2.0;
    QPixmap pm(QSize(size, size) * dpr);
    pm.fill(Qt::transparent);
    QPainter p(&pm);
    p.setRenderHint(QPainter::Antialiasing);
    p.scale(dpr, dpr);
    p.setPen(Qt::NoPen);
    p.setBrush(bg);
    p.drawRoundedRect(QRectF(0, 0, size, size), radius, radius);
    const int inner = qRound(size * 0.56);
    const QPixmap ic = pixmap(name, fg, inner, dpr);
    p.drawPixmap(QPointF((size - inner) / 2.0, (size - inner) / 2.0), ic);
    p.end();
    pm.setDevicePixelRatio(dpr);
    return pm;
}

QString file(const QString &name, const QColor &color)
{
    const QString dir = QStandardPaths::writableLocation(QStandardPaths::TempLocation)
                        + QStringLiteral("/teltobox-icons");
    QDir().mkpath(dir);
    const QString path = QStringLiteral("%1/%2-%3.svg").arg(dir, name, color.name().mid(1));
    if (!QFile::exists(path)) {
        QFile f(path);
        if (f.open(QIODevice::WriteOnly))
            f.write(svgFor(name, color));
    }
    return path;
}

QPixmap brandMark(int size, const QColor &color, qreal dpr)
{
    // TeltoBox "Port T": a rounded tile with an Ethernet-port-shaped T cut out of it.
    // Below 32 px the simpler cut (no chamfers) keeps the counter open.
    static const char *kLarge =
        "M64 16h128a48 48 0 0 1 48 48v128a48 48 0 0 1-48 48H64a48 48 0 0 1-48-48V64a48 48 0 0 1 48-48Z"
        "M60 66h136v62l-10 10h-30v52h-56v-52H70l-10-10Z";
    static const char *kSmall =
        "M56 16h144a40 40 0 0 1 40 40v144a40 40 0 0 1-40 40H56a40 40 0 0 1-40-40V56a40 40 0 0 1 40-40Z"
        "M56 60h144v76h-40v60H96v-60H56Z";
    const QByteArray svg = QByteArrayLiteral("<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 256 256\">"
                                             "<path fill=\"") + color.name().toLatin1()
                           + QByteArrayLiteral("\" fill-rule=\"evenodd\" d=\"") + (size <= 32 ? kSmall : kLarge)
                           + QByteArrayLiteral("\"/></svg>");
    QPixmap pm(qRound(size * dpr), qRound(size * dpr));
    pm.fill(Qt::transparent);
    QSvgRenderer r(svg);
    QPainter p(&pm);
    p.setRenderHint(QPainter::Antialiasing);
    r.render(&p);
    p.end();
    pm.setDevicePixelRatio(dpr);
    return pm;
}

QIcon appIcon()
{
    QIcon icon;
    for (int s : {16, 24, 32, 48, 64, 128, 256})
        icon.addPixmap(brandMark(s, brandColor(), 1.0));
    return icon;
}

QColor brandColor()
{
    return QColor(0x1F, 0xA2, 0xB3);
}

} // namespace Icons
