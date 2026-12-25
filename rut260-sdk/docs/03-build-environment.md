# Середовище збирання

SDK = офіційний GPL-архів Teltonika (`RUT2M_R_GPL_00.07.24.8`, 24 МБ) + обгортка `rsdk`.
GPL містить вихідний код OpenWrt/Teltonika і бінарні блоби закритих частин, але **не**
містить готового toolchain — під час першого збирання він компілюється з вихідного коду
(GCC 8.4.0, binutils 2.34, musl). Вихідний код пакетів довантажується в `dl/` з інтернету.

## 1. Варіанти хоста

| Варіант | Коли | Як |
|---|---|---|
| **Ubuntu 22.04** (VM, WSL, залізо) | офіційно підтримується Teltonika | `BACKEND=host`, `./rsdk setup-host` |
| **Docker** (образ Teltonika `rutos-jammy:1.7`) | будь-який Linux / WSL з Docker | `BACKEND=docker`, нічого не треба встановлювати, крім Docker |
| Ubuntu 24.04+/Fedora | «може вийти» | `BACKEND=host`; у разі помилок хост-утиліт → Docker |
| Windows | лише через WSL2 | `.\rsdk.ps1 <команда>` |

Вимоги: ~20 ГБ диска під повне збирання (~10 ГБ під toolchain + пакети), 4+ ГБ RAM,
інтернет (github.com, sources.openwrt.org і дзеркала).

**Дерево збирання має лежати на ФС Linux, чутливій до регістру.** У WSL — у `~` дистрибутива,
не на `/mnt/c|d`. Типово `WORK_DIR=~/rut260-work`. Вихідний код SDK (цей каталог) при цьому
може лишатися на диску Windows — `rsdk sync` копіює пакети в дерево.

## 2. Перший запуск

```sh
./rsdk doctor          # перевірка хоста
./rsdk setup-host      # залежності apt/dnf (sudo) — лише для BACKEND=host
./rsdk fetch           # завантажити, перевірити MD5 d57768bada25dde7bbcf6d051799a37e, розпакувати
./rsdk prepare         # scripts/feeds update -a && install -a, підключити пакети SDK
./rsdk toolchain       # tools + toolchain: 20–60 хвилин один раз
./rsdk build rut260-hello
```

З Windows те саме: `.\rsdk.ps1 doctor`, `.\rsdk.ps1 build rut260-hello` …
(дистрибутив WSL: параметр `-Distro` або `$env:RSDK_DISTRO`).

Якщо `fetch` знаходить `vendor/RUT2M_R_GPL_00.07.24.8.tar.gz` у каталозі SDK, він не завантажує його знову.

## 3. Що встановлює `setup-host` (Ubuntu)

Список із README GPL 07.24.8:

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

плюс `fakeroot` (потрібен для `make pm`). Пакети, яких немає в репозиторії дистрибутива
(наприклад `python3.11` на 24.04+), пропускаються з попередженням.

Node.js ≥ 20 і npm ≥ 10.5 потрібні **лише** для UI-пакетів VuCI. На Ubuntu 22.04 `apt` дає
Node 12 — встановіть через [`n`](https://github.com/tj/n) або NodeSource. У Docker-образі
Teltonika Node 20 уже є.

## 4. Структура дерева GPL (те, що важливо розробнику)

```
RUT2M_R_GPL_00.07.24.8/
├── .config                     готова конфігурація Teltonika (ramips/mt76x8, RUT2M)
├── feeds.conf.default          openwrt packages/luci/routing/telephony (зафіксовані коміти)
├── ipk_packages.json           що і як пакувати для Package Manager (make pm)
├── gpl_version                 рядок версії прошивки (RUT2M_R_GPL_00.07.24.8)
├── ipk-example/                офіційний приклад пакета
├── vuci-examples/              офіційний приклад застосунку WebUI (API + UI)
├── package/
│   ├── base-files/             /etc, preinit (84_set_password), banner
│   ├── teltonika/              демони та бібліотеки Teltonika (частина — бінарні блоби)
│   │   ├── gsm, mobifd, iomand, ledman, mnfinfo, rut_fota, data_sender …
│   │   └── libs/ (libtlt_uci, liblog, libapi, libboardjson …)
│   ├── feeds/vuci/             WebUI: api-core, vuci-ui-core, vuci-app-*-api|ui, api.mk, app.mk
│   └── rut260-sdk/             ← сюди rsdk sync копіює пакети SDK
├── target/linux/ramips/
│   ├── dts/mt7628an_teltonika_rut2m.dts      пристрій: GPIO, LED, розділи flash
│   ├── image/mt76x8.mk                       профіль teltonika_rut2m
│   └── image/devices/rut2xx_family.mk        RUT200/241/260: моделі, можливості, default IP
├── scripts/dockerbuild, scripts/Dockerfile   збирання в Docker
├── scripts/ucompile                          експорт env toolchain (аналог ./rsdk env)
└── bin/  (після збирання)
    ├── packages/mipsel_24kc/{base,packages,vuci,…}/*.ipk
    ├── packages/mipsel_24kc/zipped_packages/*.tar.gz     (make pm)
    └── targets/ramips/mt76x8/tltFws/*_WEBUI.bin           (make)
```

## 5. Типові операції

| Завдання | Команда |
|---|---|
| Перезібрати один пакет | `./rsdk build <pkg>` (= `make package/<pkg>/{clean,compile}`) |
| Докладний журнал | `./rsdk build <pkg> -v` або `./rsdk make package/<pkg>/compile -j1 V=s` |
| Увімкнути пакет з OpenWrt feeds як `=m` | `./rsdk make menuconfig` → `M`, потім `./rsdk build <pkg>` |
| Архів для Package Manager | `./rsdk pm <pkg>` → `out/<ver>/<name>.tar.gz` |
| Крос-компіляція «руками» | `eval "$(./rsdk env)"; $CC $CFLAGS -o app app.c $LDFLAGS -lubox` |
| Повна прошивка | `./rsdk world` → `bin/targets/ramips/*/tltFws/` |
| Змінити версію GPL | `sdk.local.conf`: `GPL_VERSION`, `GPL_BRANCH`, `GPL_MD5` (з wiki *Software Development Kit*) |

## 6. Збирання власної прошивки (коротко)

README GPL описує: брендування WebUI (`package/feeds/vuci/vuci-ui-core/bin/dist/brand`),
SSH-банер (`package/base-files/files/etc/banner.logo`), типову IP-адресу
(`DEVICE_INTERFACE_CONF` у `rut2xx_family.mk`, потім `rm -rf tmp`), типовий пароль
(`package/base-files/files/lib/preinit/84_set_password`), мінімальний образ
(`rm .config; make menuconfig` → *Target Images → Build Minimal Image*).
Пакет із `[*]` замість `[M]` потрапляє просто в образ — тоді Package Manager не потрібен, але
кожні 100 КБ віднімаються від ≈ 3 МБ overlay.

Прошивка з GPL заливається через WebUI (System → Firmware). Для заливання через bootloader —
`make sign`. Зважте: RMS працює з кастомними прошивками, а *Network Map* — ні; формат
імені версії (`07.24…`) змінювати не можна, лише суфікс.

## 7. Часті проблеми

| Симптом | Рішення |
|---|---|
| Помилка на першому `make` | `./scripts/feeds update -a` ще раз (порада Teltonika), потім повторити |
| `Build failed - please re-run with -j1` | `./rsdk make package/<pkg>/compile -j1 V=s` — побачити справжню помилку |
| Дивні помилки хост-утиліт (gcc 13+) | `BACKEND=docker` (Ubuntu 22.04 з GPL) |
| `WORK_DIR … case-insensitive` | дерево на NTFS — перенесіть у `~` WSL |
| Пакет не з'являється в menuconfig | немає `# call BuildPackage` / `$(eval $(call BuildPackage,…))` у Makefile або неправильний шлях; `./rsdk sync` |
| `make pm`: `package not found` | пакет не зібрано (спершу `./rsdk build`) або залежність не вказано в `pm.json` |
| VuCI UI: помилки `npm`/`vite` | Node.js < 20; перевірте `node -v` |
| Зіпсоване дерево | `./rsdk make distclean`, потім `./rsdk prepare` |
| `defconfig`: `unknown statement "---help---"` | старий Kconfig у пакеті з feed (`ntfs-3g`); `./rsdk prepare` сам видаляє такі пакети з дерева |
| `make pm`: `Cannot open file …/key-build` | ключ підпису створює лише повне збирання; `./rsdk pm` генерує локальний usign-ключ сам |
| `recursive dependency detected!`, `choice default symbol 'TARGET_mdm9x07'` | попередження kconfig із самого дерева Teltonika, на збирання не впливають |
| збирання від root (WSL) — `configure: error: you should not run configure as root` | `rsdk` виставляє `FORCE_UNSAFE_CONFIGURE=1`; за ручного `make` зробіть так само |

## 8. Перевірено

Наскрізний прогін 26.11.2026: WSL fedora-44, `BACKEND=docker` (образ Teltonika `rutos-jammy:1.7`), 20 потоків.

| Етап | Час |
|---|---|
| `prepare` (feeds update/install, defconfig) | ~1 хв |
| `toolchain` | ~16 хв |
| `build rut260-hello rut260-io-watch` (з libubox/libubus) | ~2 хв |
| `build vuci-app-rut260-hello` (уперше збирає vuci-ui-core/node-модулі) | ~17 хв |
| `pm …` | секунди |

Результат: `rut260-hello_1.0.0-1_mipsel_24kc.ipk` (7 КБ, ELF MIPS32r2), `rut260-io-watch_1.0.0-1_all.ipk`,
`vuci-app-rut260-hello-{api,ui}_1.0.0-1_mipsel_24kc.ipk` та архіви Package Manager
`rut260_hello.tar.gz`, `rut260_io_watch.tar.gz`, `rut260_hello_app.tar.gz` (підписані локальним ключем).
Шаблони `rsdk new c|shell|lua` теж збираються. На маршрутизатор пакети поки не встановлювалися.
