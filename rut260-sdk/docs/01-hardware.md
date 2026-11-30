# RUT260 — аппаратная платформа

Источники (сверены между собой):

* даташит Teltonika RUT260 v12 (2023);
* wiki: *RUT260 Interfaces / Powering Options / Power Consumption / LEDs / Input/Output / Device Recovery*;
* исходники GPL `RUT2M_R_GPL_00.07.24.8`: `target/linux/ramips/dts/mt7628an_teltonika_rut2m.dts`,
  `target/linux/ramips/image/devices/rut2xx_family.mk`, `target/linux/ramips/image/mt76x8.mk`;
* ответы API живого RUT260 (`qt/probe-rut260-2/responses/device.json`, прошивка RUT2M_R_00.07.24.3).

Где источники расходятся, это отмечено.

## 1. Платформа одной строкой

| Параметр | Значение |
|---|---|
| Семейство прошивки | **RUT2M** (общая для RUT200, RUT241, RUT260) |
| Board name / DT compatible | `teltonika,rut2m` / `mediatek,mt7628an-soc` |
| SoC | **MediaTek MT7628AN** (ver:1 eco:2), 1 ядро **MIPS 24KEc @ 580 МГц**, little-endian |
| OpenWrt target | `ramips/mt76x8`, профиль `DEVICE_teltonika_rut2m` |
| Архитектура пакетов (opkg) | **`mipsel_24kc`** |
| Флаги компилятора | `-Os -pipe -mno-branch-likely -mips32r2 -mtune=24kc` |
| Toolchain | GCC **8.4.0**, binutils **2.34**, libc **musl** |
| Ядро | Linux **5.15.200** (у Teltonika собственная ветка поверх OpenWrt) |
| База ОС | OpenWrt **21.02.0** r16279-5cc0535800 → RutOS 07.xx |
| RAM | 128 МБ DDR2/DDR3 (даташит: DDR3, дистрибьюторы: DDR2); в Linux видно ≈ 119.5 МБ |
| Flash | 16 МБ SPI NOR (`jedec,spi-nor`, 10 МГц), squashfs + jffs2 overlay |
| Свободно под пакеты | **≈ 3 МБ** (overlay 3.68 МБ всего; на живом роутере занято 0.64 МБ) |
| CPU count | 1, без SMP, без FPU (soft-float) |

> На роутере это видно так: `ubus call system board` → `"system": "MediaTek MT7628AN ver:1 eco:2"`,
> `"target": "ramips/mt76x8"`, `"board_name": "teltonika,rut2m"`.

## 2. Сотовая связь

| Параметр | Значение |
|---|---|
| Модем | **MeigLink SLM828G-EU** (USB `2dee:4d22`, драйвер `gobinet`, управление по AT, 115200) |
| Прошивка модема (живой роутер) | `SLM828G-EU06_1.57.2_EQ100` |
| Категория | LTE **Cat 6**, 3GPP Release 12, carrier aggregation |
| Скорость | LTE до 300 Мбит/с DL / 50 Мбит/с UL; 3G до 42 / 5.76 Мбит/с |
| LTE FDD | B1, B3, B5, B7, B8, B20, B28, B32 |
| LTE TDD | B38, B39, B40, B41, B42, B43 |
| 3G (WCDMA) | B1 (2100), B3 (1800), B5 (850) |
| SIM | 1 × Mini-SIM (2FF), 1.8/3 В, внешний держатель; eSIM — опционально (другая ревизия) |
| Антенны | 2 × SMA female (MAIN + AUX) |
| VoLTE | поддерживается (`volte: true`) |
| IPv6, multi-APN | да |
| GNSS | **нет** (поле `gps: "3"` в board.json — это модемная опция, физически антенны GNSS нет) |

Регион: версия `RUT260 0*****` — Европа (кроме РФ/РБ), Ближний Восток, Африка, Австралия, Новая Зеландия.

## 3. Wi-Fi

| Параметр | Значение |
|---|---|
| Радио | встроенное в MT7628 (`wmac`), драйвер **mt76 / mt7603** (`kmod-mt7603_515`) |
| Стандарт | IEEE 802.11 b/g/n (Wi-Fi 4), только **2.4 ГГц** |
| Режимы | AP, STA (одновременно — на живом роутере работают `ap` + `sta`), до 4 BSSID (`wlan0 4`) |
| Клиенты | до 50 |
| Безопасность | WPA3-EAP, WPA3-SAE, WPA2-Enterprise (PEAP), WPA2-PSK, WEP; AES-CCMP, TKIP; изоляция клиентов |
| Прочее | 802.11r (fast roaming), скрытый SSID, Hotspot (captive portal) |
| Антенна | 1 × RP-SMA female |
| EEPROM калибровки | раздел `factory` + 0x20000 |
| MAC | из раздела `config` (смещение 0), Wi-Fi = базовый MAC + 2 |

## 4. Ethernet

| Параметр | Значение |
|---|---|
| Порты | 2 × RJ45 10/100 Мбит/с (1 × WAN, 1 × LAN), auto MDI/MDIX, 802.3/802.3u/802.3az |
| Коммутатор | встроенный ESW MT7628 (`swconfig`, `switch0`), `mediatek,portmap = 0x3e` |
| Раскладка | порт 1 → LAN, порт 0 → WAN, порт 6 → CPU (`eth0`, tagged) |
| Интерфейсы Linux | `eth0.1` = LAN (по умолчанию static 192.168.1.1), `eth0.2` = WAN (DHCP) |
| VLAN | до 16, 2 зарезервированы, MTU ≤ 1500 |
| Аппаратный NAT | **нет** (`hnat: false`), есть software flow offload (`nat_offloading`) |
| Passive PoE | только на **LAN**, 9–30 В, пары 4,5 (+) / 7,8 (−), Mode B. НЕ совместим с 802.3af/at |

## 5. Вход/выход (I/O)

Оба сигнала выведены на 4-контактный разъём питания.

| Контакт | Цвет провода | Назначение |
|---|---|---|
| 1 | красный | +9…30 В DC |
| 2 | чёрный | GND |
| 3 | зелёный | **DIN1** — цифровой вход, неизолированный: 0–6 В = «0», 8 В…Vпит = «1» |
| 4 | белый | **DOUT1** — открытый коллектор, до 30 В / 300 мА |

Программный доступ (демон `iomand`, ubus):

```sh
ubus call ioman.gpio.din1 status        # {"value":"0","direction":"in","bi_dir":false,"invert_input":false}
ubus call ioman.gpio.dout1 status
ubus call ioman.gpio.dout1 update '{"value":"1"}'   # включить выход
```

Привязка GPIO SoC зависит от аппаратной ревизии (из DTS):

| Сигнал | HW ревизии 0–2 | HW ревизии 3+ |
|---|---|---|
| `GPIO_IN_1` (din1) | GPIO 4 | GPIO 0 |
| `GPIO_OUT_1` (dout1) | GPIO 5 | GPIO 6 |

Живой роутер: `mnfinfo.hwver = "0004"` → ревизия 4 → DIN = GPIO 0, DOUT = GPIO 6.
**Не трогайте эти GPIO напрямую через sysfs/libgpiod** — ими владеет `iomand`; используйте ubus.

## 6. Прочие GPIO, светодиоды, кнопка

| Функция | GPIO | Примечание |
|---|---|---|
| `modem_reset` | 2 | gpio-export, выход |
| `modem_power` | 3 | gpio-export, выход |
| Кнопка Reset | 46 | active-low, `KEY_RESTART` |
| LED LAN (`eth1_led`) | 42 | active-low |
| LED WAN (`eth2_led`) | 43 | active-low |
| LED 2G/3G/4G (`mob_gen_2/3/4`) | 39 / 40 / 41 | |
| LED уровня сигнала (`mob_ssid_1…5`) | 11, 44, 36(low), 1, 45(low) | trigger `timer` |

Светодиодами управляет демон `ledman`. Свой LED-эффект — через `/sys/class/leds/<label>/`,
но `ledman` перезапишет состояние; для собственных индикаций лучше остановить его логику
или использовать свободные режимы.

Кнопка Reset: < 4 с — перезагрузка; ≥ 6 с — сброс к пользовательским умолчаниям (если заданы);
≥ 12 с — заводской сброс; > 20 с — ничего. Удержание при подаче питания + 5 с → bootloader
(веб-прошивальщик на 192.168.1.1).

Светодиоды состояния: 2 × тип сети (3G/4G), 5 × уровень сигнала, 1 × LAN, 1 × WAN, 1 × Power.

## 7. Карта SPI-flash (16 МБ)

| Раздел (mtd) | Смещение | Размер | Содержимое |
|---|---|---|---|
| `u-boot` | 0x000000 | 128 КБ | загрузчик (read-only) |
| `config` | 0x020000 | 64 КБ | mnfinfo: MAC, серийник, пароль, SIM-конфиг (read-only, nvmem) |
| `factory` | 0x030000 | 192 КБ | калибровка Wi-Fi (read-only) |
| `firmware` | 0x060000 | 15.06 МБ | uImage (ядро) + squashfs rootfs + jffs2 `rootfs_data` |
| `event-log` | 0xF70000 | 576 КБ | постоянный журнал событий |

Корень: `root=/dev/mtdblock5` (squashfs, read-only), поверх — overlay jffs2 (`/overlay`).
Блок squashfs 64 КБ (с 7.24.6 changelog упоминает переход на 256 КБ блоки ФС).
Образ прошивки для WebUI: `RUT2M_R_00.07.24.x_WEBUI.bin`, ≈ 12 МБ.

Последствия для разработчика:

* **Flash — главный дефицит.** Под пользовательские пакеты ≈ 3 МБ. Статически слинкованный
  бинарь на 1 МБ — уже треть свободного места. Используйте общие библиотеки прошивки
  (libubox, libubus, libuci, libjson-c, libcurl, libopenssl уже есть).
* **Flash изнашивается.** Не пишите в `/etc`, `/overlay` часто; логи и временные данные — в `/tmp`
  (tmpfs, RAM). Teltonika прямо предупреждает: частые записи приводят к отказу загрузки.
* **RAM** ≈ 119 МБ, на живом роутере свободно ≈ 37 МБ при штатной нагрузке. Демону разумно
  укладываться в единицы мегабайт RSS.

## 8. Питание и потребление

| Параметр | Значение |
|---|---|
| Разъём | 4-pin industrial DC (см. §5) |
| Диапазон | 9–30 В DC, защита от переполюсовки, от импульсных перенапряжений |
| Комплектный БП | 9 В, 9 Вт |
| Passive PoE | LAN, 9–30 В; при двух источниках приоритет у разъёма (переключение может перезагрузить) |
| Потребление | idle < 2 Вт, максимум < 6.5 Вт |

Замеры Teltonika (wiki *RUT260 Power Consumption*):

| Режим | 9 В | 12 В | 24 В | 30 В |
|---|---|---|---|---|
| Idle, без SIM | 1.07 Вт | 0.94 Вт | 0.96 Вт | 0.99 Вт |
| Idle + мобильные данные | 1.08 | 1.11 | 1.13 | 1.16 |
| Данные + 1 LAN-клиент (iPerf) | 1.36 | 1.38 | 1.41 | 1.43 |
| Макс. LTE + LAN + CPU 100 % + Wi-Fi | 2.78 | 2.86 | 2.90 | 2.96 |

## 9. Механика и среда

| Параметр | Значение |
|---|---|
| Корпус | алюминий + пластиковые панели |
| Размеры (Ш × В × Г) | 83 × 25 × 74 мм (без разъёмов); с антенными разъёмами глубина ≈ 80 мм |
| Масса | 130 г (в `rut2xx_family.mk` для семейства указано 125 г) |
| Монтаж | DIN-рейка, плоская поверхность |
| Температура | −40…+75 °C |
| Влажность | 10–90 % без конденсации |
| Защита | IP30 |
| Сертификаты | CE/RED, CB, UKCA, UCRF, RCM, EAC, WEEE, R118, MTCTE |
| Коды | HS 851762, HTS 8517.62.00, артикул `RUT260000000` (Euro PSU) |

В комплекте: роутер, БП 9 Вт, 2 LTE-антенны (SMA), 1 Wi-Fi антенна (RP-SMA), Ethernet-кабель 1.5 м,
SIM-адаптеры, QSG.

## 10. Отладочные интерфейсы

* **UART** — на плате (производственный), `console=ttyS0,115200`. Корпус нужно вскрывать.
* **SSH** — порт 22, только LAN по умолчанию, пользователь `root`, пароль = пароль `admin` WebUI.
* **WebUI CLI** — System → Maintenance → CLI (shellinabox).
* **Bootloader (U-Boot)** — HTTP-прошивальщик на 192.168.1.1 при удержании Reset на включении.
  Чтобы залить собственный образ через bootloader, его надо подписать (`make sign`).

Открытые порты по умолчанию: 22/tcp (LAN), 53, 80 (→ 443), 443/tcp, 67/udp, 546-547/udp (IPv6).

## 11. Как RUT260 соотносится с соседями по сборке

`RUT2M` собирает один образ на три модели; модель определяется в рантайме по mnfinfo
(`RUT26000XXXX` → RUT260). Отличия RUT260 от RUT241/RUT200: модем Cat 6 (MeigLink SLM828),
нет `sim_sel` GPIO (одна SIM), I/O на других GPIO, нет TPM. Пакеты, собранные этим SDK,
бинарно совместимы со всеми тремя.
