#include "RutosClient.h"
#include "Endpoints.h"

#include <QElapsedTimer>
#include <QFile>
#include <QFileInfo>
#include <QHttpMultiPart>
#include <QRegularExpression>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLoggingCategory>
#include <QNetworkProxy>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QUrlQuery>
#if QT_CONFIG(ssl)
#include <QSslError>
#endif

#include <utility>

// Enable with QT_LOGGING_RULES="teltobox.api.debug=true" (and TELTOBOX_LOG=<file> for a file).
Q_LOGGING_CATEGORY(lcApi, "teltobox.api", QtWarningMsg)

namespace {
QByteArray toBody(const QJsonValue &v)
{
    if (v.isObject())
        return QJsonDocument(v.toObject()).toJson(QJsonDocument::Compact);
    if (v.isArray())
        return QJsonDocument(v.toArray()).toJson(QJsonDocument::Compact);
    if (v.isString())
        return v.toString().toUtf8();
    return {};
}

bool isAuthFailure(const ApiResult &r)
{
    // 401 or RutOS "Missing bearer token" / "Unauthorized access".
    return r.httpStatus == 401 || r.errorCode == 120 || r.errorCode == 121;
}
} // namespace

RutosClient::RutosClient(QObject *parent)
    : QObject(parent)
{
    // Routers are managed on the local network: never go through a system proxy
    // (and never wait for WPAD proxy auto-detection, which can stall for tens of seconds).
    m_nam.setProxy(QNetworkProxy::NoProxy);
}

void RutosClient::setBaseUrl(const QUrl &url)
{
    m_base = url;
    m_token.clear();
}

void RutosClient::setCredentials(const QString &user, const QString &password)
{
    m_user = user;
    m_pass = password;
    m_token.clear();
}

bool RutosClient::hasSession() const
{
    return !m_token.isEmpty() && !m_tokenDeadline.hasExpired();
}

RutosClient::Callback RutosClient::guarded(QObject *context, Callback cb)
{
    if (!context)
        return cb;
    QPointer<QObject> guard(context);
    return [guard, cb = std::move(cb)](const ApiResult &r) {
        if (guard && cb)
            cb(r);
    };
}

void RutosClient::login(QObject *context, Callback cb)
{
    m_token.clear();
    m_loginWaiters.append(guarded(context, std::move(cb)));
    if (!m_loginInFlight)
        doLogin();
}

void RutosClient::logout()
{
    if (!hasSession())
        return;
    QNetworkReply *r = rawRequest("POST", Endpoints::Logout, {}, true);
    connect(r, &QNetworkReply::finished, r, &QObject::deleteLater);
    m_token.clear();
    emit sessionChanged(false);
}

void RutosClient::get(const QString &path, QObject *context, Callback cb)
{
    request("GET", path, QJsonValue::Undefined, context, std::move(cb));
}

void RutosClient::post(const QString &path, const QJsonValue &body, QObject *context, Callback cb)
{
    request("POST", path, body, context, std::move(cb));
}

void RutosClient::request(const QByteArray &method, const QString &path, const QJsonValue &body,
                          QObject *context, Callback cb)
{
    const QByteArray m = method.toUpper();
    const QByteArray payload = toBody(body);
    send(m, path, [this, m, path, payload] { return rawRequest(m, path, payload, true); },
         guarded(context, std::move(cb)), false);
}

void RutosClient::upload(const QString &path, const QHash<QString, QString> &fields, const QString &fileField,
                         const QString &filePath, QObject *context, Callback cb, Progress progress)
{
    QPointer<QObject> ctx(context);
    auto maker = [this, path, fields, fileField, filePath, ctx, progress]() -> QNetworkReply * {
        auto *multi = new QHttpMultiPart(QHttpMultiPart::FormDataType);
        for (auto it = fields.begin(); it != fields.end(); ++it) {
            QHttpPart part;
            part.setHeader(QNetworkRequest::ContentDispositionHeader,
                           QStringLiteral("form-data; name=\"%1\"").arg(it.key()));
            part.setBody(it.value().toUtf8());
            multi->append(part);
        }
        auto *file = new QFile(filePath, multi);
        if (file->open(QIODevice::ReadOnly)) {
            QHttpPart part;
            part.setHeader(QNetworkRequest::ContentTypeHeader, "application/octet-stream");
            part.setHeader(QNetworkRequest::ContentDispositionHeader,
                           QStringLiteral("form-data; name=\"%1\"; filename=\"%2\"")
                               .arg(fileField, QFileInfo(filePath).fileName()));
            part.setBodyDevice(file);
            multi->append(part);
        }
        QNetworkRequest req = makeRequest(path, true, 15 * 60 * 1000);
        req.setRawHeader("Accept", "application/json");
        QNetworkReply *reply = m_nam.post(req, multi);
        multi->setParent(reply);
        if (progress)
            connect(reply, &QNetworkReply::uploadProgress, reply, [ctx, progress](qint64 sent, qint64 total) {
                if (ctx)
                    progress(sent, total);
            });
        attach(reply, "POST", req.url());
        return reply;
    };
    send("POST", path, maker, guarded(context, std::move(cb)), false);
}

QNetworkRequest RutosClient::makeRequest(const QString &path, bool withAuth, int timeoutMs) const
{
    QString p = path.startsWith(u'/') ? path : u'/' + path;
    QUrl url = m_base;
    const qsizetype q = p.indexOf(u'?');
    url.setPath(q < 0 ? p : p.left(q));
    if (q >= 0)
        url.setQuery(p.mid(q + 1));
    QNetworkRequest req(url);
    req.setTransferTimeout(timeoutMs);
    if (withAuth && !m_token.isEmpty())
        req.setRawHeader("Authorization", "Bearer " + m_token.toUtf8());
    return req;
}

QNetworkReply *RutosClient::rawRequest(const QByteArray &method, const QString &path,
                                       const QByteArray &body, bool withAuth)
{
    // Reads are quick; actions (package install, backup, firmware) can take minutes.
    QNetworkRequest req = makeRequest(path, withAuth, method == "GET" ? 15000 : 180000);
    req.setHeader(QNetworkRequest::ContentTypeHeader, "application/json");
    req.setRawHeader("Accept", "application/json");
    QNetworkReply *reply = (method == "GET" && body.isEmpty())
                               ? m_nam.get(req)
                               : m_nam.sendCustomRequest(req, method, body);
    attach(reply, method, req.url());
    return reply;
}

void RutosClient::attach(QNetworkReply *reply, const QByteArray &method, const QUrl &url)
{
    qCDebug(lcApi) << "->" << method << url.toString();
    connect(reply, &QNetworkReply::finished, reply, [reply, method, url] {
        qCDebug(lcApi) << "<-" << method << url.path()
                       << reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt()
                       << reply->error() << reply->errorString();
    });
#if QT_CONFIG(ssl)
    // RutOS ships a self-signed certificate.
    connect(reply, &QNetworkReply::sslErrors, reply, [this, reply](const QList<QSslError> &) {
        if (m_ignoreSsl)
            reply->ignoreSslErrors();
    });
#endif
}

ApiResult RutosClient::parse(QNetworkReply *reply, qint64 ms)
{
    ApiResult res;
    res.elapsedMs = ms;
    res.httpStatus = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
    res.raw = reply->readAll();
    res.contentType = reply->header(QNetworkRequest::ContentTypeHeader).toString();
    static const QRegularExpression fileRe(QStringLiteral(R"re(filename\*?=(?:UTF-8'')?"?([^";]+)"?)re"));
    const auto fm = fileRe.match(QString::fromUtf8(reply->rawHeader("Content-Disposition")));
    if (fm.hasMatch())
        res.fileName = fm.captured(1);
    const bool httpOk = res.httpStatus >= 200 && res.httpStatus < 300;

    // Binary payloads (backup archives, troubleshoot packs) come back as-is.
    if (httpOk && !res.raw.isEmpty() && !res.contentType.isEmpty() && !res.contentType.contains(QLatin1String("json"))) {
        res.ok = true;
        return res;
    }

    QJsonParseError pe{};
    const QJsonDocument doc = QJsonDocument::fromJson(res.raw, &pe);

    if (doc.isObject()) {
        const QJsonObject o = doc.object();
        if (o.contains(u"success") || o.contains(u"data") || o.contains(u"errors")) {
            res.data = o.value(u"data");
            res.ok = o.value(u"success").toBool(httpOk);
            if (!res.ok) {
                QStringList msgs;
                const QJsonArray errs = o.value(u"errors").toArray();
                res.errors = errs;
                for (const QJsonValue &e : errs) {
                    const QJsonObject eo = e.toObject();
                    if (!res.errorCode)
                        res.errorCode = eo.value(u"code").toInt();
                    const QString msg = eo.value(u"error").toString();
                    const QString src = eo.value(u"source").toString();
                    msgs << (src.isEmpty() ? msg : QStringLiteral("%1 [%2]").arg(msg, src));
                }
                res.error = msgs.isEmpty() ? QStringLiteral("HTTP %1").arg(res.httpStatus)
                                           : msgs.join(QStringLiteral("; "));
            }
        } else {
            res.data = o;
            res.ok = httpOk;
        }
    } else if (doc.isArray()) {
        res.data = doc.array();
        res.ok = httpOk;
    } else if (reply->error() == QNetworkReply::NoError && res.raw.isEmpty()) {
        res.ok = httpOk;
    } else if (reply->error() == QNetworkReply::NoError) {
        res.error = QStringLiteral("Invalid JSON: %1").arg(pe.errorString());
    }

    if (!res.ok && res.error.isEmpty())
        res.error = reply->error() != QNetworkReply::NoError
                        ? reply->errorString()
                        : QStringLiteral("HTTP %1").arg(res.httpStatus);
    return res;
}

void RutosClient::doLogin()
{
    m_loginInFlight = true;
    const QJsonObject body{{"username", m_user}, {"password", m_pass}};
    QElapsedTimer timer;
    timer.start();
    QNetworkReply *reply = rawRequest("POST", Endpoints::Login,
                                      QJsonDocument(body).toJson(QJsonDocument::Compact), false);
    connect(reply, &QNetworkReply::finished, this, [this, reply, timer] {
        reply->deleteLater();
        ApiResult res = parse(reply, timer.elapsed());
        if (res.ok) {
            const QJsonObject d = res.data.toObject();
            m_token = d.value(u"token").toString();
            const int expires = d.value(u"expires").toInt(299);
            if (m_token.isEmpty()) {
                res.ok = false;
                res.error = tr("Login response contains no token");
            } else {
                // Renew a bit before the router drops the token.
                m_tokenDeadline.setRemainingTime(qMax(10, expires - 15) * 1000LL);
            }
        }
        m_loginInFlight = false;
        emit requestLogged("POST", Endpoints::Login, res.httpStatus, res.elapsedMs, res.ok, res.error);
        emit sessionChanged(res.ok);
        const auto waiters = std::exchange(m_loginWaiters, {});
        for (const auto &w : waiters)
            if (w)
                w(res);
    });
}

void RutosClient::send(const QByteArray &method, const QString &path, const Maker &make, Callback cb,
                       bool retried)
{
    if (!hasSession()) {
        m_loginWaiters.append([this, method, path, make, cb](const ApiResult &lr) {
            if (!lr.ok) {
                if (cb)
                    cb(lr);
                return;
            }
            send(method, path, make, cb, true);
        });
        if (!m_loginInFlight)
            doLogin();
        return;
    }

    QElapsedTimer timer;
    timer.start();
    QNetworkReply *reply = make();
    connect(reply, &QNetworkReply::finished, this, [=, this] {
        reply->deleteLater();
        const ApiResult res = parse(reply, timer.elapsed());
        emit requestLogged(QString::fromLatin1(method), path, res.httpStatus, res.elapsedMs, res.ok,
                           res.error);
        if (isAuthFailure(res) && !retried) {
            m_token.clear();
            send(method, path, make, cb, true);
            return;
        }
        if (cb)
            cb(res);
    });
}
