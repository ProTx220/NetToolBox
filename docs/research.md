# Дослідження: аналоги та API вендорів

Зібрано 2026-12-01. Позначка **[перевірити]** означає, що пункт узято із загальних знань, а не з прочитаної
документації, і його треба підтвердити на залізі або в офіційних документах перед реалізацією.

## 1. TeltoBox (початкова база, `qt/`)

Qt 6 / C++20, Qt Widgets, ~16 тис. рядків у `qt/src`. Клієнт у стилі WinBox для Teltonika RutOS 7.x.

Що вже є і повторно використовується в мультивендорному застосунку майже без змін:

| Модуль | Цінність |
|---|---|
| `ui/FloatingFrame`, `DeviceWindow` (вкладки / плаваючі вікна, бічна панель, пошук Ctrl+K) | оболонка «робочого місця» пристрою |
| `ui/JsonTableView`, `TableTools`, `SignalGraph`, `Widgets`, `Theme`, `Icons` | спільні віджети |
| `term/*` (емулятор VT100/xterm, ConPTY/forkpty) | SSH-термінал до будь-якого вендора |
| `core/SecretBox` (DPAPI / Secret Service), `DeviceStore` | зберігання облікових даних |
| `net/NeighborScanner`, `ReachabilityProbe` | discovery по підмережі + ARP, TCP-пінг |
| `api/FleetAlerts` (правила start/end, гістерезис) | рушій сповіщень |
| `ui/FleetScheduler`, `BulkJob` | розклади резервних копій, масові операції |
| `api/ConfigSnapshot` + `SnapshotsView` | знімки конфігурації, diff, вибіркове відновлення |
| `ApiSpec` + `SpecForm` + `ConfigPage` | **генерація UI налаштувань зі схеми**: головний козир; та сама ідея застосовна до RouterOS (`/console/inspect`) |
| `mock/` (rutos-mock), `tools/probe` | підхід до тестів без заліза і перевірка справжнього пристрою в режимі read-only |

Що прив'язане до Teltonika і потребує рефакторингу:
- `RutosClient` передається напряму в ~25 екранів (`ui/*View`), в UI ~45 жорстко прописаних шляхів `/api/...`.
- `FleetInfo` містить специфічні для RutOS поля (RSRP, ICCID...), `FleetMonitor` опитує лише RutOS.
- `DeviceEntry` не знає про тип пристрою / драйвер.
- У репозиторії 11 порожніх сміттєвих файлів (`qt/src/open()`, `qt/src/ui/get(endpoint` тощо): сліди
  невдалих перенаправлень у shell, видалити.

## 2. Vantage (github.com/levi-xy/vantage)

Self-hosted дашборд для homelab, v0.1.x (листопад 2026), MIT, один мейнтейнер, добра інженерна дисципліна.
Python 3.12 / FastAPI / SQLAlchemy + Alembic, SQLite або Postgres, **Prometheus як сховище історії**, React + nginx,
Docker Compose. Лише читання з пристроїв (немає запису, резервних копій, провіжинінгу).

Інтеграції: Linux (node_exporter), Proxmox, pfSense/OPNsense, generic SNMP v1/v2c/v3, MikroTik SwOS (SNMP),
Cloudflare, ping/HTTP-перевірки. **Немає** RouterOS API, SSH, LLDP/CDP-топології, автовиявлення.

Що варто запозичити:
- **Контракт плагіна-інтеграції**: `type_id`, `config_schema` (з неї генерується форма «Додати
  пристрій»), `test_connection()`, `poll() -> samples`, `scrape_targets()`, `cards()`, `firewall_hints()`.
- **Conformance-тести**, які зобов'язаний пройти кожен драйвер (схема, імена секретів, немає «сирих» сокетів,
  лише дозволені методи).
- **Семантика стану**: «down» лише після N невдалих циклів поспіль, окремий стан «немає даних»,
  сповіщення знімається після двох чистих перевірок; таймаут усередині `poll` = помилка, а не порожній результат.
- **Outbox для сповіщень** (зміна стану сповіщення і повідомлення фіксуються разом, доставка з повторами).
- **Стандартні мітки** в кожної метрики: instance, integration, site, install.
- **SSRF-guard** для всіх вихідних з'єднань (важливо, якщо адреси вводять через веб-UI).
- Секрети: шифрування AES-GCM з майстер-ключем поза БД, в UI лише запис, вичищаються з журналів.
- Онбординг «спершу пінг»: пристрій корисний на карті одразу, детальна інтеграція додається потім.
- Картки «у формі заліза» (передня панель комутатора з LED портів), ручний редактор карти з живим оверлеєм.

## 3. MikroTik Manager (mikr.app)

Self-hosted менеджер парку RouterOS 7.x, один Docker-контейнер, Node.js + SQLite + WebSocket, веб-UI і безплатний
мобільний застосунок (лише до свого сервера). Один автор. Модель продажів: безплатно до 10 пристроїв, потім
разова ліцензія €99 / €149 / €399 (без ліміту) + опційно оновлення за роками.

Підключення: SSH (типово), REST (7.1+), SNMP v2c (лише читання), вбудований syslog-приймач.
Binary API не використовує. Discovery: сканування підмережі + MNDP/LLDP/CDP для топології.

Функції, які задають планку для «великих мереж»:
- Таблиця парку (версія, плата, CPU/RAM/температура/напруга), список «потребує уваги»,
  розрізнення «offline» та «недоступний через облікові дані».
- Сторінка пристрою: PoE по портах, SFP-оптика, LTE, BGP-історія, тунелі, клієнти.
- **Резервні копії**: розклад з успадкуванням fleet → site → device, зберігання N останніх / N днів,
  **diff без урахування рядка з timestamp**, експорт сайту архівом. Кнопки restore немає — свідомо.
- **Масові команди** за тегами/сайтами з шаблонами та історією (автор, час).
- **Черги оновлень**: канали stable/long-term/testing, порядок з урахуванням PoE (спершу живлені,
  потім комутатор, що живить), перевірка версії після перезавантаження, нічне вікно, «аварійний стоп» із продовженням,
  локальний репозиторій пакетів на одному з маршрутизаторів.
- **Безпечні зміни**: VLAN-редактор з автовідкатом через 3 хвилини без підтвердження (планувальник
  на самому маршрутизаторі). Усе, що застосунок створює на пристрої, позначене коментарем `mikr:`.
- **CVE**: щоденне звіряння версії з NVD + виправлення з changelog без CVE.
- Webhooks (30 подій, HMAC-SHA256, hold-down за флапів), сповіщення за рядками syslog з quiet period.
- RBAC: 4 ролі + обмеження за сайтами на сервері (і у WebSocket), TOTP, passkeys, API-ключі (хеш, scope,
  термін), аудит. Read-only MCP-ендпоінт для ШІ.
- Експорт у Prometheus / Grafana / Zabbix / Wazuh / Graylog.

Обмеження (= наші можливості): лише RouterOS 7, потрібна пряма IP-доступність, немає мультитенантності,
немає агента/тунелю, немає інших вендорів.

## 4. MikroTik RouterOS API

Джерела: help.mikrotik.com API, REST API, Configuration Management, Fetch, WinBox. Нова документація
переїжджає на manual.mikrotik.com.

### Binary API (TCP 8728, TLS 8729)
- Слово = довжина + байти. Довжина: `<0x80` 1 байт; `<0x4000` 2 байти `|0x8000`; `<0x200000` 3 байти `|0xC00000`;
  `<0x10000000` 4 байти `|0xE0000000`; інакше `0xF0` + 4 байти. Big-endian. Перший байт `>=0xF8` зарезервований.
- Речення = слова + порожнє слово. Команда = шлях CLI через `/` (`/interface/print`).
  Атрибути `=name=value`, `.tag=N`, `.proplist=a,b`. Запити `?name=x`, `?>name=x`, `?-name`, `?#|` (стекові
  операції). Регулярних виразів немає.
- Відповіді: `!re`, `!done`, `!trap` (`=message=`, `=category=` 0–7), `!fatal`, `!empty` (7.18+).
- Логін 6.43+: `/login =name= =password=` одним реченням (пароль відкритим текстом → лише 8729 поза
  довіреною мережею). Без сертифіката API-SSL вимагає anonymous DH: у `QSslSocket` доведеться явно задати шифри.
- **Теги** дають змогу мультиплексувати багато команд в одному сокеті.
- **Стримінг**: `/…/listen` (видалені елементи з `=.dead=yes`), скасування `/cancel =tag=N`.
  `monitor-traffic` з `interval`, `follow` [перевірити].
- `.proplist` із суфіксом `.oid` повертає SNMP OID властивості.
- Готові клієнти: C++17 `aymanalqadhi/tikpp`, C `haakonnessjoen/librouteros-api`. Протокол простий, власний
  Qt-клієнт на `QSslSocket` — ~400 рядків.

### REST API (RouterOS 7.1+, `https://<router>/rest/...`)
- HTTP Basic. GET=print, PUT=add, PATCH=set, DELETE=remove, POST=будь-яка команда (`/rest/ip/address/print` з
  `.proplist` і `.query`). Усі значення — рядки. Помилка: `{"error","message","detail"}`.
- Обмеження: **таймаут 60 с**, немає стримінгу (лише `once`), немає тегів. Для живих графіків потрібен binary API.
- Корисне: `POST /rest/export {"compact":"","file":"x.rsc"}`, `POST /rest/execute {"script":"..."}`,
  `/rest/interface/lte/monitor {"once":""}`, `/rest/interface/wifi/monitor`.

### Конфігурація та обслуговування
- `export` (типово compact, `show-sensitive`, `terse`, `path=`, з 7.13 `export where`). Не містить
  паролів, сертифікатів, SSH-ключів. `import file=… dry-run`. Файли `*.auto.rsc` виконуються після завантаження через FTP/SFTP.
- Safe mode у CLI (Ctrl+X) відкочує зміни в разі обриву сеансу; підтримку в API не описано [перевірити].
- `/system/backup/save`, `/system/package/update/check-for-updates` + `install`,
  `/system/routerboard/upgrade` (firmware плати) [перевірити].
- **`/console/inspect request=child,syntax`** у v7 віддає дерево меню і синтаксис команд [перевірити] —
  кандидат на генерацію сторінок налаштувань так само, як `ApiSpec` робить це для RutOS.

### Discovery та SNMP
- MNDP: UDP 5678, TLV (тип 2 байти, довжина 2 байти): 1 MAC, 5 Identity, 7 Version, 8 Platform, 10 Uptime,
  11 Software-ID, 12 Board, 14 Unpack, 15 IPv6, 16 Interface, 17 IPv4 [перевірити].
- SNMP: enterprise `1.3.6.1.4.1.14988` (MIKROTIK-MIB): здоров'я (температура, напруга), бездротові клієнти,
  оптика [перевірити список OID].
- Тестовий стенд без заліза: **CHR** (Cloud Hosted Router) — безплатна VM-версія RouterOS.

## 5. Ubiquiti

Ubiquiti — це не один API, а кілька сімейств. Ключовий архітектурний наслідок: **контролер = джерело
багатьох пристроїв**, а не один пристрій.

### UniFi Network (контролер / консоль UniFi OS)
- **Офіційний Integration API** [перевірити шляхи]: ключ створюється в консолі (Integrations), заголовок
  `X-API-KEY`, база `https://<console>/proxy/network/integration/v1/`: `sites`, `sites/{id}/devices`,
  `sites/{id}/devices/{id}/statistics/latest`, `sites/{id}/clients`, дії з пристроями (restart,
  power-cycle порту).
- **Вибрано внутрішній («легасі») API** (2026-12-22): в офіційному немає лічильників портів, LLDP, температури та
  резервних копій. Ключ `X-API-KEY` приймають обидва. UniFi OS розпізнається за `GET /`: 200 без `<base href="/manage/">`.
  Адреса шлюзу-консолі всередині мережі — `lan_ip` (`ip` у неї зовнішній), в USG цього поля немає (за типами unpoller).
  Імена полів узято з aiounifi та unpoller, на справжньому контролері не звірено.
- **Легасі (неофіційний) API** (підтверджено ubntwiki + Art-of-WiFi/UniFi-API-client):
  - логін: класичний контролер `POST :8443/api/login`; UniFi OS `POST :443/api/auth/login`, усі виклики
    з префіксом `/proxy/network`; cookie + `X-CSRF-Token` для системних операцій. API-ключ консолі дає змогу
    обійтися без логіна. Обліковий запис має бути локальним і без MFA.
  - моніторинг: `api/s/{site}/stat/device`, `stat/sta` (клієнти), `stat/health`, `stat/sysinfo`,
    `stat/report/{5minutes|hourly|daily}.{site|user|ap}`.
  - керування: `cmd/devmgr` (`restart`, `upgrade`, `upgrade-external`, `adopt`, `force-provision`,
    `power-cycle`+`port_idx`, `set-locate`, `migrate`), `cmd/stamgr` (`block-sta`, `kick-sta`),
    `cmd/backup` + `dl/autobackup/*.unf`, `rest/wlanconf`, `rest/setting`.
  - У Network 11.x прибрано `stat/event`, `stat/alarm`, `list_dashboard`, статистика переїхала на новий рушій.
    Легасі-API ламається між версіями: робити його запасним шляхом.
  - Команди частини 2 (2026-12-22, за Client.php 2.4.3, aiounifi та unpoller; на справжньому контролері не звірено):
    - PoE: `PUT rest/device/{device_id}` з `{"port_overrides":[…]}` замінює список цілком; `poe_mode` — auto,
      pasv24, passthrough, off. `power-cycle` діє лише на порт, який живить.
    - прошивка: `cmd/devmgr {"cmd":"upgrade","mac"}`; поля `upgradable`, `upgrade_to_firmware`; `state` 4 — встановлює.
      Перевірка новинок: `cmd/productinfo {"cmd":"check-firmware-update"}`; відсотків перебігу немає.
    - резервна копія: `cmd/backup {"cmd":"backup","days":0}` → `data[0].url`, шлях `/dl/…` (на UniFi OS з префіксом).
      Поле `url` і зміст `days` (0 — лише налаштування, −1 — усе) — з пам'яті: **звірити насамперед**.
    - журнал: `POST /v2/api/site/{site}/system-log/all` з `pageNumber`, `pageSize`, `timestampFrom/To` (мс); відповідь без
      `meta`: `data`, `total_page_count`; у `message_raw` мітки `{DEVICE}`, їхні імена в `parameters`. Старі версії:
      `stat/event`.
    - заблоковані: `rest/user`, поле `blocked`; де клієнт був — `last_uplink_mac` (лише нові версії, з пам'яті).
  - WebSocket подій `/proxy/network/wss/s/{site}/events` [перевірити].
- **Site Manager (хмара)**: ключі на unifi.ui.com, `https://api.ui.com/v1/hosts`, `/v1/sites`, `/v1/devices`
  [перевірити шляхи]; можна проксувати виклики до консолі через хмару (+~800 мс). Ліміт ~10 000 запитів/хв,
  429 + `Retry-After`. Дає доступ до консолей за NAT без VPN.

### UISP (колишній UNMS)
Зібрано за відкритими клієнтами (unms-exporter, LibreQoS, uisp-mcp, MonSansFil/unms), на справжньому UISP не перевірено.
Точний опис кожен сервер віддає сам: `https://<uisp>/nms/api-docs/` — **звірити насамперед**.
- `https://<uisp>/nms/api/v2.1/`, заголовок `x-auth-token`. Токен: Settings → Users → API tokens, лише читання або
  читання і запис. 401 — токен не прийнято, 403 — немає прав, 429 — занадто часто; помилка `{statusCode, error, message}`.
- Вхід паролем: `POST user/login` `{username, password, sessionTimeout}` (мс), токен у заголовку відповіді `x-auth-token`.
  Що приходить за другого фактора і `POST user/logout` — з пам'яті.
- `GET devices?withInterfaces=true` — усе одразу: `identification` (id, ім'я, MAC, модель, type, role, status, site),
  `overview` (status, uptime, cpu і ram у відсотках, сигнал, частота, `downlinkCapacity` у біт/с, distance у метрах,
  stationsCount), `firmware`, `attributes` (ssid, apDevice), `interfaces` (лічильники `rxbytes`/`txbytes`, `poePower`,
  `currentSpeed` «1000-full», `stations`). Одиниці `rxrate`/`txrate` неясні: у README unms-exporter — байти.
- Сайт буває `site` і `endpoint` (місце клієнта, `parent` — вежа).
- `data-links` (`from`/`to`: device, site, interface), `nms/version` (`{version}`), `sites`, `outages`,
  `devices/{id}/statistics?interval=`, `devices/{id}/backups`, `firmwares`, `tasks`.
- `logs?count&page&deviceId&level&query&tag` — `{items, pagination}`; поля запису (`level, message, timestamp, tags,
  device, site`) з пам'яті.
- Перезавантаження `POST devices/{id}/restart` — з пам'яті, в жодному прочитаному клієнті не знайдено.

### Пристрої напряму [перевірити]
- airOS 8 (airMAX), за відкритими проєктами (python-airos та ін.): `POST /api/auth` JSON → cookie `AIROS_*` + заголовок
  `X-CSRF-ID`, далі потрібні обидва; `GET /status.cgi` (JSON: host, wireless зі станціями в `sta[]`, interfaces з
  лічильниками; `polling.dl_capacity/ul_capacity` у кбіт/с). Перезавантаження: `POST /reboot.cgi`, `reboot=yes` → `{"ok":true}`.
- airOS 6: на `/api/auth` відповідає 404. `GET /login.cgi` дає cookie, `POST /login.cgi` (`username, password, uri`)
  у разі успіху — 302, у разі відмови — знову форма. У `status.cgi` немає станцій і лічильників; вони в `/sta.cgi` і
  `/iflist.cgi` [з пам'яті, перевірити на приладі]. `ccq` у десятих частках відсотка.
- EdgeOS (EdgeRouter): веб-логін, `/api/edge/get.json`, `/api/edge/data.json?data=…`, WebSocket статистики;
  конфігурація через SSH (`show configuration commands`, vyatta).
- Discovery: UDP 10001, запити `01 00 00 00` (v1) і `02 08 00 00` / `02 0a 00 00` (v2; джерела розходяться), на
  broadcast і multicast 233.89.188.1. Відповідь: версія, команда, довжина (2 байти, BE), TLV (тип 1 байт, довжина 2 байти):
  0x01 MAC, 0x02 MAC+IPv4, 0x03 прошивка, 0x0A uptime, 0x0B ім'я, 0x0C платформа, 0x0D ESSID, 0x14/0x15 модель,
  0x16 версія (v2), 0x17 заводські налаштування (v2).

## 6. Інші джерела, які варто мати на увазі
- **Teltonika RMS** (хмарний API парку Teltonika) [перевірити] — доступ до маршрутизаторів за CGNAT без VPN.
- **OpenWrt**: ubus JSON-RPC через `uhttpd-mod-ubus` / rpcd — та сама база, що й у RutOS.
- **Generic SNMP** (IF-MIB, HOST-RESOURCES-MIB, ENTITY-MIB, LLDP-MIB, BRIDGE-MIB): закриває читання для
  будь-якого вендора (Cisco, HP/Aruba, Huawei, TP-Link, Juniper).
- **NETCONF/RESTCONF/gNMI**: Cisco/Juniper/Arista — наступний рівень, коли знадобиться enterprise.
- Контролери: TP-Link Omada, Cambium cnMaestro, Ruijie Cloud, Keenetic — той самий патерн «контролер = джерело».
