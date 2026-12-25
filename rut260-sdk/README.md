# RUT260 SDK

Набір для розробки власних пакетів під **Teltonika RUT260** (RutOS, сімейство прошивок
**RUT2M**, також підходить для RUT200 / RUT241): документація щодо заліза й ОС, обгортка над
офіційним GPL-деревом Teltonika, робочі приклади пакетів, шаблони та клієнт REST API.

```
RUT260 = MediaTek MT7628AN (MIPS 24KEc, 580 МГц, 1 ядро) · 128 МБ RAM · 16 МБ SPI NOR
         LTE Cat 6 MeigLink SLM828 · Wi-Fi 4 2.4 ГГц · 2×FE · 1 DI + 1 DO · 9–30 В
RutOS  = OpenWrt 21.02 + Linux 5.15.200 · target ramips/mt76x8 · пакети mipsel_24kc · GCC 8.4 / musl
```

## Склад

| Шлях | Що це |
|---|---|
| [docs/01-hardware.md](docs/01-hardware.md) | повні характеристики, SoC, карта flash, GPIO/LED/I/O, живлення |
| [docs/02-software-architecture.md](docs/02-software-architecture.md) | шари RutOS: procd/ubus/UCI, демони Teltonika, api-core, VuCI, Package Manager |
| [docs/03-build-environment.md](docs/03-build-environment.md) | хост, Docker/WSL, структура GPL, типові операції, проблеми |
| [docs/04-package-development.md](docs/04-package-development.md) | як писати пакети: Makefile, procd, UCI, I/O, модем, VuCI API+UI, `pm.json` |
| [docs/05-device-interfaces.md](docs/05-device-interfaces.md) | REST API, ubus, UCI, CLI-утиліти маршрутизатора |
| [docs/06-deploy-debug.md](docs/06-deploy-debug.md) | встановлення, журнали, gdbserver, відновлення |
| `rsdk` | CLI (bash): fetch → prepare → toolchain → build → pm → deploy |
| `rsdk.ps1` | те саме з Windows через WSL |
| `sdk.conf` | версія GPL, каталог збирання, backend, адреса маршрутизатора (`sdk.local.conf` — локальні перевизначення) |
| `packages/rut260-hello` | приклад: демон на C з ubus-об'єктом, подіями, читанням DIN1, procd, UCI |
| `packages/rut260-io-watch` | приклад: shell-сервіс — реакція на DIN1 (журнал, дублювання на DOUT1, SMS, скрипт) |
| `vuci-apps/vuci-app-rut260-hello-{api,ui}` | приклад: сторінка WebUI (Vue 3) + REST API (Lua) для rut260-hello |
| [packages/starlink-telemetry](packages/starlink-telemetry/README.md) | `starlinkctl`: телеметрія тарілки Starlink через gRPC (C, libcurl/HTTP2, власний декодер protobuf) + тести на імітаторі тарілки |
| `vuci-apps/vuci-app-starlink-{api,ui}` | сторінка **Services → Starlink**: стан, затримка, швидкості, перешкоди, alerts, графіки за 5 хвилин |
| `templates/{c,shell,lua,vuci}` | заготовки для `./rsdk new` |
| `tools/rutapi.py` | клієнт REST API RutOS (Python stdlib): get/put/post/upload, завантаження пакета |
| `vendor/` | архів `RUT2M_R_GPL_00.07.24.8.tar.gz` (MD5 звірено з wiki Teltonika) |
| `out/<версія GPL>/` | зібрані `.ipk` та архіви Package Manager |

## Швидкий старт

Linux / WSL (дерево збирання — на ФС Linux, типово `~/rut260-work`):

```sh
cd rut260-sdk
./rsdk doctor
./rsdk setup-host                # один раз (рекомендовано Ubuntu 22.04) або BACKEND=docker
./rsdk fetch                     # розпакування GPL з vendor/ (або завантаження)
./rsdk prepare                   # feeds + підключення пакетів SDK
./rsdk toolchain                 # 20–60 хвилин, один раз
./rsdk build rut260-hello rut260-io-watch
./rsdk deploy rut260-hello --host 192.168.1.1
./rsdk ssh 'ubus call rut260.hello status'
```

Windows (PowerShell):

```powershell
.\rsdk.ps1 doctor
.\rsdk.ps1 build rut260-hello
```

Приклад для WebUI (на хості збирання потрібен Node.js ≥ 20):

```sh
./rsdk build vuci-app-rut260-hello       # збере -api та -ui
./rsdk pm vuci-app-rut260-hello          # out/<ver>/rut260_hello_app.tar.gz → WebUI Package Manager
```

Новий пакет:

```sh
./rsdk new c my-daemon        # c | shell | lua | vuci
./rsdk build my-daemon
```

## Важливі обмеження RUT260

* Під пакети є ≈ **3 МБ** flash (overlay jffs2). C/shell/Lua — так; C++/Python — дорого.
* Не пишіть у flash періодично — лише в `/tmp`. Teltonika попереджає про зношування.
* Збирайте пакети з GPL **тієї самої версії**, що й прошивка маршрутизатора (`sdk.conf: GPL_VERSION`).
  Для `kmod-*` це обов'язково.
* Пакети, підписані вашим ключем, Package Manager показує як *Unauthorized* — це очікувано.
* Після оновлення прошивки власні пакети треба встановити заново.

## Джерела

* Teltonika Wiki: *RUT260 Manual*, *RUT260 Interfaces*, *RUT260 Powering Options*,
  *RUT260 Power Consumption*, *RUT260 LEDs*, *RUT260 Input/Output*, *RUT260 Device Recovery Options*,
  *Software Development Kit*, *RUTOS Software Development Kit (SDK) Instruction*.
* Даташит RUT260 v12 (2023).
* GPL `RUT2M_R_GPL_00.07.24.8` (README, DTS, `rut2xx_family.mk`, `ipk-example`, `vuci-examples`, `prepare_tlt_pm_packages.sh`).
* Відповіді API справжнього RUT260 (RUT2M_R_00.07.24.3): `../qt/probe-rut260-2/` (у репозиторій не входять).
