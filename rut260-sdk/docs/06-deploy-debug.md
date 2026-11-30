# Установка и отладка на роутере

## 1. Установка пакета

| Способ | Команда | Когда |
|---|---|---|
| SSH + opkg | `./rsdk deploy <pkg>` (`ROUTER_HOST` в `sdk.local.conf` или `--host`) | разработка |
| WebUI Upload | System → Package Manager → Upload → `<name>.tar.gz` из `./rsdk pm` | конечным пользователям |
| REST | `python tools/rutapi.py pm-upload out/<ver>/<name>.tar.gz` | автоматизация |
| В прошивке | пакет `[*]` в menuconfig + `./rsdk world` | серийные устройства |

`rsdk deploy` передаёт ipk через `ssh … 'cat > /tmp/x.ipk'` (у dropbear нет SFTP) и выполняет
`opkg install --force-reinstall`, затем удаляет файл из `/tmp`.

Удаление: `./rsdk remove <pkg>` (= `opkg remove`).

**Перед установкой** сверьте версию прошивки роутера с версией GPL (`./rsdk info` → `/etc/version`).
Тестовый RUT260 на момент написания: `RUT2M_R_00.07.24.3`, GPL: `00.07.24.8` — для C-пакетов
лучше обновить роутер до 07.24.8.

Почему это важно: собранный ipk зависит от версий ABI библиотек прошивки, например
`Depends: libc, libubox20240329, libubus20251019` у `rut260-hello` из GPL 07.24.8. Если на роутере
другая версия libubus, `opkg` откажется ставить пакет с сообщением о неразрешённой зависимости.

Локальный конфиг для своего роутера (`sdk.local.conf`, не коммитится):

```sh
ROUTER_HOST="192.168.1.1"
```

## 2. Логи и состояние

```sh
./rsdk ssh 'logread -f -e rut260-hello'
./rsdk ssh 'ubus call service list "{\"name\":\"rut260-hello\"}"'   # pid, respawn, команда
./rsdk ssh '/etc/init.d/rut260-hello restart'
./rsdk ssh 'top -b -n1 | head -20; free; df -h /overlay'
```

`procd_set_param stdout 1 / stderr 1` перенаправляет вывод демона в `logread`.

## 3. Отладка C-кода

1. **Логи** — `syslog()` + `logread`, первое средство.
2. **Запуск вручную**: остановить сервис и запустить бинарь в foreground:
   `/etc/init.d/rut260-hello stop; rut260-hello -i 5`.
3. **gdbserver**: включите `gdbserver` в menuconfig (Development) как `M`, соберите и поставьте:
   ```sh
   ./rsdk make menuconfig            # Development → gdbserver = M
   ./rsdk build gdbserver && ./rsdk deploy gdbserver
   ./rsdk ssh 'gdbserver :9000 /usr/sbin/rut260-hello -i 5'
   # на хосте — gdb из toolchain с неотстрипанным бинарём из build_dir:
   eval "$(./rsdk env)"
   mipsel-openwrt-linux-musl-gdb ~/rut260-work/RUT2M_R_GPL_00.07.24.8/build_dir/target-mipsel_24kc_musl/rut260-hello-1.0.0/rut260-hello
   (gdb) target remote 192.168.1.1:9000
   ```
   (gdb для хоста собирается при `CONFIG_GDB=y` в menuconfig → Advanced → Toolchain Options.)
   Не забудьте открыть порт в firewall или используйте `ssh -L 9000:127.0.0.1:9000`.
4. **strace** — пакет `strace` из feed `packages` (`M` → build → deploy).
5. Core dumps включены в ядре (`CONFIG_KERNEL_COREDUMP=y`): `ulimit -c unlimited`, ядро пишет в
   текущий каталог — запускайте из `/tmp`.

## 4. Отладка VuCI API

```sh
# Ответ API напрямую:
python tools/rutapi.py get /rut260_hello_f/status
# Ошибки Lua видны в журнале:
./rsdk ssh 'logread | grep -i -E "api|lua" | tail -50'
# После установки нового API-пакета маршруты перечитываются; если нет:
./rsdk ssh 'trigger_vuci_routes_reload'
```

## 5. Если роутер не загружается

* Удержание Reset ≥ 12 с — заводской сброс (сносит overlay вместе с пакетами).
* Failsafe/U-Boot: Reset при подаче питания, держать 5 с → `http://192.168.1.1` (статический IP
  на ПК 192.168.1.x) → залить официальный `RUT2M_R_00.07.24.x_WEBUI.bin`.
* Пакеты из этого SDK живут только в overlay — заводской сброс их удаляет.
