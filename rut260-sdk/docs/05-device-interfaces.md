# Интерфейсы устройства: REST API, ubus, UCI, CLI

## 1. REST API (то, что использует WebUI и TeltoBox)

| | |
|---|---|
| База | `https://<router>/api/…` (порт 443, сертификат самоподписанный) |
| Вход | `POST /api/login` `{"username":"admin","password":"…"}` → `data.token`, `data.expires` (~299 с) |
| Авторизация | заголовок `Authorization: Bearer <token>` |
| Выход | `POST /api/logout` |
| Успех | `{"success": true, "data": …}` |
| Ошибка | `{"success": false, "errors": [{"code": 122, "error": "…", "source": "…", "section": "…"}]}` |
| Спецификация | OpenAPI 3.0 для каждой прошивки: `https://developers.teltonika-networks.com/docs/available-docs.json` → `/docs/<fw>_v<api>.json` (в спеке пути без `/api`) |

Конвенции:

```
GET    /api/<svc>/config                 список секций (?all_options=1 — все опции)
GET    /api/<svc>/config/<id>
POST   /api/<svc>/config                 {"data": {...}}             создать
PUT    /api/<svc>/config/<id>            {"data": {...}}             изменить
PUT    /api/<svc>/config                 {"data": [{id, ...}, ...]}  пакетно
DELETE /api/<svc>/config                 {"data": ["id1", ...]}
GET    /api/<svc>/global                 «общая» секция сервиса (где есть)
GET    /api/<svc>/status
POST   /api/<svc>/actions/<action>       {"data": {...}}
```

Проверенные на живом RUT260 (7.24.3) эндпоинты — `qt/probe-rut260-2/report.txt`; главные:

| Эндпоинт | Что |
|---|---|
| `GET /api/system/device/status` | модель, `static.fw_version`, `static.kernel`, `board.hwinfo`, `mnfinfo`, модемы |
| `GET /api/system/device/usage/status` | uptime, load, RAM/flash в МБ |
| `GET /api/modems/status` | модем: IMEI, оператор, RSRP/RSRQ/SINR, состояние SIM |
| `GET /api/interfaces/status` | сетевые интерфейсы |
| `GET /api/wireless/interfaces/status` | Wi-Fi |
| `GET /api/package_manager/all_packages/status` | пакеты (`package`, `tlt_name`, `version`, `type_str`, `size`) |
| `POST /api/package_manager/actions/{install,remove,update,upload}_package` | управление пакетами |
| `GET /api/firmware/device/status`, `…/updates/status` | версия, доступные обновления |
| `POST /api/diagnostics/actions/{ping,traceroute,nslookup}` | диагностика |

Клиент: `tools/rutapi.py` (stdlib Python):

```sh
python tools/rutapi.py -H 192.168.1.1 whoami
python tools/rutapi.py get /system/device/usage/status
python tools/rutapi.py put /rut260_hello_c/config/main '{"interval":"10"}'
```

## 2. ubus (на роутере, SSH)

```sh
ubus list                                    # все объекты
ubus -v list ioman.gpio.din1                 # методы и аргументы
ubus call system board
ubus call system info
ubus call network.interface dump
ubus call network.interface.mob1s1a1 status
ubus call ioman.gpio.din1 status
ubus call ioman.gpio.dout1 update '{"value":"1"}'
ubus call service list '{"name":"rut260-hello"}'
ubus listen                                  # все события
ubus send my.event '{"k":"v"}'               # своё событие
```

Объекты, добавляемые примерами SDK: `rut260.hello` (`status`, `set_message`, `io`), событие `rut260.hello.tick`.

## 3. UCI — основные конфиги RutOS

| Файл | Что внутри |
|---|---|
| `network` | интерфейсы: `lan` (eth0.1), `wan` (eth0.2), `mob1s1a1` (модем), VLAN |
| `wireless` | `radio0` (MT7628), `wifi-iface` AP/STA |
| `simcard` | PIN, APN, параметры SIM |
| `firewall` | зоны, правила, проброс портов |
| `dhcp` | dnsmasq, пулы |
| `system` | hostname, NTP, часовой пояс, LED |
| `ioman` | имена/инверсия/состояния I/O |
| `vuci` | WebUI (`firstlogin`, сессии) |
| `rms_mqtt` | RMS |
| `package_restore` | восстановление пакетов после обновления |

```sh
uci show network.lan
uci set network.lan.ipaddr=192.168.10.1; uci commit network; /etc/init.d/network reload
```

Набор конфигов зависит от установленных пакетов; полный список — `ls /etc/config`.

## 4. CLI-утилиты RutOS

| Команда | Назначение |
|---|---|
| `gsmctl` | модем: `-q` сигнал, `-A 'AT…'`, `-S -s "<номер> <текст>"` SMS, `-i` IMEI … (`gsmctl --help`) |
| `mnf_info` | заводские данные (серийник, MAC, batch, hwver) |
| `opkg` | пакеты: `list-installed`, `install`, `remove`, `print-architecture` |
| `logread` | журнал (`-f` следить, `-e` фильтр) |
| `firstboot` + `reboot` | заводской сброс |
| `sysupgrade` | прошивка из CLI (лучше через WebUI/API) |
| `jsonfilter`, `jshn` | JSON в shell |

## 5. SSH

* `ssh root@192.168.1.1` (пароль = пароль `admin` WebUI). Доступ по умолчанию только из LAN.
* `dropbear` без `sftp-server`: современный `scp` по умолчанию использует SFTP и не работает —
  используйте `scp -O …` или `ssh root@r 'cat > /tmp/f' < f` (так делает `rsdk deploy`).
* Ключи: WebUI → System → Administration → Access Control / SSH keys, или `/etc/dropbear/authorized_keys`.
