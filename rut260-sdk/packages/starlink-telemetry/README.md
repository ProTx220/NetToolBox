# Starlink telemetry для RUT260

Три пакета:

| Пакет | Что ставит | Размер ipk |
|---|---|---|
| `starlink-telemetry` | `/usr/bin/starlinkctl` (C, ~15 КБ) + `/etc/config/starlink` | см. `out/` |
| `vuci-app-starlink-api` | REST: `GET /api/starlink/status`, `/api/starlink/history`, `GET|PUT /api/starlink_c/config/main` | |
| `vuci-app-starlink-ui` | страница **Services → Starlink** в WebUI | |

Все зависимости (libcurl с nghttp2, libuci-lua, luci-lib-jsonc) уже есть в прошивке RUT2M —
пакеты добавляют только свои десятки килобайт.

## Как это работает

```
WebUI (Vue) ──/api/starlink/status──▶ api-core (Lua) ──popen──▶ starlinkctl status
                                                                  │ gRPC, HTTP/2 cleartext
                                                                  ▼
                                    Starlink dish 192.168.100.1:9200
                                    SpaceX.API.Device.Device/Handle
                                    Request{get_status=1004} → Response{dish_get_status=2004}
```

* Тарелка отдаёт gRPC без TLS и без авторизации на `192.168.100.1:9200` (и gRPC-Web на `:9201`).
  Адрес доступен через роутер Starlink, а в bypass-режиме — напрямую, если на WAN RUT260 есть
  маршрут до `192.168.100.0/24` (в bypass может понадобиться статический маршрут/алиас на WAN).
* `starlinkctl` — свой минимальный клиент: кадр gRPC (5 байт + protobuf) отправляется через
  libcurl с `CURL_HTTP_VERSION_2_PRIOR_KNOWLEDGE`, ответ разбирается собственным декодером
  protobuf (без libprotobuf) по номерам полей. Неизвестные поля пропускаются, поэтому новые
  прошивки тарелки, добавляющие поля, не ломают разбор.
* Номера полей взяты из схемы `SpaceX.API.Device` (её отдаёт сама тарелка через gRPC reflection),
  сверены по двум независимым копиям: `ewilken/starlink-rs` (2021) и `clarkzjw/starlink-grpc-golang` (2025).

## starlinkctl

```sh
starlinkctl status                         # JSON: состояние, задержка, скорости, препятствия, GPS, alerts
starlinkctl history 60                     # последние 60 с (до 900) задержки / потерь / скоростей
starlinkctl -H 192.168.100.1 -p 9200 -t 3 status
starlinkctl -w status                      # gRPC-Web (HTTP/1.1, порт 9201)
starlinkctl raw-status > s.bin             # сырой protobuf: protoc --decode_raw < s.bin
```

Пример вывода `status` (сокращён):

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

`state` = `CONNECTED` или причина outage (`OBSTRUCTED`, `NO_SCHEDULE`, `NO_SATS`, `BOOTING`,
`STOWED`, `THERMAL_SHUTDOWN`, `SKY_SEARCH`, …). При ошибке — `{"ok":false,"error":"..."}` и код 1.

Использование в своих скриптах на роутере:

```sh
lat=$(starlinkctl status | jsonfilter -e '@.pop_ping_latency_ms')
starlinkctl status | jsonfilter -e '@.alerts[*]' | logger -t starlink
```

## Сборка и установка

```sh
./rsdk build starlink-telemetry vuci-app-starlink
./rsdk pm vuci-app-starlink      # out/<ver>/starlink_telemetry_app.tar.gz (CLI + API + UI)
./rsdk deploy starlink-telemetry vuci-app-starlink --host 192.168.1.1
./rsdk ssh 'starlinkctl status'
```

Настройки: WebUI (карточка «Connection to the dish») или
`uci set starlink.main.host=192.168.100.1; uci commit starlink`.

## Тесты (на хосте, без тарелки)

`test/run_tests.sh` собирает `starlinkctl` для хоста с ASan/UBSan и гоняет его против mock-тарелки
на Python grpcio (та же схема, плюс заведомо неизвестные поля), по gRPC/HTTP2 и по gRPC-Web:
статус, статус с outage, история с переходом кольцевого буфера, ошибка gRPC, недоступный хост,
байт-в-байт `raw-status`.

```sh
bash packages/starlink-telemetry/test/run_tests.sh   # нужны cc, libcurl-dev (HTTP/2), python3-venv
```

Кросс-собранный бинарь из ipk тоже проверен на тех же сценариях под `qemu-mipsel` с musl и
libcurl/nghttp2 из `staging_dir` прошивки:

```sh
R=/tmp/mipsroot; T=~/rut260-work/RUT2M_R_GPL_00.07.24.8
mkdir -p $R/lib $R/usr/lib
cp -a $T/staging_dir/toolchain-mipsel_24kc_gcc-8.4.0_musl/lib/. $R/lib/
cp -a $T/staging_dir/target-mipsel_24kc_musl/usr/lib/*.so* $R/usr/lib/
qemu-mipsel -L $R -E LD_LIBRARY_PATH=/usr/lib:/lib ./starlinkctl -H 127.0.0.1 -p 19200 status
```

## Ограничения и что дальше

* Проверено на mock-сервере (x86 с ASan и MIPS под qemu); на живой тарелке ещё не запускалось.
* Карта препятствий (`dish_get_obstruction_map`), управление (stow/reboot) и сбор метрик в
  фоне не реализованы. Логичные следующие шаги: procd-сервис, пишущий тревоги в журнал/SMS,
  и выгрузка метрик через штатный Data to Server / MQTT.
