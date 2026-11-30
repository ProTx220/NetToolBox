#pragma once

#include <QList>
#include <QPair>
#include <QString>
#include <QWidget>

class EmptyState;
class QLabel;
class QLineEdit;
class QPushButton;
class QSortFilterProxyModel;
class QStackedWidget;
class QStandardItemModel;
class QTableView;
class QTextBrowser;
class QTimer;
class QToolButton;
class RutosClient;
struct ApiResult;

// SMS inbox of the router's modems (Services > Mobile Utilities > Messages in the WebUI):
// read, reply, send, delete.
//   GET  /api/messages/status                         all messages [{id, modem_id, sender, date, status, message}]
//   GET  /api/messages/modem/{modem}/sms/{id}/status  one message (the router marks it read)
//   POST /api/messages/actions/send                   {data:{modem, number, message}} -> {sms_used}
//   POST /api/messages/actions/remove_messages        {data:{modem_id, sms_id:[...]}}
//   GET  /api/messages/storage/status                 used / total per modem
class MessagesView : public QWidget
{
    Q_OBJECT
public:
    struct Parts {
        int chars = 0;    // in the encoding's units (GSM-7 extension characters count twice)
        int parts = 0;    // SMS needed
        int perPart = 160;
        bool unicode = false;
    };
    // GSM-7 (160 / 153 per part) unless a character needs UCS-2 (70 / 67 per part).
    static Parts smsParts(const QString &text);
    static bool isUnread(const QString &status);

    explicit MessagesView(RutosClient *client, QWidget *parent = nullptr);

    // Opens the "New message" dialog (number / modem pre-filled for a reply).
    void compose(const QString &number = {}, const QString &modem = {});
    // Sends without the dialog; result in sent().
    void send(const QString &modem, const QString &number, const QString &text);
    // Deletes messages (modem id, sms id) without asking; result in removed().
    void remove(const QList<QPair<QString, QString>> &messages);

    int rowCount() const;
    int unreadCount() const { return m_unread; }
    QTableView *tableView() const { return m_view; }
    QString detailText() const;

public slots:
    void refresh();

signals:
    void loaded(int rows);
    void unreadChanged(int unread);
    void sent(bool ok, const QString &error, int smsUsed);
    void removed(bool ok, const QString &error);

private:
    void onData(const ApiResult &r);
    void showCurrent();
    void markRead(int sourceRow);
    void removeSelected();
    void loadStorage();
    QList<QPair<QString, QString>> selectedMessages() const;

    RutosClient *m_client;
    bool m_inFlight = false;
    bool m_loaded = false;
    int m_unread = 0;

    QPushButton *m_newBtn = nullptr;
    QToolButton *m_deleteBtn = nullptr;
    QToolButton *m_refreshBtn = nullptr;
    QLineEdit *m_find = nullptr;
    QLabel *m_info = nullptr;
    QLabel *m_storage = nullptr;
    QLabel *m_error = nullptr;
    QStackedWidget *m_stack = nullptr;
    EmptyState *m_empty = nullptr;
    QTableView *m_view = nullptr;
    QStandardItemModel *m_model = nullptr;
    QSortFilterProxyModel *m_proxy = nullptr;

    QWidget *m_detail = nullptr;
    QLabel *m_detailFrom = nullptr;
    QLabel *m_detailMeta = nullptr;
    QTextBrowser *m_detailText = nullptr;
    QPushButton *m_replyBtn = nullptr;
    QTimer *m_timer = nullptr;
};
