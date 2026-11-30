#pragma once

#include <QWidget>

class QComboBox;
class QLabel;
class QPlainTextEdit;
class QPushButton;
class JsonTableView;
class RutosClient;

// Raw access to any RutOS API endpoint: method + path + JSON body -> highlighted JSON / table.
class ApiExplorer : public QWidget
{
    Q_OBJECT
public:
    explicit ApiExplorer(RutosClient *client, QWidget *parent = nullptr);

private:
    void send();
    void updateMethodColor();

    RutosClient *m_client;
    QComboBox *m_method = nullptr;
    QComboBox *m_path = nullptr;
    QPlainTextEdit *m_body = nullptr;
    QPushButton *m_send = nullptr;
    QLabel *m_statusChip = nullptr;
    QLabel *m_status = nullptr;
    QPlainTextEdit *m_json = nullptr;
    JsonTableView *m_table = nullptr;
};
