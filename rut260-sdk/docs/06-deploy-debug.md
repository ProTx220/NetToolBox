# Встановлення та налагодження на маршрутизаторі

## 1. Встановлення пакета

| Спосіб | Команда | Коли |
|---|---|---|
| SSH + opkg | `./rsdk deploy <pkg>` (`ROUTER_HOST` у `sdk.local.conf` або `--host`) | розробка |
| WebUI Upload | System → Package Manager → Upload → `<name>.tar.gz` з `./rsdk pm` | кінцевим користувачам |
| REST | `python tools/rutapi.py pm-upload out/<ver>/<name>.tar.gz` | автоматизація |
| У прошивці | пакет `[*]` у menuconfig + `./rsdk world` | серійні пристрої |

`rsdk deploy` передає ipk через `ssh … 'cat > /tmp/x.ipk'` (у dropbear немає SFTP) і виконує
`opkg install --force-reinstall`, потім видаляє файл із `/tmp`.

Видалення: `./rsdk remove <pkg>` (= `opkg remove`).

**Перед встановленням** звірте версію прошивки маршрутизатора з версією GPL (`./rsdk info` → `/etc/version`).
Тестовий RUT260 на момент написання: `RUT2M_R_00.07.24.3`, GPL: `00.07.24.8` — для C-пакетів
краще оновити маршрутизатор до 07.24.8.

Чому це важливо: зібраний ipk залежить від версій ABI бібліотек прошивки, наприклад
`Depends: libc, libubox20240329, libubus20251019` у `rut260-hello` з GPL 07.24.8. Якщо на маршрутизаторі
інша версія libubus, `opkg` відмовиться ставити пакет із повідомленням про нерозв'язану залежність.

Локальний конфіг для свого маршрутизатора (`sdk.local.conf`, не потрапляє в коміти):

```sh
ROUTER_HOST="192.168.1.1"
```

## 2. Журнали та стан

```sh
./rsdk ssh 'logread -f -e rut260-hello'
./rsdk ssh 'ubus call service list "{\"name\":\"rut260-hello\"}"'   # pid, respawn, команда
./rsdk ssh '/etc/init.d/rut260-hello restart'
./rsdk ssh 'top -b -n1 | head -20; free; df -h /overlay'
```

`procd_set_param stdout 1 / stderr 1` перенаправляє вивід демона в `logread`.

## 3. Налагодження C-коду

1. **Журнали** — `syslog()` + `logread`, перший засіб.
2. **Запуск вручну**: зупинити сервіс і запустити бінарний файл у foreground:
   `/etc/init.d/rut260-hello stop; rut260-hello -i 5`.
3. **gdbserver**: увімкніть `gdbserver` у menuconfig (Development) як `M`, зберіть і встановіть:
   ```sh
   ./rsdk make menuconfig            # Development → gdbserver = M
   ./rsdk build gdbserver && ./rsdk deploy gdbserver
   ./rsdk ssh 'gdbserver :9000 /usr/sbin/rut260-hello -i 5'
   # на хості — gdb з toolchain і бінарний файл із символами з build_dir:
   eval "$(./rsdk env)"
   mipsel-openwrt-linux-musl-gdb ~/rut260-work/RUT2M_R_GPL_00.07.24.8/build_dir/target-mipsel_24kc_musl/rut260-hello-1.0.0/rut260-hello
   (gdb) target remote 192.168.1.1:9000
   ```
   (gdb для хоста збирається за `CONFIG_GDB=y` у menuconfig → Advanced → Toolchain Options.)
   Не забудьте відкрити порт у firewall або скористайтеся `ssh -L 9000:127.0.0.1:9000`.
4. **strace** — пакет `strace` з feed `packages` (`M` → build → deploy).
5. Core dumps увімкнені в ядрі (`CONFIG_KERNEL_COREDUMP=y`): `ulimit -c unlimited`, ядро пише в
   поточний каталог — запускайте з `/tmp`.

## 4. Налагодження VuCI API

```sh
# Відповідь API напряму:
python tools/rutapi.py get /rut260_hello_f/status
# Помилки Lua видно в журналі:
./rsdk ssh 'logread | grep -i -E "api|lua" | tail -50'
# Після встановлення нового API-пакета маршрути перечитуються; якщо ні:
./rsdk ssh 'trigger_vuci_routes_reload'
```

## 5. Якщо маршрутизатор не завантажується

* Утримання Reset ≥ 12 с — заводське скидання (стирає overlay разом із пакетами).
* Failsafe/U-Boot: Reset під час подачі живлення, тримати 5 с → `http://192.168.1.1` (статична IP
  на ПК 192.168.1.x) → залити офіційний `RUT2M_R_00.07.24.x_WEBUI.bin`.
* Пакети з цього SDK живуть лише в overlay — заводське скидання їх видаляє.
