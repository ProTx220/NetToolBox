#pragma once

#include <QHash>
#include <QList>
#include <QPair>
#include <QWidget>

class Card;
class JsonTableView;
class RutosClient;
class SignalGraph;

// Interfaces page: live table with RX/TX rates + traffic graph of the selected interface
// (like WinBox "Interface > Traffic").
class InterfacesView : public QWidget
{
    Q_OBJECT
public:
    explicit InterfacesView(RutosClient *client, QWidget *parent = nullptr);

private:
    void onRates(const QString &rowKey, const QHash<QString, double> &rates);
    void select(const QString &rowKey);

    static constexpr int kRefreshSec = 3;

    JsonTableView *m_table = nullptr;
    Card *m_graphCard = nullptr;
    SignalGraph *m_graph = nullptr;
    QString m_selected;
    QHash<QString, QList<QPair<double, double>>> m_history; // per interface: (rx, tx) bit/s
};
