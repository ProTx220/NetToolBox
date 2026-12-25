# Телеметрія Starlink для RUT260

Три пакети:

| Пакет | Що встановлює | Розмір ipk |
|---|---|---|
| `starlink-telemetry` | `/usr/bin/starlinkctl` (C, ~15 КБ) + `/etc/config/starlink` | див. `out/` |
| `vuci-app-starlink-api` | REST: `GET /api/starlink/status`, `/api/starlink/history`, `GET\|PUT /api/starlink_c/config/main` | |
| `vuci-app-starlink-ui` | сторінка **Services → Starlink** у WebUI | |

Усі залежності (libcurl з nghttp2, libuci-lua, luci-lib-jsonc) уже є в прошивці RUT2M —
пакети додають лише власні десятки кілобайтів.

## Як це працює

```
WebUI (Vue) ──/api/starlink/status──▶ api-core (Lua) ──popen──▶ starlinkctl status
                                                                  │ gRPC, HTTP/2 cleartext
                                                                  ▼
                                    Starlink dish 192.168.100.1:9200
                                    SpaceX.API.Device.Device/Handle
                                    Request{get_status=1004} → Response{dish_get_status=2004}
```

* Тарілка віддає gRPC без TLS і без авторизації на `192.168.100.1:9200` (і gRPC-Web на `:9201`).
  Адреса доступна через маршрутизатор Starlink, а в режимі bypass — напряму, якщо на WAN RUT260 є
  маршрут до `192.168.100.0/24` (у bypass може знадобитися статичний маршрут або аліас на WAN).
* `starlinkctl` — власний мінімальний клієнт: кадр gRPC (5 байтів + protobuf) надсилається через
  libcurl з `CURL_HTTP_VERSION_2_PRIOR_KNOWLEDGE`, відповідь розбирає власний декодер
  protobuf (без libprotobuf) за номерами полів. Невідомі поля пропускаються, тому нові
  прошивки тарілки, які додають поля, не ламають розбір.
* Номери полів узято зі схеми `SpaceX.API.Device` (її віддає сама тарілка через gRPC reflection)
  і звірено за двома незалежними копіями: `ewilken/starlink-rs` (2021) та `clarkzjw/starlink-grpc-golang` (2025).

## starlinkctl

```sh
starlinkctl status                         # JSON: стан, затримка, швидкості, перешкоди, GPS, alerts
starlinkctl history 60                     # останні 60 с (до 900) затримки / втрат / швидкостей
starlinkctl -H 192.168.100.1 -p 9200 -t 3 status
starlinkctl -w status                      # gRPC-Web (HTTP/1.1, порт 9201)
starlinkctl raw-status > s.bin             # сирий protobuf: protoc --decode_raw < s.bin
```

Приклад виводу `status` (скорочено):

```json
{"ok":true,"api_version":29,
 "device":{"id":"ut01000000-...","hardware_version":"rev3_proto2","software_version":"...","country_code":"UA",...},
 "uptime_s":86461,"state":"CONNECTED","outage":null,
 "pop_ping_latency_ms":38.75,"pop_ping_drop_rate":0.0125,
 "downlink_throughput_bps":123456,"uplink_throughput_bps":23456.2,
 "obstruction":{"currently_obstructed":false,"fraction_obstructed":0.0315,...},
 "boresight_azimuth_deg":-12.5,"boresight_elevation_deg":64.25,
 "gps":{"valid":true,"sats":13},"eth_speed_mbps":1000,
 "mobility_class":"NOMADIC","class_of_service":"BUSINESS","software_update_state":"IDLE",
 "alerts":["thermal_throttle","roaming"]}
```

`state` = `CONNECTED` або причина outage (`OBSTRUCTED`, `NO_SCHEDULE`, `NO_SATS`, `BOOTING`,
`STOWED`, `THERMAL_SHUTDOWN`, `SKY_SEARCH`, …). У разі помилки — `{"ok":false,"error":"..."}` і код 1.

Використання у власних скриптах на маршрутизаторі:

```sh
lat=$(starlinkctl status | jsonfilter -e '@.pop_ping_latency_ms')
starlinkctl status | jsonfilter -e '@.alerts[*]' | logger -t starlink
```

## Збирання та встановлення

```sh
./rsdk build starlink-telemetry vuci-app-starlink
./rsdk pm vuci-app-starlink      # out/<ver>/starlink_telemetry_app.tar.gz (CLI + API + UI)
./rsdk deploy starlink-telemetry vuci-app-starlink --host 192.168.1.1
./rsdk ssh 'starlinkctl status'
```

Налаштування: WebUI (картка «Connection to the dish») або
`uci set starlink.main.host=192.168.100.1; uci commit starlink`.

## Тести (на хості, без тарілки)

`test/run_tests.sh` збирає `starlinkctl` для хоста з ASan/UBSan і проганяє його проти імітатора тарілки
на Python grpcio (та сама схема плюс навмисно невідомі поля), через gRPC/HTTP2 і через gRPC-Web:
статус, статус з outage, історія з переходом кільцевого буфера, помилка gRPC, недоступний хост,
побайтовий `raw-status`.

```sh
bash packages/starlink-telemetry/test/run_tests.sh   # потрібні cc, libcurl-dev (HTTP/2), python3-venv
```

Крос-зібраний бінарний файл з ipk також перевірено на тих самих сценаріях під `qemu-mipsel` з musl і
libcurl/nghttp2 зі `staging_dir` прошивки:

```sh
R=/tmp/mipsroot; T=~/rut260-work/RUT2M_R_GPL_00.07.24.8
mkdir -p $R/lib $R/usr/lib
cp -a $T/staging_dir/toolchain-mipsel_24kc_gcc-8.4.0_musl/lib/. $R/lib/
cp -a $T/staging_dir/target-mipsel_24kc_musl/usr/lib/*.so* $R/usr/lib/
qemu-mipsel -L $R -E LD_LIBRARY_PATH=/usr/lib:/lib ./starlinkctl -H 127.0.0.1 -p 19200 status
```

## Обмеження та що далі

* Перевірено на імітаторі (x86 з ASan і MIPS під qemu); на справжній тарілці ще не запускалося.
* Карта перешкод (`dish_get_obstruction_map`), керування (stow/reboot) і фоновий збір метрик
  не реалізовані. Логічні наступні кроки: procd-сервіс, який пише тривоги в журнал/SMS,
  і вивантаження метрик через штатний Data to Server / MQTT.
