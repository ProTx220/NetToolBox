#pragma once

#include "api/ApiSpec.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QLabel;
class QVBoxLayout;
class RutosClient;

// A form generated from RutOS API schema fields (x-web input types, labels, enums, depends).
// Tracks the loaded values so only changed fields are sent back.
class SpecForm : public QWidget
{
    Q_OBJECT
public:
    explicit SpecForm(QWidget *parent = nullptr);

    void setFields(const QList<SpecField> &fields);
    void setValues(const QJsonObject &values); // also becomes the "unchanged" baseline
    QJsonObject values() const;                // visible fields, current values
    QJsonObject changes() const;               // visible fields that differ from the baseline
    bool isModified() const { return !changes().isEmpty(); }
    bool isEmpty() const { return m_rows.isEmpty(); }

    // Applies RutOS validation errors to the matching fields; returns messages that matched none.
    QStringList setErrors(const QJsonArray &errors);
    void clearErrors();

    // File inputs (multipart uploads): key -> local path.
    QHash<QString, QString> files() const;

    // Fill zone / interface fields with the router's own entries (cached per connection).
    void loadSuggestions(RutosClient *client);

signals:
    void modifiedChanged(bool modified);

private:
    struct Row {
        SpecField field;
        QWidget *container = nullptr;
        QWidget *editor = nullptr;
        QLabel *error = nullptr;
        QString suggest;      // router endpoint offering values for this field
        QString suggestField;
    };
    QWidget *makeEditor(Row &row);
    QJsonValue editorValue(const Row &row) const;
    void setEditorValue(Row &row, const QJsonValue &v);
    void updateVisibility();
    bool conditionHolds(const QJsonObject &cond) const;
    void emitModified();
    const Row *row(const QString &key) const;

    QVBoxLayout *m_layout = nullptr;
    QList<Row> m_rows;
    QJsonObject m_baseline;
    bool m_loading = false;
    bool m_lastModified = false;
};
