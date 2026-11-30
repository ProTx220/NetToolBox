#include "ConfigSnapshot.h"
#include "RutosClient.h"

#include "core/JsonUtil.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QJsonArray>
#include <QJsonDocument>
#include <QMap>
#include <QRegularExpression>
#include <QSaveFile>
#include <QSet>
#include <QStandardPaths>

#include <algorithm>

namespace ConfigSnapshot {

namespace {
constexpr int kFormat = 1;
constexpr int kParallel = 4;

QString safe(QString s)
{
    static const QRegularExpression bad(QStringLiteral(R"([^\w\-.]+)"));
    s.replace(bad, QStringLiteral("_"));
    return s.isEmpty() ? QStringLiteral("router") : s;
}

QString valueText(const QJsonValue &v)
{
    if (v.isUndefined())
        return {};
    if (v.isNull())
        return QStringLiteral("null");
    if (v.isArray())
        return QString::fromUtf8(QJsonDocument(v.toArray()).toJson(QJsonDocument::Compact));
    if (v.isObject())
        return QString::fromUtf8(QJsonDocument(v.toObject()).toJson(QJsonDocument::Compact));
    return JsonUtil::text(v);
}

// Entries of a list by a stable key: "id" (RutOS config section), else name-like fields, else index.
QMap<QString, QJsonObject> entries(const QJsonValue &data, QHash<QString, QString> *labels)
{
    QMap<QString, QJsonObject> out;
    if (data.isObject()) {
        out.insert(QString(), data.toObject());
        return out;
    }
    const QJsonArray a = data.toArray();
    for (qsizetype i = 0; i < a.size(); ++i) {
        const QJsonObject o = a.at(i).toObject();
        QString key = o.value(u"id").toString();
        if (key.isEmpty())
            key = QStringLiteral("#%1").arg(i + 1);
        QString label = key;
        for (const char *n : {"name", "description", "ifname", "interface", "title"}) {
            const QString v = JsonUtil::text(o.value(QLatin1String(n)));
            if (!v.isEmpty() && v != key) {
                label = QStringLiteral("%1 (%2)").arg(v, key);
                break;
            }
        }
        out.insert(key, o);
        if (labels)
            labels->insert(key, label);
    }
    return out;
}

QMap<QString, QJsonValue> fields(const QJsonObject &o)
{
    QList<QPair<QString, QJsonValue>> flat;
    JsonUtil::flatten(o, QString(), flat, 6);
    QMap<QString, QJsonValue> out;
    for (const auto &[k, v] : flat)
        out.insert(k, v);
    return out;
}
} // namespace

bool isSecretKey(const QString &key)
{
    static const QRegularExpression re(QStringLiteral("pass|psk|secret|token|private|(^|[._])key($|[._])|wpa_key|auth_key"),
                                       QRegularExpression::CaseInsensitiveOption);
    return re.match(key).hasMatch();
}

const Section *Snapshot::section(const QString &path) const
{
    for (const Section &s : sections)
        if (s.path == path)
            return &s;
    return nullptr;
}

QJsonObject toJson(const Snapshot &s)
{
    QJsonArray secs;
    for (const Section &sec : s.sections)
        secs.append(QJsonObject{{"path", sec.path}, {"menu", QJsonArray::fromStringList(sec.menu)}, {"title", sec.title},
                                {"data", sec.data}});
    QJsonObject errors;
    for (auto it = s.errors.begin(); it != s.errors.end(); ++it)
        errors.insert(it.key(), it.value());
    return {{"teltobox-snapshot", kFormat},
            {"name", s.name},
            {"address", s.address},
            {"model", s.model},
            {"firmware", s.firmware},
            {"spec", s.spec},
            {"taken", s.taken.toString(Qt::ISODate)},
            {"sections", secs},
            {"missing", QJsonArray::fromStringList(s.missing)},
            {"errors", errors}};
}

Snapshot fromJson(const QJsonObject &o, QString *error)
{
    Snapshot s;
    if (o.value(u"teltobox-snapshot").toInt() != kFormat) {
        if (error)
            *error = QObject::tr("Not a TeltoBox configuration snapshot");
        return s;
    }
    s.name = o.value(u"name").toString();
    s.address = o.value(u"address").toString();
    s.model = o.value(u"model").toString();
    s.firmware = o.value(u"firmware").toString();
    s.spec = o.value(u"spec").toString();
    s.taken = QDateTime::fromString(o.value(u"taken").toString(), Qt::ISODate);
    for (const QJsonValue &v : o.value(u"sections").toArray()) {
        const QJsonObject so = v.toObject();
        Section sec;
        sec.path = so.value(u"path").toString();
        for (const QJsonValue &m : so.value(u"menu").toArray())
            sec.menu << m.toString();
        sec.title = so.value(u"title").toString();
        sec.data = so.value(u"data");
        s.sections << sec;
    }
    for (const QJsonValue &m : o.value(u"missing").toArray())
        s.missing << m.toString();
    const QJsonObject errors = o.value(u"errors").toObject();
    for (auto it = errors.begin(); it != errors.end(); ++it)
        s.errors.insert(it.key(), it.value().toString());
    if (!s.taken.isValid() && error)
        *error = QObject::tr("The snapshot has no date");
    return s;
}

bool save(Snapshot &s, const QString &path, QString *error)
{
    QDir().mkpath(QFileInfo(path).absolutePath());
    QSaveFile f(path);
    if (!f.open(QIODevice::WriteOnly)) {
        if (error)
            *error = f.errorString();
        return false;
    }
    f.write(QJsonDocument(toJson(s)).toJson(QJsonDocument::Indented));
    if (!f.commit()) {
        if (error)
            *error = f.errorString();
        return false;
    }
    s.file = path;
    return true;
}

Snapshot load(const QString &path, QString *error)
{
    QFile f(path);
    if (!f.open(QIODevice::ReadOnly)) {
        if (error)
            *error = f.errorString();
        return {};
    }
    QJsonParseError pe{};
    const QJsonDocument doc = QJsonDocument::fromJson(f.readAll(), &pe);
    if (!doc.isObject()) {
        if (error)
            *error = pe.errorString();
        return {};
    }
    Snapshot s = fromJson(doc.object(), error);
    s.file = path;
    return s;
}

QString folderFor(const QString &deviceKey)
{
    return QStandardPaths::writableLocation(QStandardPaths::AppDataLocation) + QStringLiteral("/snapshots/") + safe(deviceKey);
}

QString fileNameFor(const Snapshot &s)
{
    return QStringLiteral("%1_%2.json").arg(safe(s.model.isEmpty() ? QStringLiteral("router") : s.model),
                                            s.taken.toString(QStringLiteral("yyyy-MM-dd_HHmmss")));
}

QList<Snapshot> list(const QString &deviceKey)
{
    QList<Snapshot> out;
    const QDir dir(folderFor(deviceKey));
    for (const QFileInfo &fi : dir.entryInfoList({QStringLiteral("*.json")}, QDir::Files)) {
        Snapshot s = load(fi.absoluteFilePath());
        if (s.isValid())
            out << s;
    }
    std::sort(out.begin(), out.end(), [](const Snapshot &a, const Snapshot &b) { return a.taken > b.taken; });
    return out;
}

QList<Change> diff(const Snapshot &a, const Snapshot &b)
{
    QList<Change> out;
    QStringList paths;
    QHash<QString, QStringList> menus;
    for (const Section &s : a.sections) {
        paths << s.path;
        menus.insert(s.path, s.menu);
    }
    for (const Section &s : b.sections)
        if (!menus.contains(s.path)) {
            paths << s.path;
            menus.insert(s.path, s.menu);
        }
    std::sort(paths.begin(), paths.end(), [&menus](const QString &x, const QString &y) {
        const QString mx = menus.value(x).join(u'/'), my = menus.value(y).join(u'/');
        return mx != my ? mx < my : x < y;
    });

    for (const QString &path : std::as_const(paths)) {
        const Section *sa = a.section(path);
        const Section *sb = b.section(path);
        const QStringList menu = menus.value(path);
        if (!sa || !sb) {
            Change c;
            c.kind = sa ? Change::Removed : Change::Added;
            c.menu = menu;
            c.path = path;
            c.before = sa ? QObject::tr("page present") : QString();
            c.after = sb ? QObject::tr("page present") : QString();
            out << c;
            continue;
        }
        QHash<QString, QString> labels;
        const auto ea = entries(sa->data, &labels);
        const auto eb = entries(sb->data, &labels);
        QStringList keys = ea.keys();
        for (const QString &k : eb.keys())
            if (!ea.contains(k))
                keys << k;
        for (const QString &k : std::as_const(keys)) {
            const QString itemLabel = labels.value(k, k);
            if (!eb.contains(k) || !ea.contains(k)) {
                Change c;
                c.kind = eb.contains(k) ? Change::Added : Change::Removed;
                c.menu = menu;
                c.path = path;
                c.item = itemLabel;
                c.itemId = k;
                c.entry = ea.contains(k) ? ea.value(k) : eb.value(k);
                c.before = ea.contains(k) ? QObject::tr("entry present") : QString();
                c.after = eb.contains(k) ? QObject::tr("entry present") : QString();
                out << c;
                continue;
            }
            const auto fa = fields(ea.value(k));
            const auto fb = fields(eb.value(k));
            QStringList fkeys = fa.keys();
            for (const QString &f : fb.keys())
                if (!fa.contains(f))
                    fkeys << f;
            for (const QString &f : std::as_const(fkeys)) {
                const QString va = valueText(fa.value(f)), vb = valueText(fb.value(f));
                if (fa.contains(f) == fb.contains(f) && va == vb)
                    continue;
                Change c;
                c.kind = !fa.contains(f) ? Change::Added : !fb.contains(f) ? Change::Removed : Change::Changed;
                c.menu = menu;
                c.path = path;
                c.item = k.isEmpty() ? QString() : itemLabel;
                c.itemId = k;
                c.beforeJson = fa.contains(f) ? fa.value(f) : QJsonValue(QJsonValue::Undefined);
                c.afterJson = fb.contains(f) ? fb.value(f) : QJsonValue(QJsonValue::Undefined);
                c.field = f;
                c.secret = isSecretKey(f);
                c.before = c.secret && fa.contains(f) ? QStringLiteral("•••") : va;
                c.after = c.secret && fb.contains(f) ? QStringLiteral("•••") : vb;
                out << c;
            }
        }
    }
    return out;
}

// --- Restore --------------------------------------------------------------------------------

namespace {
const SpecEndpoint *endpointOf(const ApiSpec &spec, const QString &path)
{
    const int i = spec.endpointIndex(path);
    return i < 0 ? nullptr : &spec.endpoints().at(i);
}

QString itemUrl(const SpecEndpoint &ep, const QString &id)
{
    // Last {param} of the item path is the entry id.
    QString p = ep.itemPath;
    const qsizetype open = p.lastIndexOf(u'{');
    const qsizetype close = p.indexOf(u'}', open);
    if (open >= 0 && close > open)
        p.replace(open, close - open + 1, id);
    return QStringLiteral("/api") + p;
}

bool readOnlyField(const ApiSpec &spec, const SpecEndpoint &ep, const QString &key)
{
    const QString top = key.section(u'.', 0, 0);
    for (const SpecField &f : spec.fields(spec.itemSchema(ep)))
        if (f.key == top)
            return f.readOnly;
    return false;
}

// "a.b.c" = v inside `o`.
void setPath(QJsonObject &o, const QStringList &parts, const QJsonValue &v)
{
    if (parts.size() == 1) {
        o.insert(parts.first(), v);
        return;
    }
    QJsonObject child = o.value(parts.first()).toObject();
    setPath(child, parts.mid(1), v);
    o.insert(parts.first(), child);
}

QString stepTitle(const Change &c)
{
    QStringList t{c.menu.join(QStringLiteral(" › "))};
    if (!c.item.isEmpty())
        t << c.item;
    return t.join(QStringLiteral(": "));
}
} // namespace

QString restoreBlocker(const ApiSpec &spec, const Change &c)
{
    const SpecEndpoint *ep = endpointOf(spec, c.path);
    if (!ep)
        return QObject::tr("page not in this router's API");
    const bool collection = ep->kind == SpecEndpoint::Collection;
    if (c.item.isEmpty() && c.field.isEmpty())
        return QObject::tr("a whole page appeared or went away (a package was installed or removed)");
    if (c.field.isEmpty()) {
        // Whole entry: re-create (was in the snapshot) or delete (new since).
        if (c.kind == Change::Removed && !ep->methods.contains(QLatin1String("POST")))
            return QObject::tr("entries can't be added on this page");
        if (c.kind == Change::Added && !ep->methods.contains(QLatin1String("DELETE"))
            && !ep->itemMethods.contains(QLatin1String("DELETE")))
            return QObject::tr("entries can't be deleted on this page");
        if (c.kind == Change::Added && c.itemId.startsWith(u'#'))
            return QObject::tr("the entry has no id");
        return {};
    }
    if (c.secret)
        return QObject::tr("passwords and keys are not restored: set them by hand");
    if (c.field == QLatin1String("id"))
        return QObject::tr("ids can't be changed");
    static const QRegularExpression index(QStringLiteral(R"((^|\.)\d+(\.|$))"));
    if (index.match(c.field).hasMatch())
        return QObject::tr("inside a list of values: change it on the page");
    if (c.kind == Change::Added)
        return QObject::tr("the field didn't exist then: nothing to put back");
    if (collection && c.itemId.startsWith(u'#'))
        return QObject::tr("the entry has no id");
    if (readOnlyField(spec, *ep, c.field))
        return QObject::tr("read-only field");
    const bool canPut = ep->methods.contains(QLatin1String("PUT")) || ep->itemMethods.contains(QLatin1String("PUT"));
    if (!canPut)
        return QObject::tr("this page can't be changed through the API");
    return {};
}

QList<RestoreStep> planRestore(const ApiSpec &spec, const QList<Change> &changes, const QList<int> &chosen,
                               QStringList *skipped)
{
    QList<RestoreStep> steps;
    QMap<QString, int> fieldSteps; // path|itemId -> step index
    for (int idx : chosen) {
        if (idx < 0 || idx >= changes.size())
            continue;
        const Change &c = changes.at(idx);
        const QString why = restoreBlocker(spec, c);
        if (!why.isEmpty()) {
            if (skipped)
                skipped->append(QStringLiteral("%1%2: %3")
                                    .arg(stepTitle(c), c.field.isEmpty() ? QString() : QStringLiteral(" · ") + c.field, why));
            continue;
        }
        const SpecEndpoint &ep = *endpointOf(spec, c.path);
        const QString base = QStringLiteral("/api") + ep.path;

        if (c.field.isEmpty()) {
            RestoreStep s;
            s.changes << idx;
            if (c.kind == Change::Removed) { // in the snapshot, gone now: create it again
                QJsonObject data = c.entry;
                data.remove(QStringLiteral("id"));
                for (const QString &k : data.keys())
                    if (isSecretKey(k) || readOnlyField(spec, ep, k))
                        data.remove(k);
                s.title = QObject::tr("Add back %1").arg(stepTitle(c));
                s.method = "POST";
                s.url = base;
                s.body = QJsonObject{{"data", data}};
            } else { // new since the snapshot: delete it
                s.title = QObject::tr("Delete %1").arg(stepTitle(c));
                s.method = "DELETE";
                if (ep.methods.contains(QLatin1String("DELETE"))) {
                    s.url = base;
                    s.body = QJsonObject{{"data", QJsonArray{c.itemId}}};
                } else {
                    s.url = itemUrl(ep, c.itemId);
                }
            }
            steps << s;
            continue;
        }

        // Field values: one request per entry (or per single-settings page).
        const QString key = c.path + u'|' + c.itemId;
        int si = fieldSteps.value(key, -1);
        if (si < 0) {
            RestoreStep s;
            s.title = QObject::tr("Restore %1").arg(stepTitle(c));
            s.method = "PUT";
            s.body = QJsonObject{{"data", QJsonObject{}}};
            if (c.itemId.isEmpty())
                s.url = base;
            else if (!ep.itemPath.isEmpty() && ep.itemMethods.contains(QLatin1String("PUT")))
                s.url = itemUrl(ep, c.itemId);
            else
                s.url = base; // bulk form: {"data": [{"id": ..., ...}]}
            si = int(steps.size());
            steps << s;
            fieldSteps.insert(key, si);
        }
        RestoreStep &s = steps[si];
        s.changes << idx;
        QJsonObject body = s.body.toObject();
        const bool bulk = !c.itemId.isEmpty() && s.url == base;
        QJsonObject data = bulk ? body.value(u"data").toArray().at(0).toObject() : body.value(u"data").toObject();
        setPath(data, c.field.split(u'.'), c.beforeJson);
        if (bulk) {
            data.insert(QStringLiteral("id"), c.itemId);
            body.insert(QStringLiteral("data"), QJsonArray{data});
        } else {
            body.insert(QStringLiteral("data"), data);
        }
        s.body = body;
    }
    return steps;
}

Restorer::Restorer(RutosClient *client, const QList<RestoreStep> &steps, QObject *parent)
    : QObject(parent)
    , m_client(client)
    , m_steps(steps)
{
}

void Restorer::start()
{
    m_index = 0;
    m_ok = 0;
    m_failures.clear();
    next();
}

void Restorer::next()
{
    if (m_index >= m_steps.size()) {
        emit finished(m_ok, int(m_failures.size()));
        return;
    }
    const int i = m_index++;
    const RestoreStep &s = m_steps.at(i);
    m_client->request(s.method, s.url, s.body, this, [this, i](const ApiResult &r) {
        if (r.ok) {
            ++m_ok;
        } else {
            m_failures << QStringLiteral("%1: %2").arg(m_steps.at(i).title, r.error);
        }
        emit stepDone(i, r.ok, r.error);
        next();
    });
}

// --- Collector ------------------------------------------------------------------------------

Collector::Collector(RutosClient *client, QSharedPointer<ApiSpec> spec, const QString &model, QObject *parent)
    : QObject(parent)
    , m_client(client)
    , m_spec(spec)
{
    m_snap.model = model;
}

QList<SpecEndpoint> Collector::endpoints(const ApiSpec &spec, const QString &model)
{
    QList<SpecEndpoint> out;
    for (const SpecEndpoint &ep : spec.endpoints()) {
        if (ep.hidden || ep.menu.isEmpty() || !ep.pathParams.isEmpty() || !spec.supports(ep, model))
            continue;
        if (ep.kind != SpecEndpoint::Collection && ep.kind != SpecEndpoint::Single)
            continue;
        if (!ep.methods.contains(QLatin1String("GET")))
            continue;
        out << ep;
    }
    return out;
}

void Collector::start()
{
    if (m_running || !m_spec)
        return;
    m_running = true;
    m_cancelled = false;
    m_todo = endpoints(*m_spec, m_snap.model);
    m_snap.sections.clear();
    m_snap.missing.clear();
    m_snap.errors.clear();
    m_snap.spec = m_spec->sourceName;
    m_snap.taken = QDateTime::currentDateTime();
    m_index = m_done = m_active = 0;
    emit progress(0, int(m_todo.size()));
    if (m_todo.isEmpty()) {
        m_running = false;
        emit finished(false, tr("No settings pages for %1 in the API specification").arg(m_snap.model));
        return;
    }
    for (int i = 0; i < kParallel; ++i)
        next();
}

void Collector::cancel()
{
    m_cancelled = true;
}

void Collector::next()
{
    if (m_cancelled) {
        if (m_active == 0 && m_running) {
            m_running = false;
            emit finished(false, tr("Cancelled"));
        }
        return;
    }
    if (m_index >= m_todo.size()) {
        if (m_active == 0 && m_running) {
            m_running = false;
            std::sort(m_snap.sections.begin(), m_snap.sections.end(), [](const Section &x, const Section &y) {
                const QString mx = x.menu.join(u'/'), my = y.menu.join(u'/');
                return mx != my ? mx < my : x.path < y.path;
            });
            emit finished(true, QString());
        }
        return;
    }
    const SpecEndpoint ep = m_todo.at(m_index++);
    ++m_active;
    m_client->get(QStringLiteral("/api") + ep.path, this, [this, ep](const ApiResult &r) {
        --m_active;
        ++m_done;
        if (r.ok) {
            m_snap.sections << Section{ep.path, ep.menu, ep.summary, r.data};
        } else if (r.errorCode == 122 || r.httpStatus == 404 || r.httpStatus == 501) {
            m_snap.missing << ep.path;
        } else {
            m_snap.errors.insert(ep.path, r.error);
        }
        emit progress(m_done, int(m_todo.size()));
        next();
    });
}

} // namespace ConfigSnapshot
