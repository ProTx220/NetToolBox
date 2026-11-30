#pragma once

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;
class QToolButton;
class EmptyState;
class RutosClient;

// RutOS Package Manager: browse installed / available packages, install, update, remove,
// and install an offline package file (.ipk / zipped bundle).
class PackagesView : public QWidget
{
    Q_OBJECT
public:
    explicit PackagesView(RutosClient *client, QWidget *parent = nullptr);

signals:
    // A package was installed, updated or removed (extensions may have appeared / gone).
    void packagesChanged();

private:
    void reload(bool fromServer = false);
    void fill(const QJsonArray &packages);
    void applyFilter();
    void updateDetails();
    void runAction(const QString &action, const QString &package, const QJsonObject &extra = {});
    void uploadPackage();
    QJsonObject currentPackage() const;
    static QString nameOf(const QJsonObject &p);
    void setBusy(bool busy, const QString &text = {});

    RutosClient *m_client;
    QJsonArray m_packages;
    bool m_busy = false;

    QLineEdit *m_search = nullptr;

public:
    void setSearch(const QString &text);

private:
    QToolButton *m_installedOnly = nullptr;
    QTableWidget *m_table = nullptr;
    QLabel *m_status = nullptr;
    QLabel *m_details = nullptr;
    QPushButton *m_install = nullptr;
    QPushButton *m_update = nullptr;
    QPushButton *m_remove = nullptr;
    EmptyState *m_empty = nullptr;
};
