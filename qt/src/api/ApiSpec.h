#pragma once

#include <QHash>
#include <QJsonObject>
#include <QJsonValue>
#include <QList>
#include <QSharedPointer>
#include <QStringList>

#include <vector>

// One editable / displayable field of a RutOS API schema.
struct SpecField {
    QString key;
    QString label;               // x-web.pretty, or humanized key
    QString description;
    QString type;                // string | integer | number | boolean | array | object
    QString inputType;           // input | select | multiselect | switch | predefined-input | file
    QString format;              // binary, ip4addr, portrange, is_bool, ...
    QStringList enumValues;
    QHash<QString, QString> enumPretty;
    QList<QJsonObject> depends;        // shown when ANY of these conditions holds
    QList<QJsonObject> requireDepends; // required when ANY of these conditions holds
    QString group;
    QJsonValue defaultValue;
    bool isArray = false;
    bool readOnly = false;
    bool required = false;
    bool deprecated = false;
    bool secret = false;         // passwords, keys
    bool unique = false;
};

// A {path parameter} whose values come from another endpoint, e.g. {id} of
// "/modbus/client/tcp/{id}/requests/config" = the ids of "/modbus/client/tcp/config".
struct SpecParam {
    QString name;    // "id"
    QString label;   // "Modbus TCP Client configuration ID"
    QString source;  // "/modbus/client/tcp/config" (empty = typed by the user)
    QString field;   // field of the source items holding the value ("id")
};

struct SpecEndpoint {
    enum Kind { Collection, Single, Status, Action, Other };
    QString path;                // "/firewall/port_forwards/config"
    Kind kind = Other;
    QStringList methods;         // GET PUT POST DELETE
    QString summary;
    QString itemPath;            // Collection: "/firewall/port_forwards/config/{id}" when it exists
    QStringList itemMethods;
    QString bodyType;            // POST/PUT body: "json" | "multipart" | ""
    QStringList pathParams;      // all {params} in the path
    QList<SpecParam> params;     // params the user must pick before using the endpoint (nested sections)
    QStringList menu;            // x-web.menu
    QStringList devices;         // models that support it (empty = all)
    bool hidden = false;
    bool allOptions = false;     // GET supports ?all_options=1

    // Values picked for `params` (nested sections). `path` stays the spec template for schema
    // lookups; requests go to boundPath().
    QHash<QString, QString> bound;
    QString boundPath() const;
    QString boundItemPath() const;
};

struct SpecMenuNode {
    QString title;
    QStringList path;            // full menu path to this node
    std::vector<SpecMenuNode> children;
    QList<int> endpoints;        // indexes into ApiSpec::endpoints()
};

// Parsed OpenAPI document of the RutOS web API ("Vuci API") for one firmware version.
// Drives the whole router-settings UI: menu tree, forms and actions.
class ApiSpec
{
public:
    static QSharedPointer<ApiSpec> fromJson(const QByteArray &json, QString *error = nullptr);

    QString apiVersion() const { return m_apiVersion; }
    QString firmware() const { return m_firmware; }
    QString sourceName;          // file name it came from

    const QList<SpecEndpoint> &endpoints() const { return m_endpoints; }
    const SpecMenuNode &menu() const { return m_menu; }
    int endpointIndex(const QString &path) const { return m_byPath.value(path, -1); }
    bool supports(const SpecEndpoint &ep, const QString &model) const;

    // Schema helpers. resolve() follows $ref and merges allOf into one object.
    QJsonObject resolve(const QJsonValue &schema, int depth = 0) const;
    // `model` picks the right variant of model-dependent option lists (x-schemas: modems, SIMs, ...).
    QList<SpecField> fields(const QJsonObject &schema, const QString &model = {}) const;
    // Replaces {name} placeholders with values.
    static QString fillParams(QString path, const QHash<QString, QString> &values);
    QJsonObject itemSchema(const SpecEndpoint &ep) const;       // object edited by Collection / Single
    QJsonObject bodySchema(const QString &path, const QString &method) const; // the "data" object of a body
    QJsonObject responseDataSchema(const QString &path, const QString &method) const;
    QJsonValue responseExample(const QString &path, const QString &method) const;
    QStringList responseContentTypes(const QString &path, const QString &method) const;
    QJsonObject operation(const QString &path, const QString &method) const;

private:
    void build();
    QJsonObject requestSchemaRaw(const QString &path, const QString &method, QString *bodyType) const;
    QStringList orderedKeys(const QJsonObject &properties) const;
    QJsonValue xschema(const QJsonValue &v, const QString &model) const;
    QList<SpecParam> paramsOf(const QJsonObject &item, const QStringList &names) const;

    QJsonObject m_root;
    QJsonObject m_paths;
    QString m_apiVersion;
    QString m_firmware;
    QList<SpecEndpoint> m_endpoints;
    QHash<QString, int> m_byPath;
    SpecMenuNode m_menu;
    // QJsonObject sorts keys; the original order of every "properties" object is kept here,
    // keyed by the sorted key list.
    QHash<QString, QStringList> m_propertyOrder;
    friend struct PropertyOrderScanner;
};
