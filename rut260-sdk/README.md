# RUT260 SDK

Набор для разработки собственных пакетов под **Teltonika RUT260** (RutOS, семейство прошивок
**RUT2M**, также подходит для RUT200 / RUT241): документация по железу и ОС, обёртка над
официальным GPL-деревом Teltonika, рабочие примеры пакетов, шаблоны и клиент REST API.

```
RUT260 = MediaTek MT7628AN (MIPS 24KEc, 580 МГц, 1 ядро) · 128 МБ RAM · 16 МБ SPI NOR
         LTE Cat 6 MeigLink SLM828 · Wi-Fi 4 2.4 ГГц · 2×FE · 1 DI + 1 DO · 9–30 В
RutOS  = OpenWrt 21.02 + Linux 5.15.200 · target ramips/mt76x8 · пакеты mipsel_24kc · GCC 8.4 / musl
```

## Состав

| Путь | Что |
|---|---|
| [docs/01-hardware.md](docs/01-hardware.md) | полные характеристики, SoC, карта flash, GPIO/LED/I/O, питание |
| [docs/02-software-architecture.md](docs/02-software-architecture.md) | слои RutOS: procd/ubus/UCI, демоны Teltonika, api-core, VuCI, Package Manager |
| [docs/03-build-environment.md](docs/03-build-environment.md) | хост, Docker/WSL, структура GPL, типовые операции, проблемы |
| [docs/04-package-development.md](docs/04-package-development.md) | как писать пакеты: Makefile, procd, UCI, I/O, модем, VuCI API+UI, `pm.json` |
| [docs/05-device-interfaces.md](docs/05-device-interfaces.md) | REST API, ubus, UCI, CLI-утилиты роутера |
| [docs/06-deploy-debug.md](docs/06-deploy-debug.md) | установка, логи, gdbserver, восстановление |
| `rsdk` | CLI (bash): fetch → prepare → toolchain → build → pm → deploy |
| `rsdk.ps1` | то же из Windows через WSL |
| `sdk.conf` | версия GPL, каталог сборки, backend, адрес роутера (`sdk.local.conf` — локальные переопределения) |
| `packages/rut260-hello` | пример: C-демон с ubus-объектом, событиями, чтением DIN1, procd, UCI |
| `packages/rut260-io-watch` | пример: shell-сервис — реакция на DIN1 (лог, зеркалирование на DOUT1, SMS, скрипт) |
| `vuci-apps/vuci-app-rut260-hello-{api,ui}` | пример: страница WebUI (Vue 3) + REST API (Lua) для rut260-hello |
| [packages/starlink-telemetry](packages/starlink-telemetry/README.md) | `starlinkctl`: телеметрия тарелки Starlink по gRPC (C, libcurl/HTTP2, свой декодер protobuf) + тесты на mock-тарелке |
| `vuci-apps/vuci-app-starlink-{api,ui}` | страница **Services → Starlink**: состояние, задержка, скорости, препятствия, alerts, графики за 5 минут |
| `templates/{c,shell,lua,vuci}` | заготовки для `./rsdk new` |
| `tools/rutapi.py` | клиент REST API RutOS (Python stdlib): get/put/post/upload, загрузка пакета |
| `vendor/` | архив `RUT2M_R_GPL_00.07.24.8.tar.gz` (MD5 сверен с wiki Teltonika) |
| `out/<версия GPL>/` | собранные `.ipk` и архивы Package Manager |

## Быстрый старт

Linux / WSL (дерево сборки — на ФС Linux, по умолчанию `~/rut260-work`):

```sh
cd rut260-sdk
./rsdk doctor
./rsdk setup-host                # один раз (Ubuntu 22.04 рекомендуется), либо BACKEND=docker
./rsdk fetch                     # распаковка GPL из vendor/ (или скачивание)
./rsdk prepare                   # feeds + подключение пакетов SDK
./rsdk toolchain                 # 20–60 минут, один раз
./rsdk build rut260-hello rut260-io-watch
./rsdk deploy rut260-hello --host 192.168.1.1
./rsdk ssh 'ubus call rut260.hello status'
```

Windows (PowerShell):

```powershell
.\rsdk.ps1 doctor
.\rsdk.ps1 build rut260-hello
```

WebUI-пример (нужен Node.js ≥ 20 на хосте сборки):

```sh
./rsdk build vuci-app-rut260-hello       # соберёт -api и -ui
./rsdk pm vuci-app-rut260-hello          # out/<ver>/rut260_hello_app.tar.gz → WebUI Package Manager
```

Новый пакет:

```sh
./rsdk new c my-daemon        # c | shell | lua | vuci
./rsdk build my-daemon
```

## Важные ограничения RUT260

* Под пакеты ≈ **3 МБ** flash (overlay jffs2). C/shell/Lua — да; C++/Python — дорого.
* Не пишите во flash периодически — только `/tmp`. Teltonika предупреждает об износе.
* Пакеты собирайте из GPL **той же версии**, что прошивка роутера (`sdk.conf: GPL_VERSION`).
  Для `kmod-*` это обязательно.
* Пакеты, подписанные вашим ключом, Package Manager показывает как *Unauthorized* — это ожидаемо.
* После обновления прошивки собственные пакеты нужно поставить заново.

## Источники

* Teltonika Wiki: *RUT260 Manual*, *RUT260 Interfaces*, *RUT260 Powering Options*,
  *RUT260 Power Consumption*, *RUT260 LEDs*, *RUT260 Input/Output*, *RUT260 Device Recovery Options*,
  *Software Development Kit*, *RUTOS Software Development Kit (SDK) Instruction*.
* Даташит RUT260 v12 (2023).
* GPL `RUT2M_R_GPL_00.07.24.8` (README, DTS, `rut2xx_family.mk`, `ipk-example`, `vuci-examples`, `prepare_tlt_pm_packages.sh`).
* Ответы API живого RUT260 (RUT2M_R_00.07.24.3): `../qt/probe-rut260-2/`.
