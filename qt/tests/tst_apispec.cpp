// Parses a real RutOS API specification (downloaded once by SpecProvider into the cache)
// and checks the pieces the settings UI relies on.

#include "api/ApiSpec.h"
#include "api/SpecProvider.h"

#include <QCoreApplication>
#include <QSignalSpy>
#include <QTest>

class ApiSpecTest : public QObject
{
    Q_OBJECT
    QSharedPointer<ApiSpec> m_spec;

    const SpecEndpoint *ep(const QString &path) const
    {
        const int i = m_spec->endpointIndex(path);
        return i < 0 ? nullptr : &m_spec->endpoints()[i];
    }

private slots:
    void initTestCase()
    {
        QCoreApplication::setOrganizationName(QStringLiteral("TeltoBox"));
        QCoreApplication::setApplicationName(QStringLiteral("TeltoBox"));
        SpecProvider provider;
        QSignalSpy ready(&provider, &SpecProvider::ready);
        QSignalSpy failed(&provider, &SpecProvider::failed);
        provider.load(QStringLiteral("RUTX11"), QStringLiteral("RUTX_R_00.07.20"));
        QTRY_VERIFY_WITH_TIMEOUT(ready.count() + failed.count() > 0, 180000);
        if (failed.count())
            QSKIP(qPrintable(QStringLiteral("spec not available: ") + failed.first().first().toString()));
        m_spec = provider.spec();
        QVERIFY(m_spec);
        qInfo() << "spec" << m_spec->sourceName << "api" << m_spec->apiVersion() << "fw" << m_spec->firmware()
                << "endpoints" << m_spec->endpoints().size();
    }

    void firmwareParsing()
    {
        QCOMPARE(SpecProvider::firmwareVersion(QStringLiteral("RUTX_R_00.07.12.3")), QStringLiteral("7.12.3"));
        QCOMPARE(SpecProvider::firmwareVersion(QStringLiteral("RUT9_R_00.07.20")), QStringLiteral("7.20"));
        QCOMPARE(SpecProvider::firmwareVersion(QStringLiteral("7.14.3")), QStringLiteral("7.14.3"));
    }

    void menuTree()
    {
        QStringList top;
        for (const SpecMenuNode &n : m_spec->menu().children)
            top << n.title;
        QVERIFY2(top.contains(QStringLiteral("Network")), qPrintable(top.join(u',')));
        QVERIFY(top.contains(QStringLiteral("Services")));
        QVERIFY(top.contains(QStringLiteral("System")));
    }

    void collectionWithItem()
    {
        const SpecEndpoint *pf = ep(QStringLiteral("/firewall/port_forwards/config"));
        QVERIFY(pf);
        QCOMPARE(pf->kind, SpecEndpoint::Collection);
        QVERIFY(pf->itemPath.startsWith(QStringLiteral("/firewall/port_forwards/config/{")));
        QCOMPARE(pf->menu, (QStringList{"Network", "Firewall", "Port Forwards"}));

        const QList<SpecField> fields = m_spec->fields(m_spec->itemSchema(*pf));
        QStringList keys;
        for (const SpecField &f : fields)
            keys << f.key;
        qInfo() << "port forward fields" << keys;
        QVERIFY(keys.contains(QStringLiteral("dest_ip")));
        // Spec order is kept: "enabled" comes before "name" before "dest_ip".
        QVERIFY(keys.indexOf(QStringLiteral("enabled")) < keys.indexOf(QStringLiteral("name")));
        QVERIFY(keys.indexOf(QStringLiteral("name")) < keys.indexOf(QStringLiteral("dest_ip")));
        for (const SpecField &f : fields) {
            if (f.key == QLatin1String("dest_ip"))
                QCOMPARE(f.label, QStringLiteral("Internal IP address"));
            if (f.key == QLatin1String("enabled"))
                QCOMPARE(f.inputType, QStringLiteral("switch"));
            if (f.key == QLatin1String("helper")) {
                QCOMPARE(f.inputType, QStringLiteral("select"));
                QVERIFY(f.enumValues.contains(QStringLiteral("ftp")));
            }
            if (f.key == QLatin1String("dest_port"))
                QVERIFY(!f.depends.isEmpty());
        }
    }

    void actionsAndUploads()
    {
        const SpecEndpoint *install = ep(QStringLiteral("/package_manager/actions/install_package"));
        QVERIFY(install);
        QCOMPARE(install->kind, SpecEndpoint::Action);
        QStringList body;
        for (const SpecField &f : m_spec->fields(m_spec->bodySchema(install->path, QStringLiteral("POST"))))
            body << f.key;
        QVERIFY2(body.contains(QStringLiteral("package")), qPrintable(body.join(u',')));

        const SpecEndpoint *upload = ep(QStringLiteral("/backup/actions/upload"));
        QVERIFY(upload);
        QCOMPARE(upload->bodyType, QStringLiteral("multipart"));
        bool hasFile = false;
        for (const SpecField &f : m_spec->fields(m_spec->bodySchema(upload->path, QStringLiteral("POST"))))
            hasFile |= f.inputType == QLatin1String("file");
        QVERIFY(hasFile);

        QVERIFY(m_spec->responseContentTypes(QStringLiteral("/backup/actions/download"), QStringLiteral("POST"))
                    .join(u',').contains(QStringLiteral("targz")));
    }

    void nestedCollections()
    {
        const SpecEndpoint *req = ep(QStringLiteral("/modbus/client/tcp/{id}/requests/config"));
        QVERIFY(req);
        QCOMPARE(req->kind, SpecEndpoint::Collection);
        QCOMPARE(req->params.size(), 1);
        QCOMPARE(req->params.first().name, QStringLiteral("id"));
        QCOMPARE(req->params.first().source, QStringLiteral("/modbus/client/tcp/config"));
        QCOMPARE(req->params.first().field, QStringLiteral("id"));
        QVERIFY(req->itemPath.endsWith(u'}'));
        QVERIFY(!m_spec->fields(m_spec->itemSchema(*req)).isEmpty());

        SpecEndpoint bound = *req;
        bound.bound.insert(QStringLiteral("id"), QStringLiteral("cfg01"));
        QCOMPARE(bound.boundPath(), QStringLiteral("/modbus/client/tcp/cfg01/requests/config"));
        QVERIFY(bound.boundItemPath().startsWith(QStringLiteral("/modbus/client/tcp/cfg01/requests/config/{")));
    }

    void modelDependentOptions()
    {
        // A field whose options come from x-schemas/simcard_select.
        const QJsonObject schema{
            {"type", "object"},
            {"properties", QJsonObject{{"sim", QJsonObject{{"type", "string"},
                                                           {"x-web", QJsonObject{{"pretty", "SIM"},
                                                                                 {"enum-depends", QJsonObject{{"$ref", "#/x-schemas/simcard_select"}}}}}}}}}};
        const SpecField dual = m_spec->fields(schema, QStringLiteral("RUTX11")).first();
        QCOMPARE(dual.enumValues, (QStringList{"1", "2"}));
        QCOMPARE(dual.enumPretty.value(QStringLiteral("2")), QStringLiteral("SIM 2"));
        QCOMPARE(dual.inputType, QStringLiteral("select"));
        const SpecField single = m_spec->fields(schema, QStringLiteral("RUT200")).first();
        QCOMPARE(single.enumValues, (QStringList{"1"}));
    }

    void statusEndpoints()
    {
        const SpecEndpoint *pkgs = ep(QStringLiteral("/package_manager/all_packages/status"));
        QVERIFY(pkgs);
        QCOMPARE(pkgs->kind, SpecEndpoint::Status);
    }

    void kindsSummary()
    {
        QHash<int, int> kinds;
        for (const SpecEndpoint &e : m_spec->endpoints())
            kinds[e.kind]++;
        qInfo() << "collections" << kinds[SpecEndpoint::Collection] << "singles" << kinds[SpecEndpoint::Single]
                << "status" << kinds[SpecEndpoint::Status] << "actions" << kinds[SpecEndpoint::Action]
                << "other" << kinds[SpecEndpoint::Other];
        QVERIFY(kinds[SpecEndpoint::Collection] > 50);
        QVERIFY(kinds[SpecEndpoint::Action] > 50);
    }
};

QTEST_GUILESS_MAIN(ApiSpecTest)
#include "tst_apispec.moc"
