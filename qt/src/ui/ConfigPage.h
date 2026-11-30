#pragma once

#include "api/ApiSpec.h"

#include <QJsonArray>
#include <QSharedPointer>
#include <QWidget>

#include <functional>

class QComboBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;
class QToolButton;
class EmptyState;
class RutosClient;
class SpecForm;

// List of sections of a ".../config" collection + generated editor for the selected one.
class CollectionEditor : public QWidget
{
    Q_OBJECT
public:
    CollectionEditor(RutosClient *client, QSharedPointer<ApiSpec> spec, const SpecEndpoint &ep,
                     QWidget *parent = nullptr, const QString &model = {});
    void reload();
    bool hasUnsavedChanges() const;

signals:
    // The router answered "not implemented" (code 122, HTTP 404 / 501): a feature it hasn't
    // got, usually an optional package that isn't installed.
    void unavailable(const QString &error);

private:
    void fill(const QJsonArray &items);
    void select(int row);
    void startNew();
    void save();
    void remove();
    QStringList selectedIds() const;
    void updateTools();
    void setSelectedEnabled(bool on);
    void copyCurrent();
    void exportItems();
    void importItems();
    void forEachId(const QStringList &ids, const QByteArray &method,
                   const std::function<QJsonValue(const QString &)> &body, const QString &doneText);
    void showMessage(const QString &text, bool error);
    QString idOf(const QJsonObject &item) const;
    QString itemUrl(const QString &id) const;

    RutosClient *m_client;
    QSharedPointer<ApiSpec> m_spec;
    SpecEndpoint m_ep;
    QList<SpecField> m_fields;
    QStringList m_columns;
    QJsonArray m_items;
    QString m_currentId;
    bool m_isNew = false;
    int m_lastRow = -1;

    QTableWidget *m_table = nullptr;
    QLineEdit *m_filter = nullptr;
    QLabel *m_listStatus = nullptr;
    QLabel *m_editorTitle = nullptr;
    QLabel *m_message = nullptr;
    SpecForm *m_form = nullptr;
    QWidget *m_editor = nullptr;
    EmptyState *m_placeholder = nullptr;
    QPushButton *m_saveBtn = nullptr;
    QPushButton *m_revertBtn = nullptr;
    QToolButton *m_deleteBtn = nullptr;
    QString m_enableKey; // "enabled" switch of the entries, if any
    QToolButton *m_enableBtn = nullptr;
    QToolButton *m_disableBtn = nullptr;
    QToolButton *m_copyBtn = nullptr;
    QToolButton *m_removeBtn = nullptr;
};

// One settings object (".../global", ".../config/general", ...).
class SingleEditor : public QWidget
{
    Q_OBJECT
public:
    SingleEditor(RutosClient *client, QSharedPointer<ApiSpec> spec, const SpecEndpoint &ep,
                 QWidget *parent = nullptr, const QString &model = {});
    void reload();

signals:
    void unavailable(const QString &error); // see CollectionEditor

private:
    void save();

    RutosClient *m_client;
    SpecEndpoint m_ep;
    SpecForm *m_form = nullptr;
    QLabel *m_message = nullptr;
    QPushButton *m_saveBtn = nullptr;
    QPushButton *m_revertBtn = nullptr;
    QJsonObject m_loaded;
};

// Every ".../actions/..." of a page as a card: generated parameter form + Run.
// Handles JSON bodies, multipart uploads and binary downloads.
class ActionsPanel : public QWidget
{
    Q_OBJECT
public:
    ActionsPanel(RutosClient *client, QSharedPointer<ApiSpec> spec, const QList<SpecEndpoint> &actions,
                 QWidget *parent = nullptr, const QString &model = {});

private:
    void run(const SpecEndpoint &ep, SpecForm *form, QPushButton *btn, QLabel *result);

    RutosClient *m_client;
    QSharedPointer<ApiSpec> m_spec;
};

// Nested section ("/modbus/client/tcp/{id}/requests/config"): pick the parent entry for each
// path parameter (values listed from its source endpoint), then the regular editor for the
// resulting concrete path is shown below.
class ParamView : public QWidget
{
    Q_OBJECT
public:
    ParamView(RutosClient *client, QSharedPointer<ApiSpec> spec, const QList<SpecEndpoint> &eps,
              const QString &model, QWidget *parent = nullptr);

private:
    void loadChoices();
    void rebuild();

    RutosClient *m_client;
    QSharedPointer<ApiSpec> m_spec;
    QList<SpecEndpoint> m_eps; // same params; several only for grouped actions
    QString m_model;
    QList<QComboBox *> m_combos;
    QWidget *m_body = nullptr;
    QWidget *m_current = nullptr;
    EmptyState *m_empty = nullptr;
};

// A WebUI menu page: tabs for its collections, single settings, status views and actions.
class ConfigPage : public QWidget
{
    Q_OBJECT
public:
    ConfigPage(RutosClient *client, QSharedPointer<ApiSpec> spec, const SpecMenuNode &node,
               const QString &model, QWidget *parent = nullptr);

    static QList<SpecEndpoint> usableEndpoints(const ApiSpec &spec, const SpecMenuNode &node, const QString &model);
    static QString tabTitle(const SpecEndpoint &ep);
    // Every field label and key of a page (for "search by field name").
    static QString searchWords(const ApiSpec &spec, const SpecMenuNode &node, const QString &model);
    // What to type into the Packages search for this page ("DDNS", "I/O Juggler").
    static QString featureName(const QStringList &menuPath);
    bool isUnavailable() const { return m_unavailable; }

signals:
    // "Open Packages" on a page the router doesn't have: `search` = the feature's name.
    void packagesRequested(const QString &search);

private:
    void onUnavailable(const QString &error);

    QStringList m_path;
    int m_editors = 0;      // settings tabs that load data
    int m_unavailableCount = 0;
    bool m_unavailable = false;
    QWidget *m_content = nullptr;
    EmptyState *m_notInstalled = nullptr;
};
