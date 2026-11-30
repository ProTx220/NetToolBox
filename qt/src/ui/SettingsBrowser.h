#pragma once

#include "api/ApiSpec.h"

#include <QHash>
#include <QSharedPointer>
#include <QWidget>

class QLabel;
class QLineEdit;
class QPushButton;
class QStackedWidget;
class QTreeWidget;
class QTreeWidgetItem;
class EmptyState;
class RutosClient;
class SpecProvider;

// The router's full WebUI menu (Status / Network / Services / System), generated from the
// API specification, with a search box and a generated page for every entry.
class SettingsBrowser : public QWidget
{
    Q_OBJECT
public:
    SettingsBrowser(RutosClient *client, SpecProvider *provider, const QString &model, QWidget *parent = nullptr);

    // Opens a menu page, e.g. {"Network", "Firewall", "Port Forwards"}.
    void openPath(const QStringList &path);
    // The model filters the menu to what this hardware supports.
    void setModel(const QString &model);

signals:
    void retryRequested();

private:
    void onReady(QSharedPointer<ApiSpec> spec);
    void showState(const QString &icon, const QString &title, const QString &text, bool actions);
    void buildTree();
    bool addNode(QTreeWidgetItem *parent, const SpecMenuNode &node);
    const SpecMenuNode *nodeFor(const QStringList &path) const;
    void openItem(QTreeWidgetItem *item);
    void filter(const QString &text);
    void buildFieldIndex();

    RutosClient *m_client;
    SpecProvider *m_provider;
    QString m_model;
    QSharedPointer<ApiSpec> m_spec;

    QStackedWidget *m_outer = nullptr;
    EmptyState *m_state = nullptr;
    QWidget *m_stateButtons = nullptr;
    QWidget *m_main = nullptr;
    QTreeWidget *m_tree = nullptr;
    QLineEdit *m_search = nullptr;
    QLabel *m_info = nullptr;
    QStackedWidget *m_pages = nullptr;
    EmptyState *m_welcome = nullptr;
    QHash<QString, QWidget *> m_pageCache;
    QStringList m_pendingPath;
    QHash<QString, QString> m_fieldIndex; // page key -> field labels / keys
};
