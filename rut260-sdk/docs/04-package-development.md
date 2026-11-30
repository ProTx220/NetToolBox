# Разработка пакетов для RUT260

## 1. Выбор технологии

| Нужно | Чем писать | Почему |
|---|---|---|
| Скрипт / сервис-«клей» (реакция на I/O, SMS, события сети) | **ash + jshn + ubus** | ничего компилировать, `PKGARCH:=all`, пакет 2–5 КБ |
| Утилита с логикой посложнее | **Lua (LuaJIT 2.1)** + `ubus`/`uci` биндинги | интерпретатор и биндинги уже в прошивке |
| Долгоживущий демон, протоколы, производительность | **C** + libubox/libubus/libuci | 20–60 КБ бинарь, минимум RAM |
| Страница в WebUI + REST API | **VuCI app**: Lua API + Vue 3 UI | так устроены все штатные разделы WebUI |
| Готовый софт из OpenWrt | пакет из feed `packages` | `./rsdk make menuconfig` → `M` → `./rsdk build <pkg>` |
| C++ | можно, но `libstdcpp` не в прошивке → +~1 МБ к пакету | избегайте на 16 МБ flash |
| Python / Java / Node | практически нет: интерпретаторы десятки МБ | — |
| Модуль ядра | `kmod-*` только из GPL **той же** версии, что на роутере | vermagic 5.15.200 |

## 2. Анатомия пакета

```
packages/<name>/
├── Makefile          описание пакета OpenWrt (обязательно)
├── pm.json           запись для ipk_packages.json → make pm (если нужен Package Manager)
├── src/              исходники (C) — копируются в build_dir в Build/Prepare
└── files/            файлы как есть: init-скрипт, UCI-конфиг, скрипты
```

Правило SDK: **имя каталога = `PKG_NAME`**. `rsdk sync` копирует `packages/*` в
`package/rut260-sdk/` дерева GPL, а `vuci-apps/*` — в `package/feeds/vuci/` (рядом с `api.mk`/`app.mk`,
на которые ссылаются VuCI-Makefile'ы через `../`), включает их как `=m` и делает `make defconfig`.

Почему не отдельный feed: `make pm` (`scripts/prepare_tlt_pm_packages.sh`) ищет главный ipk
только в `bin/packages/<arch>/{base,vuci,packages}`, а пакеты из постороннего feed попали бы в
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
  CATEGORY:=RUT260 SDK              # раздел в menuconfig
  TITLE:=My daemon
  DEPENDS:=+libubox +libubus         # «+» = выбрать зависимость автоматически
  # Видимость в WebUI Package Manager — только у главного пакета и только при =m:
  ifneq (,$(filter m,$(CONFIG_PACKAGE_my-daemon))$(DUMP))
    PKG_TLT_NAME:=My daemon          # имя в списке Package Manager
    PKG_ROUTER:=$(TLT_PLATFORM_NAME) # платформа (RUT2M)
  endif
endef

define Package/my-daemon/conffiles   # не перезаписываются при обновлении пакета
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

* Отступы в `define … endef` с командами — **табуляция**.
* Для исходников с CMake: `include $(INCLUDE_DIR)/cmake.mk` после `package.mk`, `Build/Compile` не нужен.
  Teltonika-шный `cmake.mk` сам добавляет `-D$(TLT_PLATFORM_NAME)_PLATFORM=1`.
* Для внешних исходников: `PKG_SOURCE`, `PKG_SOURCE_URL`, `PKG_HASH` (или `PKG_SOURCE_PROTO:=git`,
  `PKG_SOURCE_VERSION`, `PKG_MIRROR_HASH`) — как в любом пакете OpenWrt.
* `TARGET_CPPFLAGS` уже содержат `-DRUT2M_PLATFORM` и макросы фич (`-DMOBILE_SUPPORT`, `-DIO_SUPPORT`,
  `-DWIFI_SUPPORT` …) из `include/portable.mk` — можно использовать в `#ifdef`.

### 2.2 Макросы установки

| Макрос | Права | Для чего |
|---|---|---|
| `$(INSTALL_DIR)` | 0755 | каталоги |
| `$(INSTALL_BIN)` | 0755 | программы, скрипты, init |
| `$(INSTALL_DATA)` | 0644 | данные |
| `$(INSTALL_CONF)` | 0600 | UCI-конфиги (могут содержать секреты) |

### 2.3 Сервис procd

```sh
#!/bin/sh /etc/rc.common
START=95            # порядок в /etc/rc.d (после сети и модема)
STOP=10
USE_PROCD=1

start_service() {
	config_load my_daemon
	local enabled; config_get_bool enabled main enabled 1
	[ "$enabled" -eq 1 ] || return 0
	procd_open_instance
	procd_set_param command /usr/sbin/my-daemon -x
	procd_set_param respawn 3600 5 5        # перезапуск при падении
	procd_set_param stdout 1                 # stdout/stderr → logread
	procd_set_param stderr 1
	procd_close_instance
}

service_triggers() {
	procd_add_reload_trigger my_daemon       # uci commit my_daemon → перезапуск
}
```

Демон **не** должен демонизироваться сам (no fork/daemon()) — procd держит его в foreground.

### 2.4 UCI-конфиг

```
config main 'main'
	option enabled '1'
	option server 'mqtt.example.com'
	list topic 'a'
	list topic 'b'
```

Чтение: shell `config_load/config_get/config_foreach`, Lua `uci.cursor():get()`, C `libuci`.
Изменение с CLI: `uci set my_daemon.main.server=x; uci commit my_daemon; reload_config`.

## 3. Работа с платформой RUT260 из пакета

### 3.1 Цифровой вход/выход

```sh
ubus call ioman.gpio.din1 status                       # {"value":"0",...}
ubus call ioman.gpio.dout1 update '{"value":"1"}'      # открыть ключ OC
```

C: `ubus_lookup_id(ctx, "ioman.gpio.din1", &id)` + `ubus_invoke(ctx, id, "status", …)` —
см. `packages/rut260-hello/src/main.c`. Есть и `libioman` (`package/teltonika/iomand/bin/include/libioman.h`).

### 3.2 Модем, SMS

```sh
gsmctl -q                     # уровень сигнала
gsmctl -A 'AT+CSQ'            # AT-команда напрямую (модем MeigLink SLM828)
gsmctl -S -s "+380XXXXXXXXX текст"   # отправить SMS
ubus list 'gsm*'              # объекты gsmd
```

Состояние мобильного интерфейса: `ubus call network.interface.mob1s1a1 status`.
События подключения: hotplug-скрипт `/etc/hotplug.d/iface/90-my-app` с
`[ "$INTERFACE" = mob1s1a1 ] && [ "$ACTION" = ifup ] && …`.

### 3.3 Журнал

`logger -t my-app "text"` (shell), `syslog()` (C), `os.execute("logger …")`/`nixio.syslog` (Lua).
Смотреть: `logread -e my-app -f`. Журнал в RAM, переживает только до перезагрузки.

### 3.4 Где хранить данные

| Что | Куда |
|---|---|
| Настройки | `/etc/config/<name>` (UCI) — пишется во flash редко |
| Состояние, кэш, PID, сокеты | `/var/run`, `/tmp` (tmpfs, RAM) |
| Большие/частые данные | только RAM или внешний сервер; на RUT260 нет SD/USB |

## 4. VuCI: своя страница и REST API

Приложение = два пакета с одинаковым корнем имени:

```
vuci-apps/vuci-app-<x>-api/
├── Makefile                                   include ../api.mk
└── files/usr/
    ├── lib/lua/api/services/<x>.lua           обработчик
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

Два базовых класса из `api-core`:

**ConfigService** — CRUD над секциями UCI, валидация, хуки:

```lua
local ConfigService = require("api/ConfigService")
local S = ConfigService:new({ create = false, delete = false })
local sec = S:section("my_cfg", "main")   -- UCI config, тип секции
sec:make_primary()
local o = sec:option("server"); o.maxlength = 255
function o:validate(v) return #v > 0, "must not be empty" end
function S:PUT_after_commit_hook() os.execute("/etc/init.d/my reload") end
return S
```

→ `GET /api/<x>/config`, `GET|PUT /api/<x>/config/<id>`; ответы `{"success":true,"data":…}`.
Доступны хуки `GET_*`, `POST_*`, `PUT_*`, `DELETE_*` (`_init_hook`, `_validate_hook`,
`_before_commit_hook`, `_after_commit_hook`, `_after_data_hook` …) — полный список в
`vuci-examples/vuci-app-example-api/.../config_example.lua` дерева GPL.

**FunctionService** — произвольные GET/действия/загрузка файлов:

```lua
local FunctionService = require("api/FunctionService")
local F = FunctionService:new()
function F:GET_TYPE_status() return self:ResponseOK({ ok = true }) end   -- GET /api/<x>/status
function F:Do() return self:ResponseOK({ got = self.arguments.data.arg }) end
local a = F:action("do", F.Do)                                          -- POST /api/<x>/actions/do
local arg = a:option("arg"); arg.require = true
return F
```

Ошибки: `self:add_critical_error(code, "message", "field")` / `self:add_error(…)`,
затем `return self:ResponseError()`. Модули `ubus` и `uci` (Lua) доступны через `require`.

`path.d`: `[ { "/<x>/{service_group}/{?sid}": "services/<x>" } ]` (путь без `/api`).
`acl.d`: группа прав `"services/<x>"` с `read.api` / `write.api` — её же указывают в `menu.d` → `acls`.

Lua-файлы API при сборке минифицируются и компилируются в байткод LuaJIT
(`CONFIG_VUCI_COMPILE_LUA=y`).

### 4.2 UI (Vue 3)

* Компоненты Teltonika: `tlt-card`, `tlt-button`, `tlt-form` (+ `custom-save`), `tlt-form-item-input`,
  `tlt-form-model-item`, `tlt-upload`; привязанные к UCI: `vuci-form`, `vuci-typed-section`,
  `vuci-named-section`, `vuci-form-item-{input,switch,select,dummy}`.
* `this.$axios` — уже авторизован JWT; `this.$t()` — перевод; `this.$spin()`; `this.$message.success/error()`.
* `compile-app-gpl.sh` собирает каждый view из `Index` в отдельный плагин
  `<View>_<md5>.js(.gz)` и подставляет суффикс в `menu.d` (поэтому в `menu.d` должен быть ровно один файл).
* Нужен Node.js ≥ 20 на хосте сборки.

Полный рабочий пример: `vuci-apps/vuci-app-rut260-hello-{api,ui}`.

## 5. Package Manager

`pm.json` рядом с Makefile главного пакета:

```json
{ "my-daemon": { "name": "my_daemon", "base_dep": "libfoo libbar" } }
```

| Ключ | Значение |
|---|---|
| ключ объекта | имя главного ipk (для VuCI — `…-ui`) |
| `name` | имя архива `<name>.tar.gz` и идентификатор в Package Manager |
| `base_dep` | зависимости из `bin/packages/<arch>/base` (включая пакеты SDK), не входящие в прошивку |
| `packages_dep` | зависимости из feed `packages` |
| `vuci_dep` | API-пакет VuCI |
| `third_party` | `true` — подписывать как сторонний |

Зависимости, которые уже есть в прошивке (`=y` в `.config`), автоматически пропускаются.

```sh
./rsdk build my-daemon
./rsdk pm my-daemon          # → out/<ver>/my_daemon.tar.gz
```

Загрузка: WebUI → System → Package Manager → Upload (пакет «Unauthorized» — подписан вашим ключом,
подтвердите установку) или `python tools/rutapi.py pm-upload out/<ver>/my_daemon.tar.gz`.

## 6. Цикл разработки

```sh
./rsdk new c my-daemon          # или shell | lua | vuci
$EDITOR packages/my-daemon/src/main.c
./rsdk build my-daemon          # → out/00.07.24.8/my-daemon_0.1.0-1_mipsel_24kc.ipk
./rsdk deploy my-daemon --host 192.168.1.1
./rsdk ssh 'logread -e my-daemon; ubus call my-daemon status'
./rsdk remove my-daemon
```

Чек-лист перед релизом пакета:

- [ ] `PKG_VERSION`/`PKG_RELEASE` увеличены;
- [ ] `conffiles` перечислены (иначе обновление затрёт настройки пользователя);
- [ ] ничего не пишет во flash периодически;
- [ ] размер ipk + зависимостей укладывается в свободное место (`df -h /overlay` на роутере);
- [ ] собран из GPL той же версии, что на целевых роутерах;
- [ ] сервис корректно стартует после перезагрузки и после `opkg remove` ничего не остаётся
  (при необходимости `postrm`/`prerm`: `define Package/<name>/prerm`).
