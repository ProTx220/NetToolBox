# Інтерфейси пристрою: REST API, ubus, UCI, CLI

## 1. REST API (те, що використовують WebUI і TeltoBox)

| | |
|---|---|
| База | `https://<router>/api/…` (порт 443, сертифікат самопідписаний) |
| Вхід | `POST /api/login` `{"username":"admin","password":"…"}` → `data.token`, `data.expires` (~299 с) |
| Авторизація | заголовок `Authorization: Bearer <token>` |
| Вихід | `POST /api/logout` |
| Успіх | `{"success": true, "data": …}` |
| Помилка | `{"success": false, "errors": [{"code": 122, "error": "…", "source": "…", "section": "…"}]}` |
| Специфікація | OpenAPI 3.0 для кожної прошивки: `https://developers.teltonika-networks.com/docs/available-docs.json` → `/docs/<fw>_v<api>.json` (у специфікації шляхи без `/api`) |

Угоди:

```
GET    /api/<svc>/config                 список секцій (?all_options=1 — усі опції)
GET    /api/<svc>/config/<id>
POST   /api/<svc>/config                 {"data": {...}}             створити
PUT    /api/<svc>/config/<id>            {"data": {...}}             змінити
PUT    /api/<svc>/config                 {"data": [{id, ...}, ...]}  пакетно
DELETE /api/<svc>/config                 {"data": ["id1", ...]}
GET    /api/<svc>/global                 «загальна» секція сервісу (де є)
GET    /api/<svc>/status
POST   /api/<svc>/actions/<action>       {"data": {...}}
```

Ендпоінти, перевірені на справжньому RUT260 (7.24.3), — `qt/probe-rut260-2/report.txt`; головні:

| Ендпоінт | Що |
|---|---|
| `GET /api/system/device/status` | модель, `static.fw_version`, `static.kernel`, `board.hwinfo`, `mnfinfo`, модеми |
| `GET /api/system/device/usage/status` | uptime, load, RAM/flash у МБ |
| `GET /api/modems/status` | модем: IMEI, оператор, RSRP/RSRQ/SINR, стан SIM |
| `GET /api/interfaces/status` | мережеві інтерфейси |
| `GET /api/wireless/interfaces/status` | Wi-Fi |
| `GET /api/package_manager/all_packages/status` | пакети (`package`, `tlt_name`, `version`, `type_str`, `size`) |
| `POST /api/package_manager/actions/{install,remove,update,upload}_package` | керування пакетами |
| `GET /api/firmware/device/status`, `…/updates/status` | версія, доступні оновлення |
| `POST /api/diagnostics/actions/{ping,traceroute,nslookup}` | діагностика |

Клієнт: `tools/rutapi.py` (stdlib Python):

```sh
python tools/rutapi.py -H 192.168.1.1 whoami
python tools/rutapi.py get /system/device/usage/status
python tools/rutapi.py put /rut260_hello_c/config/main '{"interval":"10"}'
```

## 2. ubus (на маршрутизаторі, SSH)

```sh
ubus list                                    # усі об'єкти
ubus -v list ioman.gpio.din1                 # методи й аргументи
ubus call system board
ubus call system info
ubus call network.interface dump
ubus call network.interface.mob1s1a1 status
ubus call ioman.gpio.din1 status
ubus call ioman.gpio.dout1 update '{"value":"1"}'
ubus call service list '{"name":"rut260-hello"}'
ubus listen                                  # усі події
ubus send my.event '{"k":"v"}'               # власна подія
```

Об'єкти, які додають приклади SDK: `rut260.hello` (`status`, `set_message`, `io`), подія `rut260.hello.tick`.

## 3. UCI — основні конфіги RutOS

| Файл | Що всередині |
|---|---|
| `network` | інтерфейси: `lan` (eth0.1), `wan` (eth0.2), `mob1s1a1` (модем), VLAN |
| `wireless` | `radio0` (MT7628), `wifi-iface` AP/STA |
| `simcard` | PIN, APN, параметри SIM |
| `firewall` | зони, правила, прокидання портів |
| `dhcp` | dnsmasq, пули |
| `system` | hostname, NTP, часовий пояс, LED |
| `ioman` | імена/інверсія/стани I/O |
| `vuci` | WebUI (`firstlogin`, сеанси) |
| `rms_mqtt` | RMS |
| `package_restore` | відновлення пакетів після оновлення |

```sh
uci show network.lan
uci set network.lan.ipaddr=192.168.10.1; uci commit network; /etc/init.d/network reload
```

Набір конфігів залежить від установлених пакетів; повний список — `ls /etc/config`.

## 4. CLI-утиліти RutOS

| Команда | Призначення |
|---|---|
| `gsmctl` | модем: `-q` сигнал, `-A 'AT…'`, `-S -s "<номер> <текст>"` SMS, `-i` IMEI … (`gsmctl --help`) |
| `mnf_info` | заводські дані (серійний номер, MAC, batch, hwver) |
| `opkg` | пакети: `list-installed`, `install`, `remove`, `print-architecture` |
| `logread` | журнал (`-f` стежити, `-e` фільтр) |
| `firstboot` + `reboot` | заводське скидання |
| `sysupgrade` | прошивання з CLI (краще через WebUI/API) |
| `jsonfilter`, `jshn` | JSON у shell |

## 5. SSH

* `ssh root@192.168.1.1` (пароль = пароль `admin` WebUI). Типово доступ лише з LAN.
* `dropbear` без `sftp-server`: сучасний `scp` типово використовує SFTP і не працює —
  використовуйте `scp -O …` або `ssh root@r 'cat > /tmp/f' < f` (так робить `rsdk deploy`).
* Ключі: WebUI → System → Administration → Access Control / SSH keys або `/etc/dropbear/authorized_keys`.
