<p align="center">
  <img src="docs/assets/banner.png" alt="TeltoBox: a WinBox-style desktop client for Teltonika RutOS routers" width="100%">
</p>

**TeltoBox** is a desktop app for managing Teltonika routers that run RutOS (RUTX, RUT2xx, RUT9xx, TRB and others),
in the spirit of MikroTik's WinBox. You connect to a router and work in one native window. All of the router's
settings are in a sidebar menu, live status refreshes in place, and the whole fleet is a tab away. No browser
tabs, and no logging in to each WebUI separately.

Settings pages are not written by hand. TeltoBox downloads Teltonika's official OpenAPI specification for the
router's exact model and firmware, then builds every page of the WebUI menu from it. That is a few hundred pages
on a typical router (385 on a RUT260), with the same fields, help texts, dependencies and validation as the WebUI.

Runs on Windows and Linux. Written in C++ with Qt 6.

## Screenshots

| | |
|---|---|
| ![Router list](docs/screenshots/home.png) | ![Overview](docs/screenshots/overview.png) |
| Saved routers with live online status and latency | Router overview: uptime, load, memory, signal, interfaces |
| ![Mobile signal](docs/screenshots/mobile.png) | ![Port forwards](docs/screenshots/settings.png) |
| Mobile signal: RSRP / SINR / RSRQ / RSSI and history | A settings page built from the router's API spec |

## Features

**One window, like WinBox.** The router list and the routers you connect to share one window. Several routers
can stay connected at the same time, and you switch between them in one click. Pages open as tabs, or as
floating windows that you can move, snap and tile.

**Every settings page.** The sidebar holds the router's own menu: Status, Network, Services, System. Quick
search (Ctrl+K) finds pages by title or by field name ("MTU", "APN", "Listen port").
- **Lists**: firewall rules, port forwards and the like. Enable, disable, copy or delete several entries at
  once, and export or import them as JSON to move them to another router.
- **Changes**: only the fields you changed are sent, and errors from the router appear next to the field they
  belong to.

**Monitoring.**
- **Overview** and **Interfaces**: live traffic rates and graphs.
- **Mobile**: signal quality and history.
- **Clients**: DHCP, ARP and a network scan merged into one list, with Wake on LAN.
- **SMS**: inbox, reply, send.
- **Data usage**: per modem and SIM.
- **Events log**: groups, search and follow mode.

**Tools.**
- **Diagnostics**: ping, traceroute and DNS lookup run *on the router*, plus a speed test.
- **SSH terminal**: built into the app (xterm emulator, colours, `top` / `vi` work).
- **Backup & Firmware**: one-click backups, optionally encrypted, and restore. Firmware updates from
  Teltonika's server or from a file, with progress.
- **Snapshots**: save the whole configuration, compare it with the router later, restore selected changes.
- **Packages**: install, update and remove RutOS packages.

**Fleet.**
- **Status table**: every saved router in one table with state, model, firmware, available updates, uptime,
  load, memory and signal.
- **Organisation**: groups, and an inventory export (serial, MAC, IMEI, ICCID) to CSV.
- **Alerts**: router offline, weak signal, restarted, new firmware; shown as tray notifications.
- **Bulk actions**: firmware update, reboot and snapshot on many routers at once.
- **Daily jobs**: scheduled backups and snapshots, with "configuration changed" detection.

**Careful with credentials.** Saved passwords are encrypted for the current user: DPAPI on Windows, the
desktop keyring (Secret Service) on Linux. Connections to routers never go through a system proxy.

## Download

Packages are attached to [Releases](../../releases):

| File | For |
|---|---|
| `TeltoBox-<version>-win64.exe` | Windows 10 / 11, a single file like `winbox.exe`, nothing to install |
| `TeltoBox-<version>-win64.zip` | Windows, portable folder |
| `TeltoBox-<version>-x86_64.AppImage` | any Linux from about 2022 on (glibc 2.34+): Ubuntu 22.04+, Debian 12+, Fedora, Arch, openSUSE, Mint; `chmod +x` and run |
| `teltobox-<version>-1.x86_64.rpm` | Fedora (`sudo dnf install ./teltobox-*.rpm`) |
| `teltobox-<version>-x86_64.tar.gz` | Fedora-like systems with Qt 6 installed |

The router needs RutOS 7.x (it has the JSON API). The first time TeltoBox meets a new model or firmware it
downloads that API specification (about 3.5 MB) from Teltonika's developer site, so the PC needs internet once.
After that the specification comes from a local cache.

## Quick start

```sh
teltobox                                   # router list
teltobox 192.168.1.1 admin <password>      # connect straight away, like winbox.exe
teltobox --open mobile,interfaces 192.168.1.1 admin <password>
teltobox --theme light                     # system (default) | dark | light
```

No router at hand? `rutos-mock` is a fake RutOS API that serves every path of a real specification, with a
live signal, traffic, SMS, firmware updates and restarts. It comes in the Windows zip and is built with the
sources on Linux.

```sh
rutos-mock --port 8080
teltobox --http 127.0.0.1:8080 admin admin01
```

## Build from source

```powershell
# Windows: Qt 6.10 (MSVC 2022) + Visual Studio + Ninja
cd qt
./build.ps1              # build/Release/teltobox.exe
./build.ps1 -Package     # portable zip in dist/
./build.ps1 -Static      # single exe (needs a static Qt, see tools/build-static-qt.ps1)
```

```sh
# Fedora
sudo dnf install gcc-c++ cmake ninja-build qt6-qtbase-devel qt6-qtsvg-devel qt6-qthttpserver-devel \
                 libsecret-devel openssh-clients rpm-build
cd qt
./build.sh --test        # build and run all tests
./build.sh --package     # .rpm and .tar.gz in dist/
./build.sh --appimage    # universal AppImage in dist/ (needs Docker: built on AlmaLinux 9 with the official Qt)
```

The details are in [qt/README.md](qt/README.md): every feature, where settings live, diagnostics, tests and the
source layout.

## Repository

| Folder | What |
|---|---|
| [`qt/`](qt/) | TeltoBox, the Qt 6 / C++ app, its tests and `rutos-mock` |
| [`rut260-sdk/`](rut260-sdk/) | SDK for writing your own RutOS packages for RUT260 / RUT2M: docs, build wrapper over Teltonika's GPL tree, sample packages, including Starlink telemetry with a WebUI page (docs in Russian) |
| [`tauri/`](tauri/) | planned second implementation (Rust + web UI), not started |
| [`docs/`](docs/) | screenshots and the README banner |

## Status

TeltoBox is a personal project and is under active development.
- **How it is tested**: an automated suite runs against `rutos-mock`. A real RUT260 (RutOS 7.24) has been checked
  read-only with `teltobox-probe`.
- **Known gap**: the hand-made pages (Overview, Mobile, Interfaces and a few others) use endpoints taken from
  Teltonika's API documentation, and not every model has been tried on real hardware.

Issues with your model and firmware version are welcome. `qt/tools/run-probe.ps1` produces a read-only report of a
router, with serial numbers, IMEI, phone numbers and addresses masked, which makes such issues much easier to
fix.

## License

[MIT](LICENSE). TeltoBox uses Qt 6 under the LGPL v3. The Windows zip and the Linux packages link Qt
dynamically, so its DLLs or shared libraries can be replaced. The single-file Windows exe links Qt statically;
the object files needed to relink it against another Qt are available on request.

## Disclaimer

TeltoBox is an independent project. It is not affiliated with, endorsed by or supported by Teltonika Networks or
MikroTik. Teltonika, RutOS, MikroTik and WinBox are trademarks of their respective owners. Firmware upgrades,
restores and bulk actions change real devices, so try them on one router first.
