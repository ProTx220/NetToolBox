# RUT260 — апаратна платформа

Джерела (звірені між собою):

* даташит Teltonika RUT260 v12 (2023);
* wiki: *RUT260 Interfaces / Powering Options / Power Consumption / LEDs / Input/Output / Device Recovery*;
* вихідний код GPL `RUT2M_R_GPL_00.07.24.8`: `target/linux/ramips/dts/mt7628an_teltonika_rut2m.dts`,
  `target/linux/ramips/image/devices/rut2xx_family.mk`, `target/linux/ramips/image/mt76x8.mk`;
* відповіді API справжнього RUT260 (`qt/probe-rut260-2/responses/device.json`, прошивка RUT2M_R_00.07.24.3).

Де джерела розходяться, це зазначено.

## 1. Платформа одним рядком

| Параметр | Значення |
|---|---|
| Сімейство прошивки | **RUT2M** (спільна для RUT200, RUT241, RUT260) |
| Board name / DT compatible | `teltonika,rut2m` / `mediatek,mt7628an-soc` |
| SoC | **MediaTek MT7628AN** (ver:1 eco:2), 1 ядро **MIPS 24KEc @ 580 МГц**, little-endian |
| OpenWrt target | `ramips/mt76x8`, профіль `DEVICE_teltonika_rut2m` |
| Архітектура пакетів (opkg) | **`mipsel_24kc`** |
| Прапорці компілятора | `-Os -pipe -mno-branch-likely -mips32r2 -mtune=24kc` |
| Toolchain | GCC **8.4.0**, binutils **2.34**, libc **musl** |
| Ядро | Linux **5.15.200** (у Teltonika власна гілка поверх OpenWrt) |
| База ОС | OpenWrt **21.02.0** r16279-5cc0535800 → RutOS 07.xx |
| RAM | 128 МБ DDR2/DDR3 (даташит: DDR3, дистриб'ютори: DDR2); у Linux видно ≈ 119.5 МБ |
| Flash | 16 МБ SPI NOR (`jedec,spi-nor`, 10 МГц), squashfs + jffs2 overlay |
| Вільно під пакети | **≈ 3 МБ** (overlay 3.68 МБ загалом; на справжньому маршрутизаторі зайнято 0.64 МБ) |
| CPU count | 1, без SMP, без FPU (soft-float) |

> На маршрутизаторі це видно так: `ubus call system board` → `"system": "MediaTek MT7628AN ver:1 eco:2"`,
> `"target": "ramips/mt76x8"`, `"board_name": "teltonika,rut2m"`.

## 2. Стільниковий зв'язок

| Параметр | Значення |
|---|---|
| Модем | **MeigLink SLM828G-EU** (USB `2dee:4d22`, драйвер `gobinet`, керування через AT, 115200) |
| Прошивка модема (справжній маршрутизатор) | `SLM828G-EU06_1.57.2_EQ100` |
| Категорія | LTE **Cat 6**, 3GPP Release 12, carrier aggregation |
| Швидкість | LTE до 300 Мбіт/с DL / 50 Мбіт/с UL; 3G до 42 / 5.76 Мбіт/с |
| LTE FDD | B1, B3, B5, B7, B8, B20, B28, B32 |
| LTE TDD | B38, B39, B40, B41, B42, B43 |
| 3G (WCDMA) | B1 (2100), B3 (1800), B5 (850) |
| SIM | 1 × Mini-SIM (2FF), 1.8/3 В, зовнішній тримач; eSIM — опційно (інша ревізія) |
| Антени | 2 × SMA female (MAIN + AUX) |
| VoLTE | підтримується (`volte: true`) |
| IPv6, multi-APN | так |
| GNSS | **немає** (поле `gps: "3"` у board.json — це опція модема, фізично антени GNSS немає) |

Регіон: версія `RUT260 0*****` — Європа (крім РФ/РБ), Близький Схід, Африка, Австралія, Нова Зеландія.

## 3. Wi-Fi

| Параметр | Значення |
|---|---|
| Радіо | вбудоване в MT7628 (`wmac`), драйвер **mt76 / mt7603** (`kmod-mt7603_515`) |
| Стандарт | IEEE 802.11 b/g/n (Wi-Fi 4), лише **2.4 ГГц** |
| Режими | AP, STA (одночасно — на справжньому маршрутизаторі працюють `ap` + `sta`), до 4 BSSID (`wlan0 4`) |
| Клієнти | до 50 |
| Безпека | WPA3-EAP, WPA3-SAE, WPA2-Enterprise (PEAP), WPA2-PSK, WEP; AES-CCMP, TKIP; ізоляція клієнтів |
| Інше | 802.11r (fast roaming), прихований SSID, Hotspot (captive portal) |
| Антена | 1 × RP-SMA female |
| EEPROM калібрування | розділ `factory` + 0x20000 |
| MAC | з розділу `config` (зміщення 0), Wi-Fi = базовий MAC + 2 |

## 4. Ethernet

| Параметр | Значення |
|---|---|
| Порти | 2 × RJ45 10/100 Мбіт/с (1 × WAN, 1 × LAN), auto MDI/MDIX, 802.3/802.3u/802.3az |
| Комутатор | вбудований ESW MT7628 (`swconfig`, `switch0`), `mediatek,portmap = 0x3e` |
| Розкладка | порт 1 → LAN, порт 0 → WAN, порт 6 → CPU (`eth0`, tagged) |
| Інтерфейси Linux | `eth0.1` = LAN (типово static 192.168.1.1), `eth0.2` = WAN (DHCP) |
| VLAN | до 16, 2 зарезервовані, MTU ≤ 1500 |
| Апаратний NAT | **немає** (`hnat: false`), є software flow offload (`nat_offloading`) |
| Passive PoE | лише на **LAN**, 9–30 В, пари 4,5 (+) / 7,8 (−), Mode B. НЕ сумісний з 802.3af/at |

## 5. Вхід/вихід (I/O)

Обидва сигнали виведені на 4-контактний роз'єм живлення.

| Контакт | Колір дроту | Призначення |
|---|---|---|
| 1 | червоний | +9…30 В DC |
| 2 | чорний | GND |
| 3 | зелений | **DIN1** — цифровий вхід, неізольований: 0–6 В = «0», 8 В…Vжив = «1» |
| 4 | білий | **DOUT1** — відкритий колектор, до 30 В / 300 мА |

Програмний доступ (демон `iomand`, ubus):

```sh
ubus call ioman.gpio.din1 status        # {"value":"0","direction":"in","bi_dir":false,"invert_input":false}
ubus call ioman.gpio.dout1 status
ubus call ioman.gpio.dout1 update '{"value":"1"}'   # увімкнути вихід
```

Прив'язка GPIO SoC залежить від апаратної ревізії (з DTS):

| Сигнал | HW ревізії 0–2 | HW ревізії 3+ |
|---|---|---|
| `GPIO_IN_1` (din1) | GPIO 4 | GPIO 0 |
| `GPIO_OUT_1` (dout1) | GPIO 5 | GPIO 6 |

Справжній маршрутизатор: `mnfinfo.hwver = "0004"` → ревізія 4 → DIN = GPIO 0, DOUT = GPIO 6.
**Не чіпайте ці GPIO напряму через sysfs/libgpiod** — ними володіє `iomand`; користуйтеся ubus.

## 6. Інші GPIO, світлодіоди, кнопка

| Функція | GPIO | Примітка |
|---|---|---|
| `modem_reset` | 2 | gpio-export, вихід |
| `modem_power` | 3 | gpio-export, вихід |
| Кнопка Reset | 46 | active-low, `KEY_RESTART` |
| LED LAN (`eth1_led`) | 42 | active-low |
| LED WAN (`eth2_led`) | 43 | active-low |
| LED 2G/3G/4G (`mob_gen_2/3/4`) | 39 / 40 / 41 | |
| LED рівня сигналу (`mob_ssid_1…5`) | 11, 44, 36(low), 1, 45(low) | trigger `timer` |

Світлодіодами керує демон `ledman`. Власний LED-ефект — через `/sys/class/leds/<label>/`,
але `ledman` перезапише стан; для власної індикації краще зупинити його логіку
або скористатися вільними режимами.

Кнопка Reset: < 4 с — перезавантаження; ≥ 6 с — скидання до користувацьких типових налаштувань (якщо задані);
≥ 12 с — заводське скидання; > 20 с — нічого. Утримання під час подачі живлення + 5 с → bootloader
(веб-прошивальник на 192.168.1.1).

Світлодіоди стану: 2 × тип мережі (3G/4G), 5 × рівень сигналу, 1 × LAN, 1 × WAN, 1 × Power.

## 7. Карта SPI-flash (16 МБ)

| Розділ (mtd) | Зміщення | Розмір | Вміст |
|---|---|---|---|
| `u-boot` | 0x000000 | 128 КБ | завантажувач (read-only) |
| `config` | 0x020000 | 64 КБ | mnfinfo: MAC, серійний номер, пароль, конфігурація SIM (read-only, nvmem) |
| `factory` | 0x030000 | 192 КБ | калібрування Wi-Fi (read-only) |
| `firmware` | 0x060000 | 15.06 МБ | uImage (ядро) + squashfs rootfs + jffs2 `rootfs_data` |
| `event-log` | 0xF70000 | 576 КБ | постійний журнал подій |

Корінь: `root=/dev/mtdblock5` (squashfs, read-only), поверх нього — overlay jffs2 (`/overlay`).
Блок squashfs 64 КБ (з 7.24.6 changelog згадує перехід на блоки ФС по 256 КБ).
Образ прошивки для WebUI: `RUT2M_R_00.07.24.x_WEBUI.bin`, ≈ 12 МБ.

Наслідки для розробника:

* **Flash — головний дефіцит.** Під користувацькі пакети є ≈ 3 МБ. Статично скомпонований
  бінарний файл на 1 МБ — це вже третина вільного місця. Використовуйте спільні бібліотеки прошивки
  (libubox, libubus, libuci, libjson-c, libcurl, libopenssl уже є).
* **Flash зношується.** Не пишіть у `/etc`, `/overlay` часто; журнали й тимчасові дані — у `/tmp`
  (tmpfs, RAM). Teltonika прямо попереджає: часті записи призводять до відмови завантаження.
* **RAM** ≈ 119 МБ, на справжньому маршрутизаторі вільно ≈ 37 МБ за штатного навантаження. Демону розумно
  вкладатися в одиниці мегабайтів RSS.

## 8. Живлення та споживання

| Параметр | Значення |
|---|---|
| Роз'єм | 4-pin industrial DC (див. §5) |
| Діапазон | 9–30 В DC, захист від переполюсування та імпульсних перенапруг |
| БЖ у комплекті | 9 В, 9 Вт |
| Passive PoE | LAN, 9–30 В; за двох джерел пріоритет має роз'єм (перемикання може перезавантажити) |
| Споживання | idle < 2 Вт, максимум < 6.5 Вт |

Заміри Teltonika (wiki *RUT260 Power Consumption*):

| Режим | 9 В | 12 В | 24 В | 30 В |
|---|---|---|---|---|
| Idle, без SIM | 1.07 Вт | 0.94 Вт | 0.96 Вт | 0.99 Вт |
| Idle + мобільні дані | 1.08 | 1.11 | 1.13 | 1.16 |
| Дані + 1 LAN-клієнт (iPerf) | 1.36 | 1.38 | 1.41 | 1.43 |
| Макс. LTE + LAN + CPU 100 % + Wi-Fi | 2.78 | 2.86 | 2.90 | 2.96 |

## 9. Механіка та середовище

| Параметр | Значення |
|---|---|
| Корпус | алюміній + пластикові панелі |
| Розміри (Ш × В × Г) | 83 × 25 × 74 мм (без роз'ємів); з антенними роз'ємами глибина ≈ 80 мм |
| Маса | 130 г (у `rut2xx_family.mk` для сімейства вказано 125 г) |
| Монтаж | DIN-рейка, пласка поверхня |
| Температура | −40…+75 °C |
| Вологість | 10–90 % без конденсації |
| Захист | IP30 |
| Сертифікати | CE/RED, CB, UKCA, UCRF, RCM, EAC, WEEE, R118, MTCTE |
| Коди | HS 851762, HTS 8517.62.00, артикул `RUT260000000` (Euro PSU) |

У комплекті: маршрутизатор, БЖ 9 Вт, 2 LTE-антени (SMA), 1 антена Wi-Fi (RP-SMA), кабель Ethernet 1.5 м,
SIM-адаптери, QSG.

## 10. Інтерфейси для налагодження

* **UART** — на платі (виробничий), `console=ttyS0,115200`. Корпус треба відкривати.
* **SSH** — порт 22, типово лише LAN, користувач `root`, пароль = пароль `admin` WebUI.
* **WebUI CLI** — System → Maintenance → CLI (shellinabox).
* **Bootloader (U-Boot)** — HTTP-прошивальник на 192.168.1.1, якщо утримувати Reset під час увімкнення.
  Щоб залити власний образ через bootloader, його треба підписати (`make sign`).

Типово відкриті порти: 22/tcp (LAN), 53, 80 (→ 443), 443/tcp, 67/udp, 546-547/udp (IPv6).

## 11. Як RUT260 співвідноситься із сусідами за збіркою

`RUT2M` збирає один образ на три моделі; модель визначається під час роботи за mnfinfo
(`RUT26000XXXX` → RUT260). Відмінності RUT260 від RUT241/RUT200: модем Cat 6 (MeigLink SLM828),
немає `sim_sel` GPIO (одна SIM), I/O на інших GPIO, немає TPM. Пакети, зібрані цим SDK,
бінарно сумісні з усіма трьома.
