# Среда сборки

SDK = официальный GPL-архив Teltonika (`RUT2M_R_GPL_00.07.24.8`, 24 МБ) + обёртка `rsdk`.
GPL содержит исходники OpenWrt/Teltonika и бинарные блобы закрытых частей, но **не**
содержит готового toolchain — при первой сборке он компилируется из исходников
(GCC 8.4.0, binutils 2.34, musl). Исходники пакетов докачиваются в `dl/` из интернета.

## 1. Варианты хоста

| Вариант | Когда | Как |
|---|---|---|
| **Ubuntu 22.04** (VM, WSL, железо) | официально поддерживается Teltonika | `BACKEND=host`, `./rsdk setup-host` |
| **Docker** (образ Teltonika `rutos-jammy:1.7`) | любой Linux / WSL с Docker | `BACKEND=docker`, ничего ставить не нужно, кроме Docker |
| Ubuntu 24.04+/Fedora | «может получиться» | `BACKEND=host`; при ошибках хост-утилит → Docker |
| Windows | только через WSL2 | `.\rsdk.ps1 <команда>` |

Требования: ~20 ГБ диска под полную сборку (~10 ГБ под toolchain + пакеты), 4+ ГБ RAM,
интернет (github.com, sources.openwrt.org и зеркала).

**Дерево сборки должно лежать на регистрозависимой ФС Linux.** В WSL — в `~` дистрибутива,
не на `/mnt/c|d`. По умолчанию `WORK_DIR=~/rut260-work`. Исходники SDK (этот каталог) при этом
могут оставаться на диске Windows — `rsdk sync` копирует пакеты в дерево.

## 2. Первый запуск

```sh
./rsdk doctor          # проверка хоста
./rsdk setup-host      # apt/dnf зависимости (sudo) — только для BACKEND=host
./rsdk fetch           # скачать, проверить MD5 d57768bada25dde7bbcf6d051799a37e, распаковать
./rsdk prepare         # scripts/feeds update -a && install -a, подключить пакеты SDK
./rsdk toolchain       # tools + toolchain: 20–60 минут один раз
./rsdk build rut260-hello
```

Из Windows то же самое: `.\rsdk.ps1 doctor`, `.\rsdk.ps1 build rut260-hello` …
(дистрибутив WSL: параметр `-Distro` или `$env:RSDK_DISTRO`).

Если `fetch` находит `vendor/RUT2M_R_GPL_00.07.24.8.tar.gz` в каталоге SDK, он не качает заново.

## 3. Что ставит `setup-host` (Ubuntu)

Список из README GPL 07.24.8:

```
binutils binutils-gold bison build-essential bzip2 ca-certificates curl cmake default-jdk
device-tree-compiler devscripts ecj file flex fuse g++ gawk gcc gcovr gengetopt gettext git
gnupg groff gperf help2man java-wrappers java-propose-classpath jq libc6-dev libffi-dev
libexpat-dev libncurses5-dev libpcre3-dev libsqlite3-dev libssl-dev libxml-parser-perl lz4
liblz4-dev libzstd-dev make ocaml ocaml-findlib ocaml-nox patch pkg-config psmisc
python-is-python3 python3.11 python3.11-dev python3-setuptools python3-yaml rsync ruby
sharutils subversion swig u-boot-tools unzip uuid-dev vim-common wget zip zlib1g-dev
gcc-multilib g++-multilib
```

плюс `fakeroot` (нужен `make pm`). Пакеты, которых нет в репозитории дистрибутива
(например `python3.11` на 24.04+), пропускаются с предупреждением.

Node.js ≥ 20 и npm ≥ 10.5 нужны **только** для VuCI UI-пакетов. На Ubuntu 22.04 `apt` даёт
Node 12 — поставьте через [`n`](https://github.com/tj/n) или NodeSource. В Docker-образе
Teltonika Node 20 уже есть.

## 4. Структура дерева GPL (то, что важно разработчику)

```
RUT2M_R_GPL_00.07.24.8/
├── .config                     готовая конфигурация Teltonika (ramips/mt76x8, RUT2M)
├── feeds.conf.default          openwrt packages/luci/routing/telephony (зафиксированные коммиты)
├── ipk_packages.json           что и как упаковывать для Package Manager (make pm)
├── gpl_version                 строка версии прошивки (RUT2M_R_GPL_00.07.24.8)
├── ipk-example/                официальный пример пакета
├── vuci-examples/              официальный пример WebUI-приложения (API + UI)
├── package/
│   ├── base-files/             /etc, preinit (84_set_password), banner
│   ├── teltonika/              демоны и библиотеки Teltonika (часть — бинарные блобы)
│   │   ├── gsm, mobifd, iomand, ledman, mnfinfo, rut_fota, data_sender …
│   │   └── libs/ (libtlt_uci, liblog, libapi, libboardjson …)
│   ├── feeds/vuci/             WebUI: api-core, vuci-ui-core, vuci-app-*-api|ui, api.mk, app.mk
│   └── rut260-sdk/             ← сюда rsdk sync копирует пакеты SDK
├── target/linux/ramips/
│   ├── dts/mt7628an_teltonika_rut2m.dts      устройство: GPIO, LED, flash-разделы
│   ├── image/mt76x8.mk                       профиль teltonika_rut2m
│   └── image/devices/rut2xx_family.mk        RUT200/241/260: модели, фичи, default IP
├── scripts/dockerbuild, scripts/Dockerfile   сборка в Docker
├── scripts/ucompile                          экспорт env toolchain (аналог ./rsdk env)
└── bin/  (после сборки)
    ├── packages/mipsel_24kc/{base,packages,vuci,…}/*.ipk
    ├── packages/mipsel_24kc/zipped_packages/*.tar.gz     (make pm)
    └── targets/ramips/mt76x8/tltFws/*_WEBUI.bin           (make)
```

## 5. Типовые операции

| Задача | Команда |
|---|---|
| Пересобрать один пакет | `./rsdk build <pkg>` (= `make package/<pkg>/{clean,compile}`) |
| Подробный лог | `./rsdk build <pkg> -v` или `./rsdk make package/<pkg>/compile -j1 V=s` |
| Включить пакет из OpenWrt feeds как `=m` | `./rsdk make menuconfig` → `M`, затем `./rsdk build <pkg>` |
| Архив для Package Manager | `./rsdk pm <pkg>` → `out/<ver>/<name>.tar.gz` |
| Кросс-компиляция «руками» | `eval "$(./rsdk env)"; $CC $CFLAGS -o app app.c $LDFLAGS -lubox` |
| Полная прошивка | `./rsdk world` → `bin/targets/ramips/*/tltFws/` |
| Сменить версию GPL | `sdk.local.conf`: `GPL_VERSION`, `GPL_BRANCH`, `GPL_MD5` (из wiki *Software Development Kit*) |

## 6. Сборка собственной прошивки (кратко)

README GPL описывает: брендирование WebUI (`package/feeds/vuci/vuci-ui-core/bin/dist/brand`),
SSH-баннер (`package/base-files/files/etc/banner.logo`), IP по умолчанию
(`DEVICE_INTERFACE_CONF` в `rut2xx_family.mk`, затем `rm -rf tmp`), пароль по умолчанию
(`package/base-files/files/lib/preinit/84_set_password`), минимальный образ
(`rm .config; make menuconfig` → *Target Images → Build Minimal Image*).
Пакет с `[*]` вместо `[M]` попадает прямо в образ — тогда Package Manager не нужен, но
каждые 100 КБ отнимаются у ≈ 3 МБ overlay.

Прошивка из GPL заливается через WebUI (System → Firmware). Для заливки через bootloader —
`make sign`. Учтите: RMS работает с кастомными прошивками, но *Network Map* — нет; формат
имени версии (`07.24…`) менять нельзя, только суффикс.

## 7. Частые проблемы

| Симптом | Решение |
|---|---|
| Ошибка на первом `make` | `./scripts/feeds update -a` ещё раз (совет Teltonika), затем повторить |
| `Build failed - please re-run with -j1` | `./rsdk make package/<pkg>/compile -j1 V=s` — увидеть настоящую ошибку |
| Странные ошибки хост-утилит (gcc 13+) | `BACKEND=docker` (Ubuntu 22.04 из GPL) |
| `WORK_DIR … case-insensitive` | дерево на NTFS — перенесите в `~` WSL |
| Пакет не появляется в menuconfig | нет `# call BuildPackage` / `$(eval $(call BuildPackage,…))` в Makefile или неверный путь; `./rsdk sync` |
| `make pm`: `package not found` | пакет не собран (`./rsdk build` сначала) или зависимость не указана в `pm.json` |
| VuCI UI: `npm`/`vite` ошибки | Node.js < 20; проверьте `node -v` |
| Испорченное дерево | `./rsdk make distclean`, затем `./rsdk prepare` |
| `defconfig`: `unknown statement "---help---"` | старый Kconfig в пакете из feed (`ntfs-3g`); `./rsdk prepare` сам удаляет такие пакеты из дерева |
| `make pm`: `Cannot open file …/key-build` | ключ подписи создаётся только полной сборкой; `./rsdk pm` генерирует локальный usign-ключ сам |
| `recursive dependency detected!`, `choice default symbol 'TARGET_mdm9x07'` | предупреждения kconfig из самого дерева Teltonika, на сборку не влияют |
| сборка от root (WSL) — `configure: error: you should not run configure as root` | `rsdk` выставляет `FORCE_UNSAFE_CONFIGURE=1`; при ручном `make` сделайте так же |

## 8. Проверено

Сквозной прогон 26.11.2026: WSL fedora-44, `BACKEND=docker` (образ Teltonika `rutos-jammy:1.7`), 20 потоков.

| Этап | Время |
|---|---|
| `prepare` (feeds update/install, defconfig) | ~1 мин |
| `toolchain` | ~16 мин |
| `build rut260-hello rut260-io-watch` (с libubox/libubus) | ~2 мин |
| `build vuci-app-rut260-hello` (впервые собирает vuci-ui-core/node-модули) | ~17 мин |
| `pm …` | секунды |

Результат: `rut260-hello_1.0.0-1_mipsel_24kc.ipk` (7 КБ, ELF MIPS32r2), `rut260-io-watch_1.0.0-1_all.ipk`,
`vuci-app-rut260-hello-{api,ui}_1.0.0-1_mipsel_24kc.ipk` и архивы Package Manager
`rut260_hello.tar.gz`, `rut260_io_watch.tar.gz`, `rut260_hello_app.tar.gz` (подписаны локальным ключом).
Шаблоны `rsdk new c|shell|lua` тоже собираются. На роутере пакеты пока не устанавливались.
