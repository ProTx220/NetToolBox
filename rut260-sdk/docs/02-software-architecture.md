# RutOS на RUT260 — программная архитектура

RutOS — это OpenWrt 21.02 + собственный слой Teltonika: ядро 5.15, свои демоны (модем, I/O,
LED, FOTA), REST API на Lua и WebUI на Vue 3 вместо LuCI. Всё, что ниже, проверено по исходникам
GPL `RUT2M_R_GPL_00.07.24.8` и ответам живого RUT260.

## 1. Слои

```
┌──────────────────────────────────────────────────────────────────────────┐
│ Клиенты: браузер (WebUI Vue 3) · TeltoBox · RMS · curl/скрипты           │
└──────────────┬───────────────────────────────────────────┬───────────────┘
               │ HTTPS 443 /api/*  (JWT Bearer)             │ SSH 22 (dropbear)
┌──────────────▼──────────────────────┐     ┌───────────────▼─────────────┐
│ uhttpd + uhttpd_api_subscriber.so   │     │ ash (busybox), ubus, uci,   │
│ api-core (Lua/LuaJIT, vuci.so)      │     │ opkg, logread, gsmctl …     │
│  /usr/lib/lua/api/services/*.lua    │     └───────────────┬─────────────┘
│  маршруты: /usr/share/vuci/path.d   │                     │
│  права:    /usr/share/rpcd/acl.d    │                     │
└──────────────┬──────────────────────┘                     │
               │ ubus (unix socket /var/run/ubus/ubus.sock) │
┌──────────────▼────────────────────────────────────────────▼─────────────┐
│ ubusd — шина IPC.  Объекты: system, network.*, uci, service, gsm,       │
│ gsm.modem0, ioman.gpio.din1/dout1, ledman, mnfinfo, rms, iwinfo …       │
├─────────────────────────────────────────────────────────────────────────┤
│ Демоны: procd (PID 1) · netifd · gsmd/mobifd (модем) · iomand (I/O)    │
│ ledman · rut_fota · rms (rms_mqtt) · dnsmasq · hostapd/wpa_supplicant  │
│ firewall (iptables) · mwan3 · ntpclient · events/port_eventsd …        │
├─────────────────────────────────────────────────────────────────────────┤
│ UCI: /etc/config/*  (overlay jffs2, переживает перезагрузку)            │
├─────────────────────────────────────────────────────────────────────────┤
│ musl libc · libubox · libubus · libuci · libjson-c · libopenssl ·       │
│ libcurl · libgpiod · libsqlite3 · libmosquitto · luajit2 · ucode        │
├─────────────────────────────────────────────────────────────────────────┤
│ Linux 5.15.200 (ramips/mt76x8): mt7603 Wi-Fi, ESW switch, gobinet/qmi, │
│ squashfs + jffs2 overlay, gpio-keys, gpio-leds, spi-nor                 │
├─────────────────────────────────────────────────────────────────────────┤
│ U-Boot (tlt-rut2m) · MT7628AN · 128 МБ RAM · 16 МБ SPI NOR              │
└─────────────────────────────────────────────────────────────────────────┘
```

## 2. Загрузка

1. **U-Boot** (`u-boot`, 128 КБ) → проверяет кнопку Reset (bootloader-режим, HTTP 192.168.1.1),
   грузит uImage из `firmware`.
2. **Ядро** с `console=ttyS0,115200 root=/dev/mtdblock5`; DTB встроен (`mt7628an_teltonika_rut2m`).
3. **preinit** (`/lib/preinit/*`): монтирует overlay, `84_set_password` задаёт пароль
   (`admin01` или уникальный из mnfinfo для batch ≥ 1), failsafe.
4. **procd** (PID 1) запускает `/etc/rc.d/S*` по порядку, затем следит за сервисами (respawn).
5. `uci-defaults` (`/etc/uci-defaults/*`) — разовые скрипты первой загрузки / после установки пакета.

## 3. Ключевые подсистемы и как к ним обращаться из своего пакета

| Подсистема | Где живёт | Как пользоваться |
|---|---|---|
| Конфигурация | `/etc/config/<name>` (UCI) | `uci get/set/commit`, `libuci`, Lua `uci` |
| Шина IPC | `ubusd` | `ubus list / call / listen / send`, `libubus`, Lua `ubus` |
| Сервисы | `procd` + `/etc/init.d/*` (`USE_PROCD=1`) | `procd_open_instance`, respawn, триггеры на изменения UCI |
| Сеть | `netifd` | `ubus call network.interface.<x> status`, hotplug `/etc/hotplug.d/iface/` |
| Модем | `gsmd` (+ `mobifd`, `gsmctl`) | `gsmctl -q` (RSSI), `gsmctl -A 'AT…'`, `ubus call gsm.modem0 …` |
| I/O | `iomand` | `ubus call ioman.gpio.din1 status`, `… dout1 update '{"value":"1"}'`, `libioman` |
| LED | `ledman` | ubus `ledman`, `/sys/class/leds/*` |
| Сведения о плате | `mnfinfo`, `/etc/board.json` | `mnf_info`, `ubus call system board` |
| Журнал | `logd` (кольцевой буфер в RAM) + `event-log` (flash) | `logger -t myapp …`, `logread -e myapp` |
| SMS | `gsmd` + `sms_utils` | `gsmctl -S -s "<номер> <текст>"`, REST `/api/messages/*` |
| Пакеты | `opkg` + Package Manager (REST `/api/package_manager/*`) | `opkg install /tmp/x.ipk` |
| Прошивка | `rut_fota`, `sysupgrade` | REST `/api/firmware/*` |
| Удалённое управление | RMS (`rms_mqtt`) | — |

### 3.1 ubus-объекты, полезные пакетам

```sh
ubus list                                   # всё, что опубликовано
ubus call system board                      # модель, ядро, target
ubus call system info                       # uptime, RAM, load
ubus call network.interface.lan status
ubus call network.interface.mob1s1a1 status # мобильный интерфейс (SIM1, APN1)
ubus call ioman.gpio.din1 status
ubus call ioman.gpio.dout1 update '{"value":"1"}'
ubus listen                                 # поток событий шины
```

`iomand` публикует объекты `ioman.<тип>.<имя>` (на RUT260: `ioman.gpio.din1`, `ioman.gpio.dout1`)
с методами `status` и `update`. Демон сам держит GPIO через libgpiod; для C есть `libioman`
(заголовок `package/teltonika/iomand/bin/include/libioman.h`).

### 3.2 Мобильный интерфейс

Имена: `mob1s1a1` = модем 1, SIM 1, APN 1. Модем `1-1` (USB-путь). Протокол `gobinet`/`wwan`.
Изменения состояния — hotplug `iface` (`ACTION=ifup/ifdown`, `INTERFACE=mob1s1a1`).

## 4. REST API (api-core)

* Веб-сервер: **uhttpd** (443/80) с плагином `uhttpd_api_subscriber.so`, который передаёт `/api/*`
  в Lua-движок `api-core` (`/sbin/api`, модуль `vuci.so`, LuaJIT).
* Аутентификация: `POST /api/login {"username","password"}` → `data.token` (JWT), живёт ~300 с;
  дальше заголовок `Authorization: Bearer <token>`. `POST /api/logout`.
* Формат ответа: `{"success": true, "data": …}` или `{"success": false, "errors": [{code, error, source, section}]}`.
* Конвенции: `GET /api/<svc>/config[/<id>]`, `PUT /api/<svc>/config/<id> {"data":{…}}`,
  `POST /api/<svc>/config`, `DELETE /api/<svc>/config {"data":[ids]}`,
  `GET /api/<svc>/status`, `POST /api/<svc>/actions/<name> {"data":{…}}`.
* Полная спецификация OpenAPI для конкретной прошивки: `https://developers.teltonika-networks.com/docs/<fw>_v<api>.json`
  (индекс `…/docs/available-docs.json`). Для RUT260 7.24.3 — `7.24.3_v1.16.3.json`.

Свой эндпоинт добавляется пакетом `vuci-app-<x>-api` (см. [04-package-development.md](04-package-development.md)):

| Файл | Роль |
|---|---|
| `/usr/lib/lua/api/services/<x>.lua` | обработчик: `ConfigService` (CRUD над UCI) или `FunctionService` (GET_TYPE_*, actions, upload) |
| `/usr/share/vuci/path.d/<x>.json` | маршрут: `{ "/<x>/{service_group}/{?sid}": "services/<x>" }` |
| `/usr/share/rpcd/acl.d/<x>.json` | права: какие пути доступны на read/write для группы |
| `/usr/share/vuci/menu.d/<x>.json` | (UI-пакет) пункт меню WebUI → Vue-компонент |

## 5. WebUI (VuCI)

* Vue 3 SPA, собирается Vite (`package/feeds/vuci/vite.config.ts`). Компоненты Teltonika:
  `tlt-card`, `tlt-form`, `tlt-form-item-input`, `tlt-button`, `tlt-upload`, `vuci-form`,
  `vuci-typed-section`, `vuci-named-section`, `vuci-form-item-switch/select/input/dummy` …
* Глобальные хелперы в компонентах: `this.$axios` (уже авторизован), `this.$t()` (i18n),
  `this.$spin()`, `this.$message.success/error()`.
* Каждое приложение = пара пакетов `vuci-app-<x>-ui` + `vuci-app-<x>-api`; имена должны совпадать.
* Сборка UI требует Node.js ≥ 20 и npm ≥ 10.5 на хосте.

## 6. Package Manager и формат пакетов

* Обычный `.ipk` (`ar`/`tar.gz` с `control.tar.gz` + `data.tar.gz`), архитектура `mipsel_24kc`.
  Ставится `opkg install` по SSH.
* **Пакет Package Manager** = `<name>.tar.gz` в `bin/packages/mipsel_24kc/zipped_packages/`,
  внутри — сам ipk, все его не входящие в прошивку зависимости и info-файлы
  (`tlt_name`, `Router`, `Firmware`, `ipk_deps`…), подписанные `usign`.
  Собирается `make pm` по списку `ipk_packages.json`. Загружается через WebUI
  (System → Package Manager → Upload) или `POST /api/package_manager/actions/upload_package`.
* Чтобы пакет был виден в Package Manager, в Makefile главного пакета задаются
  `PKG_TLT_NAME` и `PKG_ROUTER:=$(TLT_PLATFORM_NAME)` (для VuCI: `APP_TLT_NAME`, `APP_ROUTER`),
  и только когда пакет собран как модуль `[M]`.
* Подпись: пакет из вашего SDK подписан **вашим** ключом (`key-build`), поэтому WebUI покажет
  «Unauthorized» и попросит подтвердить установку. Это нормально.
* После обновления прошивки с «Keep settings» и включённым *Package Restore* роутер
  переустанавливает пакеты **из репозитория Teltonika** — ваши собственные пакеты нужно
  ставить заново (или встроить в собственную прошивку).
* `opkg` на роутере смотрит в репозиторий Teltonika для этой прошивки; совместимость пакетов
  гарантирована только с той версией прошивки, из чьего GPL они собраны (ABI библиотек,
  версии ядра для `kmod-*`). **Собирайте из GPL той же версии, что стоит на роутере.**

## 7. Совместимость версий

| Что | Требование |
|---|---|
| Пользовательские программы (C, без kmod) | собраны тем же toolchain (GCC 8.4/musl) и против тех же версий библиотек → обычно работают в пределах ветки 07.2x; надёжно — той же версии |
| Модули ядра `kmod-*` | **строго** та же версия прошивки (vermagic ядра 5.15.200 + конфиг) |
| Shell / Lua / ucode | от версии почти не зависят, если не используют новые ubus-методы |
| VuCI UI | собран против конкретной `vuci-ui-core`; держите версии совпадающими |

На тестовом роутере сейчас `RUT2M_R_00.07.24.3`, последний GPL — `00.07.24.8`. Перед установкой
своих пакетов обновите роутер до 07.24.8 (или скачайте GPL 07.24.3 из архива Teltonika).

## 8. Ограничения, о которых нельзя забывать

* ≈ 3 МБ свободного flash, ≈ 30–40 МБ свободной RAM, 1 ядро 580 МГц без FPU.
* `libstdcpp` в прошивку **не входит** (`=m`): C++-пакет потянет ещё ~1 МБ зависимостей. Пишите на C,
  shell, Lua (LuaJIT уже есть) или ucode.
* Python и Java есть только как устанавливаемые пакеты (десятки МБ) — на RUT260 практически
  недоступны по месту.
* Не пишите часто во flash; всё временное — в `/tmp`, `/var` (tmpfs).
* `iomand`, `gsmd`, `ledman` владеют своим железом — работайте через ubus, а не напрямую.
