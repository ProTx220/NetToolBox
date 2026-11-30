#pragma once

#include <QDeadlineTimer>
#include <QHash>
#include <QJsonArray>
#include <QNetworkRequest>
#include <QJsonValue>
#include <QNetworkAccessManager>
#include <QObject>
#include <QPointer>
#include <QUrl>

#include <functional>

class QNetworkReply;

struct ApiResult {
    bool ok = false;
    int httpStatus = 0;
    int errorCode = 0;   // first RutOS error code, if any
    QString error;       // human readable
    QJsonValue data;     // "data" member of the RutOS envelope
    QJsonArray errors;   // RutOS "errors": [{code, error, source, section}]
    QByteArray raw;      // raw response body (the file itself for binary downloads)
    QString contentType;
    QString fileName;    // from Content-Disposition, for downloads
    qint64 elapsedMs = 0;
};

// Async client for the RutOS 7.x JSON API.
// Handles bearer-token login, token expiry and transparent re-login.
class RutosClient : public QObject
{
    Q_OBJECT
public:
    using Callback = std::function<void(const ApiResult &)>;

    explicit RutosClient(QObject *parent = nullptr);

    void setBaseUrl(const QUrl &url);
    QUrl baseUrl() const { return m_base; }
    void setIgnoreSslErrors(bool ignore) { m_ignoreSsl = ignore; }
    void setCredentials(const QString &user, const QString &password);
    QString username() const { return m_user; }
    bool hasSession() const;

    // `context`: when non-null and destroyed before the reply arrives, the callback is dropped.
    void login(QObject *context, Callback cb);
    void logout();
    void get(const QString &path, QObject *context, Callback cb);
    void post(const QString &path, const QJsonValue &body, QObject *context, Callback cb);
    void request(const QByteArray &method, const QString &path, const QJsonValue &body,
                 QObject *context, Callback cb);
    // multipart/form-data POST with plain fields + one file.
    // `progress` (optional) gets (bytes sent, total) while the file goes up.
    using Progress = std::function<void(qint64, qint64)>;
    void upload(const QString &path, const QHash<QString, QString> &fields, const QString &fileField,
                const QString &filePath, QObject *context, Callback cb, Progress progress = {});

signals:
    void sessionChanged(bool active);
    void requestLogged(const QString &method, const QString &path, int httpStatus, qint64 ms,
                       bool ok, const QString &error);

private:
    using LoginWaiter = std::function<void(const ApiResult &)>;

    using Maker = std::function<QNetworkReply *()>; // builds the request; re-run after a re-login

    void doLogin();
    void send(const QByteArray &method, const QString &path, const Maker &make, Callback cb, bool retried);
    QNetworkRequest makeRequest(const QString &path, bool withAuth, int timeoutMs) const;
    QNetworkReply *rawRequest(const QByteArray &method, const QString &path, const QByteArray &body,
                              bool withAuth);
    void attach(QNetworkReply *reply, const QByteArray &method, const QUrl &url);
    static ApiResult parse(QNetworkReply *reply, qint64 ms);
    static Callback guarded(QObject *context, Callback cb);

    QNetworkAccessManager m_nam;
    QUrl m_base;
    bool m_ignoreSsl = true;
    QString m_user;
    QString m_pass;
    QString m_token;
    QDeadlineTimer m_tokenDeadline;
    bool m_loginInFlight = false;
    QList<LoginWaiter> m_loginWaiters;
};
