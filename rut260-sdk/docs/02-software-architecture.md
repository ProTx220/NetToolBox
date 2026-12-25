# RutOS на RUT260 — програмна архітектура

RutOS — це OpenWrt 21.02 + власний шар Teltonika: ядро 5.15, свої демони (модем, I/O,
LED, FOTA), REST API на Lua і WebUI на Vue 3 замість LuCI. Усе, що нижче, перевірено за вихідним кодом
GPL `RUT2M_R_GPL_00.07.24.8` і відповідями справжнього RUT260.

## 1. Шари

```
┌──────────────────────────────────────────────────────────────────────────┐
│ Клієнти: браузер (WebUI Vue 3) · TeltoBox · RMS · curl/скрипти           │
└──────────────┬───────────────────────────────────────────┬───────────────┘
               │ HTTPS 443 /api/*  (JWT Bearer)             │ SSH 22 (dropbear)
┌──────────────▼──────────────────────┐     ┌───────────────▼─────────────┐
│ uhttpd + uhttpd_api_subscriber.so   │     │ ash (busybox), ubus, uci,   │
│ api-core (Lua/LuaJIT, vuci.so)      │     │ opkg, logread, gsmctl …     │
│  /usr/lib/lua/api/services/*.lua    │     └───────────────┬─────────────┘
│  маршрути: /usr/share/vuci/path.d   │                     │
│  права:    /usr/share/rpcd/acl.d    │                     │
└──────────────┬──────────────────────┘                     │
               │ ubus (unix socket /var/run/ubus/ubus.sock) │
┌──────────────▼────────────────────────────────────────────▼─────────────┐
│ ubusd — шина IPC.  Об'єкти: system, network.*, uci, service, gsm,       │
│ gsm.modem0, ioman.gpio.din1/dout1, ledman, mnfinfo, rms, iwinfo …       │
├─────────────────────────────────────────────────────────────────────────┤
│ Демони: procd (PID 1) · netifd · gsmd/mobifd (модем) · iomand (I/O)     │
│ ledman · rut_fota · rms (rms_mqtt) · dnsmasq · hostapd/wpa_supplicant   │
│ firewall (iptables) · mwan3 · ntpclient · events/port_eventsd …         │
├─────────────────────────────────────────────────────────────────────────┤
│ UCI: /etc/config/*  (overlay jffs2, переживає перезавантаження)         │
├─────────────────────────────────────────────────────────────────────────┤
│ musl libc · libubox · libubus · libuci · libjson-c · libopenssl ·       │
│ libcurl · libgpiod · libsqlite3 · libmosquitto · luajit2 · ucode        │
├─────────────────────────────────────────────────────────────────────────┤
│ Linux 5.15.200 (ramips/mt76x8): mt7603 Wi-Fi, ESW switch, gobinet/qmi,  │
│ squashfs + jffs2 overlay, gpio-keys, gpio-leds, spi-nor                 │
├─────────────────────────────────────────────────────────────────────────┤
│ U-Boot (tlt-rut2m) · MT7628AN · 128 МБ RAM · 16 МБ SPI NOR              │
└─────────────────────────────────────────────────────────────────────────┘
```

## 2. Завантаження

1. **U-Boot** (`u-boot`, 128 КБ) → перевіряє кнопку Reset (режим bootloader, HTTP 192.168.1.1),
   завантажує uImage з `firmware`.
2. **Ядро** з `console=ttyS0,115200 root=/dev/mtdblock5`; DTB вбудований (`mt7628an_teltonika_rut2m`).
3. **preinit** (`/lib/preinit/*`): монтує overlay, `84_set_password` задає пароль
   (`admin01` або унікальний з mnfinfo для batch ≥ 1), failsafe.
4. **procd** (PID 1) запускає `/etc/rc.d/S*` по порядку, потім стежить за сервісами (respawn).
5. `uci-defaults` (`/etc/uci-defaults/*`) — одноразові скрипти першого завантаження / після встановлення пакета.

## 3. Ключові підсистеми і як до них звертатися зі свого пакета

| Підсистема | Де живе | Як користуватися |
|---|---|---|
| Конфігурація | `/etc/config/<name>` (UCI) | `uci get/set/commit`, `libuci`, Lua `uci` |
| Шина IPC | `ubusd` | `ubus list / call / listen / send`, `libubus`, Lua `ubus` |
| Сервіси | `procd` + `/etc/init.d/*` (`USE_PROCD=1`) | `procd_open_instance`, respawn, тригери на зміни UCI |
| Мережа | `netifd` | `ubus call network.interface.<x> status`, hotplug `/etc/hotplug.d/iface/` |
| Модем | `gsmd` (+ `mobifd`, `gsmctl`) | `gsmctl -q` (RSSI), `gsmctl -A 'AT…'`, `ubus call gsm.modem0 …` |
| I/O | `iomand` | `ubus call ioman.gpio.din1 status`, `… dout1 update '{"value":"1"}'`, `libioman` |
| LED | `ledman` | ubus `ledman`, `/sys/class/leds/*` |
| Відомості про плату | `mnfinfo`, `/etc/board.json` | `mnf_info`, `ubus call system board` |
| Журнал | `logd` (кільцевий буфер у RAM) + `event-log` (flash) | `logger -t myapp …`, `logread -e myapp` |
| SMS | `gsmd` + `sms_utils` | `gsmctl -S -s "<номер> <текст>"`, REST `/api/messages/*` |
| Пакети | `opkg` + Package Manager (REST `/api/package_manager/*`) | `opkg install /tmp/x.ipk` |
| Прошивка | `rut_fota`, `sysupgrade` | REST `/api/firmware/*` |
| Віддалене керування | RMS (`rms_mqtt`) | — |

### 3.1 ubus-об'єкти, корисні пакетам

```sh
ubus list                                   # усе, що опубліковано
ubus call system board                      # модель, ядро, target
ubus call system info                       # uptime, RAM, load
ubus call network.interface.lan status
ubus call network.interface.mob1s1a1 status # мобільний інтерфейс (SIM1, APN1)
ubus call ioman.gpio.din1 status
ubus call ioman.gpio.dout1 update '{"value":"1"}'
ubus listen                                 # потік подій шини
```

`iomand` публікує об'єкти `ioman.<тип>.<ім'я>` (на RUT260: `ioman.gpio.din1`, `ioman.gpio.dout1`)
з методами `status` і `update`. Демон сам тримає GPIO через libgpiod; для C є `libioman`
(заголовок `package/teltonika/iomand/bin/include/libioman.h`).

### 3.2 Мобільний інтерфейс

Імена: `mob1s1a1` = модем 1, SIM 1, APN 1. Модем `1-1` (USB-шлях). Протокол `gobinet`/`wwan`.
Зміни стану — hotplug `iface` (`ACTION=ifup/ifdown`, `INTERFACE=mob1s1a1`).

## 4. REST API (api-core)

* Вебсервер: **uhttpd** (443/80) з плагіном `uhttpd_api_subscriber.so`, який передає `/api/*`
  у Lua-рушій `api-core` (`/sbin/api`, модуль `vuci.so`, LuaJIT).
* Автентифікація: `POST /api/login {"username","password"}` → `data.token` (JWT), живе ~300 с;
  далі заголовок `Authorization: Bearer <token>`. `POST /api/logout`.
* Формат відповіді: `{"success": true, "data": …}` або `{"success": false, "errors": [{code, error, source, section}]}`.
* Угоди: `GET /api/<svc>/config[/<id>]`, `PUT /api/<svc>/config/<id> {"data":{…}}`,
  `POST /api/<svc>/config`, `DELETE /api/<svc>/config {"data":[ids]}`,
  `GET /api/<svc>/status`, `POST /api/<svc>/actions/<name> {"data":{…}}`.
* Повна специфікація OpenAPI для конкретної прошивки: `https://developers.teltonika-networks.com/docs/<fw>_v<api>.json`
  (індекс `…/docs/available-docs.json`). Для RUT260 7.24.3 — `7.24.3_v1.16.3.json`.

Власний ендпоінт додає пакет `vuci-app-<x>-api` (див. [04-package-development.md](04-package-development.md)):

| Файл | Роль |
|---|---|
| `/usr/lib/lua/api/services/<x>.lua` | обробник: `ConfigService` (CRUD над UCI) або `FunctionService` (GET_TYPE_*, actions, upload) |
| `/usr/share/vuci/path.d/<x>.json` | маршрут: `{ "/<x>/{service_group}/{?sid}": "services/<x>" }` |
| `/usr/share/rpcd/acl.d/<x>.json` | права: які шляхи доступні на read/write для групи |
| `/usr/share/vuci/menu.d/<x>.json` | (UI-пакет) пункт меню WebUI → Vue-компонент |

## 5. WebUI (VuCI)

* Vue 3 SPA, збирається Vite (`package/feeds/vuci/vite.config.ts`). Компоненти Teltonika:
  `tlt-card`, `tlt-form`, `tlt-form-item-input`, `tlt-button`, `tlt-upload`, `vuci-form`,
  `vuci-typed-section`, `vuci-named-section`, `vuci-form-item-switch/select/input/dummy` …
* Глобальні помічники в компонентах: `this.$axios` (уже авторизований), `this.$t()` (i18n),
  `this.$spin()`, `this.$message.success/error()`.
* Кожен застосунок = пара пакетів `vuci-app-<x>-ui` + `vuci-app-<x>-api`; імена мають збігатися.
* Збирання UI потребує Node.js ≥ 20 і npm ≥ 10.5 на хості.

## 6. Package Manager і формат пакетів

* Звичайний `.ipk` (`ar`/`tar.gz` з `control.tar.gz` + `data.tar.gz`), архітектура `mipsel_24kc`.
  Встановлюється через `opkg install` по SSH.
* **Пакет Package Manager** = `<name>.tar.gz` у `bin/packages/mipsel_24kc/zipped_packages/`,
  усередині — сам ipk, усі його залежності, яких немає в прошивці, та info-файли
  (`tlt_name`, `Router`, `Firmware`, `ipk_deps`…), підписані `usign`.
  Збирається через `make pm` за списком `ipk_packages.json`. Завантажується через WebUI
  (System → Package Manager → Upload) або `POST /api/package_manager/actions/upload_package`.
* Щоб пакет було видно в Package Manager, у Makefile головного пакета задаються
  `PKG_TLT_NAME` і `PKG_ROUTER:=$(TLT_PLATFORM_NAME)` (для VuCI: `APP_TLT_NAME`, `APP_ROUTER`),
  і лише тоді, коли пакет зібрано як модуль `[M]`.
* Підпис: пакет із вашого SDK підписаний **вашим** ключем (`key-build`), тому WebUI покаже
  «Unauthorized» і попросить підтвердити встановлення. Це нормально.
* Після оновлення прошивки з «Keep settings» та ввімкненим *Package Restore* маршрутизатор
  перевстановлює пакети **з репозиторію Teltonika** — ваші власні пакети треба
  ставити заново (або вбудувати у власну прошивку).
* `opkg` на маршрутизаторі дивиться в репозиторій Teltonika для цієї прошивки; сумісність пакетів
  гарантована лише з тією версією прошивки, з чийого GPL їх зібрано (ABI бібліотек,
  версії ядра для `kmod-*`). **Збирайте з GPL тієї самої версії, що стоїть на маршрутизаторі.**

## 7. Сумісність версій

| Що | Вимога |
|---|---|
| Користувацькі програми (C, без kmod) | зібрані тим самим toolchain (GCC 8.4/musl) і з тими самими версіями бібліотек → зазвичай працюють у межах гілки 07.2x; надійно — тієї самої версії |
| Модулі ядра `kmod-*` | **строго** та сама версія прошивки (vermagic ядра 5.15.200 + конфігурація) |
| Shell / Lua / ucode | від версії майже не залежать, якщо не використовують нові ubus-методи |
| VuCI UI | зібраний під конкретну `vuci-ui-core`; тримайте версії однаковими |

На тестовому маршрутизаторі зараз `RUT2M_R_00.07.24.3`, останній GPL — `00.07.24.8`. Перед встановленням
своїх пакетів оновіть маршрутизатор до 07.24.8 (або завантажте GPL 07.24.3 з архіву Teltonika).

## 8. Обмеження, про які не можна забувати

* ≈ 3 МБ вільного flash, ≈ 30–40 МБ вільної RAM, 1 ядро 580 МГц без FPU.
* `libstdcpp` у прошивку **не входить** (`=m`): пакет на C++ потягне ще ~1 МБ залежностей. Пишіть на C,
  shell, Lua (LuaJIT уже є) або ucode.
* Python і Java є лише як пакети для встановлення (десятки МБ) — на RUT260 практично
  недоступні через брак місця.
* Не пишіть часто у flash; усе тимчасове — у `/tmp`, `/var` (tmpfs).
* `iomand`, `gsmd`, `ledman` володіють своїм залізом — працюйте через ubus, а не напряму.
