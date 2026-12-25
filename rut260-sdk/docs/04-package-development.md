# Розробка пакетів для RUT260

## 1. Вибір технології

| Потрібно | Чим писати | Чому |
|---|---|---|
| Скрипт / сервіс-«клей» (реакція на I/O, SMS, події мережі) | **ash + jshn + ubus** | нічого компілювати, `PKGARCH:=all`, пакет 2–5 КБ |
| Утиліта зі складнішою логікою | **Lua (LuaJIT 2.1)** + прив'язки `ubus`/`uci` | інтерпретатор і прив'язки вже в прошивці |
| Довгоживучий демон, протоколи, продуктивність | **C** + libubox/libubus/libuci | бінарний файл 20–60 КБ, мінімум RAM |
| Сторінка у WebUI + REST API | **VuCI app**: Lua API + Vue 3 UI | так влаштовані всі штатні розділи WebUI |
| Готове ПЗ з OpenWrt | пакет з feed `packages` | `./rsdk make menuconfig` → `M` → `./rsdk build <pkg>` |
| C++ | можна, але `libstdcpp` немає в прошивці → +~1 МБ до пакета | уникайте на 16 МБ flash |
| Python / Java / Node | практично ні: інтерпретатори займають десятки МБ | — |
| Модуль ядра | `kmod-*` лише з GPL **тієї самої** версії, що на маршрутизаторі | vermagic 5.15.200 |

## 2. Анатомія пакета

```
packages/<name>/
├── Makefile          опис пакета OpenWrt (обов'язково)
├── pm.json           запис для ipk_packages.json → make pm (якщо потрібен Package Manager)
├── src/              вихідний код (C) — копіюється в build_dir у Build/Prepare
└── files/            файли як є: init-скрипт, UCI-конфіг, скрипти
```

Правило SDK: **ім'я каталогу = `PKG_NAME`**. `rsdk sync` копіює `packages/*` у
`package/rut260-sdk/` дерева GPL, а `vuci-apps/*` — у `package/feeds/vuci/` (поруч з `api.mk`/`app.mk`,
на які посилаються Makefile'и VuCI через `../`), вмикає їх як `=m` і робить `make defconfig`.

Чому не окремий feed: `make pm` (`scripts/prepare_tlt_pm_packages.sh`) шукає головний ipk
лише в `bin/packages/<arch>/{base,vuci,packages}`, а пакети зі стороннього feed потрапили б у
`bin/packages/<arch>/<feed>/`.

### 2.1 Makefile (C)

```make
include $(TOPDIR)/rules.mk

PKG_NAME:=my-daemon
PKG_VERSION:=1.0.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT

include $(INCLUDE_DIR)/package.mk

define Package/my-daemon
  SECTION:=utils
  CATEGORY:=RUT260 SDK              # розділ у menuconfig
  TITLE:=My daemon
  DEPENDS:=+libubox +libubus         # «+» = вибрати залежність автоматично
  # Видимість у WebUI Package Manager — лише в головного пакета і лише за =m:
  ifneq (,$(filter m,$(CONFIG_PACKAGE_my-daemon))$(DUMP))
    PKG_TLT_NAME:=My daemon          # ім'я у списку Package Manager
    PKG_ROUTER:=$(TLT_PLATFORM_NAME) # платформа (RUT2M)
  endif
endef

define Package/my-daemon/conffiles   # не перезаписуються під час оновлення пакета
/etc/config/my_daemon
endef

define Build/Prepare
	$(INSTALL_DIR) $(PKG_BUILD_DIR)
	$(CP) ./src/* $(PKG_BUILD_DIR)/
endef

define Build/Compile
	$(MAKE) -C $(PKG_BUILD_DIR) CC="$(TARGET_CC)" \
		CFLAGS="$(TARGET_CFLAGS) $(TARGET_CPPFLAGS)" LDFLAGS="$(TARGET_LDFLAGS)"
endef

define Package/my-daemon/install
	$(INSTALL_DIR) $(1)/usr/sbin $(1)/etc/init.d $(1)/etc/config
	$(INSTALL_BIN)  $(PKG_BUILD_DIR)/my-daemon $(1)/usr/sbin/
	$(INSTALL_BIN)  ./files/my-daemon.init     $(1)/etc/init.d/my-daemon
	$(INSTALL_CONF) ./files/my_daemon.config   $(1)/etc/config/my_daemon
endef

$(eval $(call BuildPackage,my-daemon))
```

* Відступи в `define … endef` з командами — **табуляція**.
* Для коду з CMake: `include $(INCLUDE_DIR)/cmake.mk` після `package.mk`, `Build/Compile` не потрібен.
  `cmake.mk` від Teltonika сам додає `-D$(TLT_PLATFORM_NAME)_PLATFORM=1`.
* Для зовнішнього вихідного коду: `PKG_SOURCE`, `PKG_SOURCE_URL`, `PKG_HASH` (або `PKG_SOURCE_PROTO:=git`,
  `PKG_SOURCE_VERSION`, `PKG_MIRROR_HASH`) — як у будь-якому пакеті OpenWrt.
* `TARGET_CPPFLAGS` уже містять `-DRUT2M_PLATFORM` і макроси можливостей (`-DMOBILE_SUPPORT`, `-DIO_SUPPORT`,
  `-DWIFI_SUPPORT` …) з `include/portable.mk` — їх можна використовувати в `#ifdef`.

### 2.2 Макроси встановлення

| Макрос | Права | Для чого |
|---|---|---|
| `$(INSTALL_DIR)` | 0755 | каталоги |
| `$(INSTALL_BIN)` | 0755 | програми, скрипти, init |
| `$(INSTALL_DATA)` | 0644 | дані |
| `$(INSTALL_CONF)` | 0600 | UCI-конфіги (можуть містити секрети) |

### 2.3 Сервіс procd

```sh
#!/bin/sh /etc/rc.common
START=95            # порядок у /etc/rc.d (після мережі та модема)
STOP=10
USE_PROCD=1

start_service() {
	config_load my_daemon
	local enabled; config_get_bool enabled main enabled 1
	[ "$enabled" -eq 1 ] || return 0
	procd_open_instance
	procd_set_param command /usr/sbin/my-daemon -x
	procd_set_param respawn 3600 5 5        # перезапуск у разі падіння
	procd_set_param stdout 1                 # stdout/stderr → logread
	procd_set_param stderr 1
	procd_close_instance
}

service_triggers() {
	procd_add_reload_trigger my_daemon       # uci commit my_daemon → перезапуск
}
```

Демон **не** повинен сам переходити у фон (no fork/daemon()) — procd тримає його у foreground.

### 2.4 UCI-конфіг

```
config main 'main'
	option enabled '1'
	option server 'mqtt.example.com'
	list topic 'a'
	list topic 'b'
```

Читання: shell `config_load/config_get/config_foreach`, Lua `uci.cursor():get()`, C `libuci`.
Зміна з CLI: `uci set my_daemon.main.server=x; uci commit my_daemon; reload_config`.

## 3. Робота з платформою RUT260 із пакета

### 3.1 Цифровий вхід/вихід

```sh
ubus call ioman.gpio.din1 status                       # {"value":"0",...}
ubus call ioman.gpio.dout1 update '{"value":"1"}'      # відкрити ключ OC
```

C: `ubus_lookup_id(ctx, "ioman.gpio.din1", &id)` + `ubus_invoke(ctx, id, "status", …)` —
див. `packages/rut260-hello/src/main.c`. Є і `libioman` (`package/teltonika/iomand/bin/include/libioman.h`).

### 3.2 Модем, SMS

```sh
gsmctl -q                     # рівень сигналу
gsmctl -A 'AT+CSQ'            # AT-команда напряму (модем MeigLink SLM828)
gsmctl -S -s "+380XXXXXXXXX текст"   # надіслати SMS
ubus list 'gsm*'              # об'єкти gsmd
```

Стан мобільного інтерфейсу: `ubus call network.interface.mob1s1a1 status`.
Події підключення: hotplug-скрипт `/etc/hotplug.d/iface/90-my-app` з
`[ "$INTERFACE" = mob1s1a1 ] && [ "$ACTION" = ifup ] && …`.

### 3.3 Журнал

`logger -t my-app "text"` (shell), `syslog()` (C), `os.execute("logger …")`/`nixio.syslog` (Lua).
Дивитися: `logread -e my-app -f`. Журнал у RAM, зберігається лише до перезавантаження.

### 3.4 Де зберігати дані

| Що | Куди |
|---|---|
| Налаштування | `/etc/config/<name>` (UCI) — пишеться у flash рідко |
| Стан, кеш, PID, сокети | `/var/run`, `/tmp` (tmpfs, RAM) |
| Великі/часті дані | лише RAM або зовнішній сервер; на RUT260 немає SD/USB |

## 4. VuCI: власна сторінка і REST API

Застосунок = два пакети з однаковим коренем імені:

```
vuci-apps/vuci-app-<x>-api/
├── Makefile                                   include ../api.mk
└── files/usr/
    ├── lib/lua/api/services/<x>.lua           обробник
    └── share/
        ├── vuci/path.d/<x>.json               маршрут → модуль
        └── rpcd/acl.d/<x>.json                права (read/write)
vuci-apps/vuci-app-<x>-ui/
├── Makefile                                   include ../app.mk, APP_TLT_NAME/APP_ROUTER
├── pm.json                                    { "...-ui": {name, vuci_dep: "...-api", base_dep: "..."} }
├── files/usr/share/vuci/menu.d/<x>.json       пункт меню: {"services/<x>": {title, index, view, acls}}
└── src/
    ├── Makefile                               npm install && npm run compile
    └── src/views/
        ├── Index                              список view: "services/<View>"
        └── services/<View>.vue                Vue 3 компонент
```

### 4.1 API (Lua)

Два базові класи з `api-core`:

**ConfigService** — CRUD над секціями UCI, валідація, хуки:

```lua
local ConfigService = require("api/ConfigService")
local S = ConfigService:new({ create = false, delete = false })
local sec = S:section("my_cfg", "main")   -- UCI config, тип секції
sec:make_primary()
local o = sec:option("server"); o.maxlength = 255
function o:validate(v) return #v > 0, "must not be empty" end
function S:PUT_after_commit_hook() os.execute("/etc/init.d/my reload") end
return S
```

→ `GET /api/<x>/config`, `GET|PUT /api/<x>/config/<id>`; відповіді `{"success":true,"data":…}`.
Доступні хуки `GET_*`, `POST_*`, `PUT_*`, `DELETE_*` (`_init_hook`, `_validate_hook`,
`_before_commit_hook`, `_after_commit_hook`, `_after_data_hook` …) — повний список у
`vuci-examples/vuci-app-example-api/.../config_example.lua` дерева GPL.

**FunctionService** — довільні GET/дії/завантаження файлів:

```lua
local FunctionService = require("api/FunctionService")
local F = FunctionService:new()
function F:GET_TYPE_status() return self:ResponseOK({ ok = true }) end   -- GET /api/<x>/status
function F:Do() return self:ResponseOK({ got = self.arguments.data.arg }) end
local a = F:action("do", F.Do)                                          -- POST /api/<x>/actions/do
local arg = a:option("arg"); arg.require = true
return F
```

Помилки: `self:add_critical_error(code, "message", "field")` / `self:add_error(…)`,
потім `return self:ResponseError()`. Модулі `ubus` та `uci` (Lua) доступні через `require`.

`path.d`: `[ { "/<x>/{service_group}/{?sid}": "services/<x>" } ]` (шлях без `/api`).
`acl.d`: група прав `"services/<x>"` з `read.api` / `write.api` — її ж указують у `menu.d` → `acls`.

Lua-файли API під час збирання мініфікуються і компілюються в байткод LuaJIT
(`CONFIG_VUCI_COMPILE_LUA=y`).

### 4.2 UI (Vue 3)

* Компоненти Teltonika: `tlt-card`, `tlt-button`, `tlt-form` (+ `custom-save`), `tlt-form-item-input`,
  `tlt-form-model-item`, `tlt-upload`; прив'язані до UCI: `vuci-form`, `vuci-typed-section`,
  `vuci-named-section`, `vuci-form-item-{input,switch,select,dummy}`.
* `this.$axios` — уже авторизований через JWT; `this.$t()` — переклад; `this.$spin()`; `this.$message.success/error()`.
* `compile-app-gpl.sh` збирає кожен view з `Index` в окремий плагін
  `<View>_<md5>.js(.gz)` і підставляє суфікс у `menu.d` (тому в `menu.d` має бути рівно один файл).
* На хості збирання потрібен Node.js ≥ 20.

Повний робочий приклад: `vuci-apps/vuci-app-rut260-hello-{api,ui}`.

## 5. Package Manager

`pm.json` поруч із Makefile головного пакета:

```json
{ "my-daemon": { "name": "my_daemon", "base_dep": "libfoo libbar" } }
```

| Ключ | Значення |
|---|---|
| ключ об'єкта | ім'я головного ipk (для VuCI — `…-ui`) |
| `name` | ім'я архіву `<name>.tar.gz` та ідентифікатор у Package Manager |
| `base_dep` | залежності з `bin/packages/<arch>/base` (включно з пакетами SDK), яких немає в прошивці |
| `packages_dep` | залежності з feed `packages` |
| `vuci_dep` | API-пакет VuCI |
| `third_party` | `true` — підписувати як сторонній |

Залежності, які вже є в прошивці (`=y` у `.config`), автоматично пропускаються.

```sh
./rsdk build my-daemon
./rsdk pm my-daemon          # → out/<ver>/my_daemon.tar.gz
```

Завантаження: WebUI → System → Package Manager → Upload (пакет «Unauthorized» — підписаний вашим ключем,
підтвердьте встановлення) або `python tools/rutapi.py pm-upload out/<ver>/my_daemon.tar.gz`.

## 6. Цикл розробки

```sh
./rsdk new c my-daemon          # або shell | lua | vuci
$EDITOR packages/my-daemon/src/main.c
./rsdk build my-daemon          # → out/00.07.24.8/my-daemon_0.1.0-1_mipsel_24kc.ipk
./rsdk deploy my-daemon --host 192.168.1.1
./rsdk ssh 'logread -e my-daemon; ubus call my-daemon status'
./rsdk remove my-daemon
```

Чек-лист перед релізом пакета:

- [ ] `PKG_VERSION`/`PKG_RELEASE` збільшено;
- [ ] `conffiles` перелічено (інакше оновлення зітре налаштування користувача);
- [ ] ніщо не пише у flash періодично;
- [ ] розмір ipk + залежностей вкладається у вільне місце (`df -h /overlay` на маршрутизаторі);
- [ ] зібрано з GPL тієї самої версії, що на цільових маршрутизаторах;
- [ ] сервіс коректно стартує після перезавантаження, а після `opkg remove` нічого не лишається
  (за потреби `postrm`/`prerm`: `define Package/<name>/prerm`).
