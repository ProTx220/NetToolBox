# TeltoBox: Qt 6 / C++

WinBox-style client for Teltonika RutOS routers, built with Qt Widgets.

## Build (Windows, MSVC)

```powershell
./build.ps1                 # Release -> build/Release/teltobox.exe
./build.ps1 -Config Debug
./build.ps1 -NoDeploy       # skip windeployqt in the build folder (by default the Qt DLLs go next to the exes,
                            # so they start even when another app's Qt is earlier on PATH)
./build.ps1 -Package        # portable folder + zip in dist/ (Qt DLLs and MSVC runtime included)
```

Defaults: Qt `D:/Qt/6.10.3/msvc2022_64`, VS `D:/Microsoft Visual Studio/18/Community`.
Override with `-QtDir` / `-VsDir`. The version comes from `project(... VERSION x.y.z)` in `CMakeLists.txt`.

The packaged zip runs on a clean Windows PC: unzip anywhere and start `teltobox.exe`.

### One exe, like winbox.exe

```powershell
./tools/build-static-qt.ps1   # once per Qt version: static Qt 6.10.3 (qtbase + qtsvg) in D:/Qt/6.10.3-static
./build.ps1 -Static           # dist/TeltoBox-<ver>-win64.exe: one file, no DLLs or plugin folders next to it
```

The static Qt uses the static MSVC runtime and Windows' own TLS (Schannel), so the exe needs nothing installed.
Sources: `qtbase-` and `qtsvg-everywhere-src-6.10.3.tar.xz` from download.qt.io (unpacked into `D:/Qt/static-src`).
`teltobox.exe --diag out.txt` writes what the exe carries (styles, image formats, TLS backends, ssh, password store).
Qt is LGPL: a statically linked exe given to *other people* must come with a way to relink it against another Qt
(e.g. the object files); for your own use there is nothing to do.

## Build (Linux, Fedora)

Checked on Fedora 44 (Qt 6.11, GCC 16), in WSL as well:

```bash
sudo dnf install gcc-c++ cmake ninja-build qt6-qtbase-devel qt6-qtsvg-devel qt6-qthttpserver-devel                  libsecret-devel openssh-clients rpm-build
./build.sh              # Release -> build-linux/teltobox
./build.sh --debug      # Debug   -> build-linux-debug/
./build.sh --test       # + all tests (starts rutos-mock for the end-to-end ones)
./build.sh --package    # dist/teltobox-<ver>-1.x86_64.rpm and dist/teltobox-<ver>-x86_64.tar.gz
sudo dnf install ./dist/teltobox-*.rpm   # /usr/bin/teltobox, menu entry and icon; pulls in Qt, libsecret, ssh
```

**AppImage for other distributions**: `./build.sh --appimage` builds `dist/TeltoBox-<ver>-x86_64.AppImage` in
Docker (`packaging/appimage/`): AlmaLinux 9 (glibc 2.34, so it runs on distributions from about 2022 on), the
official Qt 6.10 from download.qt.io via aqtinstall, gcc-toolset-13 and linuxdeploy. It carries Qt with the X11 and
Wayland plugins, libsecret and a matching OpenSSL pair; the host provides glibc, libGL / EGL, fontconfig, X11 / Wayland
client libraries and `ssh`. The Docker daemon has to be running (in WSL without systemd: `setsid -f dockerd`).

`qt6-qthttpserver-devel` is only needed for `rutos-mock`, `rpm-build` only for the RPM. Without `libsecret-devel`
the app builds, but saved passwords are then only base64-encoded (CMake warns about it).

Where things are on Linux: settings in `~/.config/TeltoBox`, the address book (`devices.json`) and the spec cache
in `~/.local/share/TeltoBox/TeltoBox`.

**Saved router passwords**: Windows encrypts them for the current user (DPAPI) inside `devices.json`. On Linux they
go to the desktop keyring through the Secret Service API (GNOME Keyring, KWallet: "TeltoBox: <router>" entries),
and `devices.json` only says `secret:<id>`. Removing a router or unticking "Remember password" removes the keyring
entry. With no keyring running (a bare server / WSL) the password falls back to base64 in `devices.json`. Old
base64 entries move into the keyring the next time the address book is saved.

## Run

```powershell
teltobox.exe                                   # router list
teltobox.exe 192.168.1.1 admin <password>      # connect directly (like winbox.exe)
teltobox.exe --http --open mobile,interfaces 127.0.0.1:8080 admin admin01
teltobox.exe --theme light                     # system (default) | dark | light
```

## Features

- **One window, like WinBox**: the router list (connect panel, Saved / Discovered / Fleet) and connected
  routers share the same window. Connecting replaces the list with the router; *Routers* in the sidebar
  (Ctrl+Shift+R) goes back to the list and keeps the session open, *Disconnect* logs out and returns to the
  list. Several routers can stay connected: the list shows them under *Connected*, one click switches back,
  and connecting to an already open router just switches to it. The window title follows the router on
  screen; the window grows to fit a router session the first time.
- **Launcher**: saved routers as cards with a live online/offline dot and latency (TCP check every 15 s),
  network discovery with Teltonika MAC detection.
- **Overview**: uptime, CPU, memory, mobile signal, device facts, interfaces, all raw properties.
- **Interfaces**: RX/TX rates (bit/s) computed from the byte counters, plus a live traffic graph of the
  selected interface (follows the first busy interface until you pick one).
- **Mobile**: RSRP / SINR / RSRQ / RSSI with quality, signal history, modem details.
- **Link health**: when the router stops answering, a banner appears and the window keeps retrying
  every 5 s; on recovery it logs in again by itself. A 30 s heartbeat keeps the session warm.
- **Router menu in the sidebar (WinBox 4 style)**: under *Configure*, Status / Network / Services /
  System open flyout menus (groups alphabetically, cascading submenus); every page opens as its own
  tab or floating window ("Firewall · Port Forwards"). ~184 pages on a RUTX11. The search box at the
  top of the sidebar (Ctrl+K) finds pages by title, menu path or field name. Every page is generated
  from Teltonika's OpenAPI specification for the router's model and firmware:
  - collections (`…/config`): list + form editor, Add / Save / Delete, only changed fields are sent;
    WinBox-style list tools: Enable ✓ / Disable ✗ / Copy / Remove on several selected entries at once
    (Ctrl/Shift-click, one bulk request when the API allows it), right-click menu, Ins / Del / Ctrl+S /
    Ctrl+D / F5, and Export / Import of entries as JSON (e.g. copy port forwards to another router);
  - zone and interface fields offer the router's own firewall zones / interfaces as choices;
  - single settings (`…/global`, `…/config/general`): form + Save;
  - status endpoints: live tables;
  - actions (`…/actions/…`): cards with generated parameter forms, file uploads (multipart) and
    file downloads (backups, troubleshoot packs) with a save dialog.
  - nested sections (`/modbus/client/tcp/{id}/requests/config`, BGP peers, OPC UA nodes, ...): a picker
    lists the parent entries (`x-web.parameter_endpoint`), the section below works on the chosen one.
  Forms follow the spec's `x-web` hints: labels, help texts, switches, selects with readable names,
  multi-selects, password fields, groups, and `depends` rules that show / hide fields. Model-dependent
  option lists (modems, SIM slots, events: `x-schemas`) show only what this hardware has. Validation
  errors from the router are shown on the field they belong to. Switching entries with unsaved edits
  asks first. The search box finds pages by title **and by field name** ("MTU", "APN", "Listen port").
- **Packages**: RutOS Package Manager: installed / available / updates, install, update, remove,
  refresh from Teltonika's server, install from a file.
- **SMS** (Monitor): inbox of the router's modems (`/api/messages`): unread in bold, reading pane, Reply
  (double-click), New message (Ctrl+N) with modem choice and a live counter (GSM-7 160 / 153, Unicode 70 / 67
  characters per SMS), delete one or several (Del), SIM storage use. The sidebar shows the unread count, and a
  desktop notification pops up for new messages even when the SMS page is closed (checked every 30 s).
- **Data Usage** (Monitor): mobile data per hour / day / month (`/api/data_usage`) for all modems, one modem or
  one SIM, as stacked received / sent bars (hover for values), totals, and a table with CSV export.
- **Tray icon**: notifications when a router goes offline / comes back and for new SMS (not shown for the window
  you are looking at); right-click for open windows, *Notifications* on / off, Quit.
- **Log** (Monitor): the router's events log (`/api/events_log`) with All / System / Events / Connections /
  Network groups, search on the router, a level filter (warnings + errors, errors only), how many of the newest
  entries to load, and *Follow* (reload every 5 s, new entries highlighted, your place in the list is kept).
  Right-click an entry to show only its sender.
- **Ping / Traceroute** (Tools): ping, traceroute and NS lookup run *on the router*
  (`/api/diagnostics/actions/*`). Ping shows sent / received / loss / RTT and a reply-time graph, and can
  repeat every N seconds until Stop. Recent hosts are remembered. Right-click a row with an IP address in a
  table (DHCP leases, ...) for "Ping" / "Traceroute"; `--open ping:8.8.8.8` works from the command line.
- **Backup & Firmware** (Tools):
  - *Backup*: download a configuration backup in one click (optionally encrypted with a password), named
    `<model>_<router>_<date>.tar.gz`; restore from a file (upload, confirm, apply; the router restarts and
    comes up at the backup's LAN address); save / remove the router's *user's default configuration*.
  - *Firmware*: installed version, kernel and build date; check Teltonika's server (latest and stable
    version, size) and let the router download the update with a progress bar (Cancel works); or upload a
    `.bin` image with an upload progress bar. Either way the router checks the image first and the result is
    shown (valid, for this hardware, signed, newer); *Keep settings* is offered when the image allows it;
    *Upgrade* asks before flashing. `--open firmware` / `--open backup` open the page on that tab.
  - After a reboot, an upgrade or a restored backup the window knows the restart is expected: the banner
    says "restarting" instead of raising an offline alarm, it checks every 5 s, logs in again, refreshes the
    firmware version and notifies when the router is back.
- **Fleet** (launcher, third tab): one row per saved router with its live state, polled with the saved
  credentials (four at a time, every 60 s while the tab is open, *Refresh* for now): online + latency, model,
  firmware, update available on Teltonika's server (checked every 30 min), uptime, load, RAM, mobile signal
  (RSRP and quality) and operator / network type. Rows that don't answer say why (offline, login failed, no saved
  password). Double-click connects; right-click: Connect, Open firmware page, Back up…, Check again, copy / CSV.
  The search box filters it; columns can be hidden like in any table.
  **Groups**: a *Group* column and a group filter; right-click *Set group…* (several routers at once, existing groups
  offered) and *Select group "X"* (then any bulk action runs on that group). **Inventory**: serial number, MAC, IMEI
  and SIM ICCID are collected too (hidden columns, show them from the header menu); *Export…* writes a CSV of all
  routers (name, address, group, model, serial, MAC, firmware, firmware on the server, IMEI, ICCID, operator, uptime,
  state) with a UTF-8 BOM, so Excel shows Cyrillic names right.
  **Alerts** (button in the Fleet tab): rules over the polled states, each reported once when it starts and once when
  it is over: not answering for longer than N minutes / back online, mobile signal (RSRP) below a limit (3 dB of
  hysteresis), CPU load and memory above limits (off by default), router restarted (uptime started again), new firmware
  on Teltonika's server. Events go to the Events list (the button shows how many are new) and to desktop notifications
  (click opens the list); routers with a problem going on get an amber dot. With *Watch the routers in the background*
  (on by default) the fleet is polled every minute while TeltoBox runs, not only while the Fleet tab is open.
  **Bulk actions**: select routers (Ctrl/Shift-click), right-click: *Update firmware…* (each router downloads its newest
  firmware from Teltonika's server, it is checked, flashed keeping settings, and TeltoBox waits until the router answers
  with the new version; up-to-date routers are skipped), *Take snapshot* (configuration snapshots into each router's
  Snapshots folder), *Reboot…*. Two routers at a time, a status line per router, Cancel skips the ones not started.
  Reboot and firmware ask first.
  **Schedule** (Alerts → Schedule): daily backups of every saved router at a set time into `<folder>/<router>/`
  (default `Documents/TeltoBox backups`, the newest N kept per router), and daily configuration snapshots (the newest
  N kept). When a router's new snapshot differs from the one before, a "configuration changed" event says how many
  changes on how many pages (open Snapshots to see them). Results of each run are events too (failed routers listed).
  Jobs run while TeltoBox is running; a job missed while the PC was off runs when TeltoBox starts later that day.
  *Back up all now* / *Snapshot all now* run them right away.
- **Clients** (Monitor, replaces *DHCP Leases*): every device on the router's networks in one list, merged by MAC
  from DHCP leases (name, lease left), the ARP table (answering / not seen recently / not answering, shown as a
  coloured dot) and the router's topology scan (*Scan network*: finds devices without DHCP, adds the vendor).
  Double-click pings the device from the router; right-click: Ping, Traceroute, **Wake on LAN**, copy / CSV.
  Filter box, sortable by address, reloads every 15 s.
- **Speed Test** (Tools): the router measures its own internet speed (`/api/speedtest`): pick a server from the
  router's list (nearest marked) or let it choose, live download / upload tiles and graph, WAN / ISP / public IP,
  and the results of this session (copy / CSV). It uses the router's WAN, so on mobile it costs data.
- **Snapshots** (Tools): *Take snapshot* reads every settings page of the router (the pages its API spec lists for
  this model; read-only) and keeps it as JSON in `%APPDATA%/TeltoBox/TeltoBox/snapshots/<router>`. *Compare with router
  now* shows what changed since a snapshot; *Compare selected* compares two snapshots (also imported ones, e.g. from
  another router). Changes are grouped by page, then by entry (list entries are matched by their id, so reordering is
  not a change): added / removed entries, and changed fields with before / after. Passwords and keys only show that
  they changed. Double-click a page to open it. *Save current state* keeps the read made for a comparison; More: import,
  export, show folder, delete.
  **Restore**: after *Compare with router now*, tick changes (a page or an entry ticks everything restorable in it) and
  *Restore checked…*: changed fields get their snapshot value back (one PUT per entry), entries that were removed are
  added again (POST), entries added since are deleted (DELETE). It asks first, then compares again and shows what is
  still different. Not restored, with the reason in the tooltip: passwords / keys, read-only fields, values inside
  lists, whole pages that appeared or went away (packages). With an imported snapshot of another router this copies
  settings between routers.
- **Back up all routers** (launcher, *Saved* tab → *Back up…*, or right-click a router): tick routers, pick a
  folder (`Documents/TeltoBox backups` by default), optional encryption; backups are taken two at a time and
  each row shows its result. Routers without a saved password are skipped.
- **Tables everywhere**: right-click the header to hide / show columns (remembered per page), drag headers
  to reorder; right-click a row for Copy value / Copy rows / Export as CSV; Ctrl+C copies the selected rows.
- **Terminal** (Tools): an SSH session to the router *inside the app*. The system's OpenSSH client runs in a
  pseudo terminal (Windows: ConPTY, built into Windows 10 1809+ with `ssh.exe`; Linux: `forkpty` with
  `openssh-client`), drawn by TeltoBox's own VT100 / xterm emulator: 16 / 256 / 24-bit colours, full-screen
  programs (`top`, `vi`, `nano`, `htop`, `less`), 5000 lines of history (Shift+PgUp/PgDn, wheel), mouse selection
  (double-click = word), Ctrl+Shift+C / Ctrl+Shift+V (Shift+Insert, middle click), bracketed paste, Ctrl+wheel to
  zoom, window title from the shell. `user@host:port` can be changed in the bar (the port is remembered per router);
  *Type saved password* answers the first password prompt with the router's saved password; after the session ends,
  Enter connects again and the old output stays in the history. A new router key is accepted the first time
  (`StrictHostKeyChecking=accept-new`); a *changed* key is refused by ssh. The button on the right opens the system's
  own terminal instead.
- **API Explorer**, reboot.
- Pages open as tabs; "Floating windows" in the sidebar (Ctrl+Shift+F) switches to WinBox-style windows:
  drag the title to move (snaps to the area edges and to other windows), drag any edge to resize,
  double-click the title to maximize, right-click the empty area for Tile / Cascade / Close all / Back to tabs.
  The mode, window sizes and positions are remembered (`%APPDATA%/TeltoBox/TeltoBox.ini`).
- **Workspace per router**: the pages that were open (and their floating positions) are reopened the
  next time you connect to the same router. `--open` on the command line overrides it.

### Where the settings pages come from

`SpecProvider` reads Teltonika's index `https://developers.teltonika-networks.com/docs/available-docs.json`
(family → device → firmware → spec file), picks the spec for the router's model and firmware
(exact version, else the newest one not newer than the router), downloads it once (~3.5 MB) and caches it in
`%APPDATA%/TeltoBox/TeltoBox/specs`. This needs internet on the PC the first time; afterwards the cache
is used. A spec file can also be loaded by hand from the Router settings page. Deep links work from the
command line: `--open "settings:Network/Firewall/Port Forwards"` (`#Actions` selects a tab).

Connections to routers never use a system proxy (they are on the local network; WPAD lookups could
stall logins for tens of seconds).

## Diagnostics

```powershell
$env:TELTOBOX_LOG = "$env:TEMP\teltobox.log"           # write Qt log output to a file
$env:QT_LOGGING_RULES = "teltobox.api.debug=true"      # trace every API request / reply
```

If the app crashes, the stack trace is written to `%TEMP%\teltobox-crash.txt`
(symbol names need the PDB, i.e. a Debug build).

## Tests

```powershell
$env:QT_QPA_PLATFORM = "offscreen"; build/Debug/teltobox-tests.exe -o results.txt,txt
```

| Test | Covers |
|---|---|
| `teltobox-tests` | floating window frame: move, edge snapping, resize, minimum size, maximize |
| `teltobox-spec-tests` | spec download / cache, firmware matching, menu tree, collections, nested sections, model-dependent options, field order and labels, actions, uploads |
| `teltobox-secrets-tests` | saved passwords: DPAPI / Secret Service round trip, nothing readable in `devices.json`, keyring entry removed with the router, base64 fallback without a keyring |
| `teltobox-terminal-tests` | VT emulator (text, wrap, erase, insert / delete, colours, scroll region, history, resize, alternate screen, status reports, title, UTF-8 split, line drawing), key mapping, a program in the pseudo terminal, the saved-password prompt, a real `ssh` to a closed port |
| `teltobox-window-tests` | one-window flow against `rutos-mock`: a connected router opens inside the main window (no second window, title follows it), *Routers* keeps the session and *Connected* goes back to it, reconnecting reuses the session, *Disconnect* returns to the list |
| `teltobox-settings-tests` | form change tracking, `depends` visibility, error mapping, search by field name; end-to-end rule edit, nested section, bulk enable / disable / copy / remove, zone suggestions and router validation against `rutos-mock` (skipped when the mock is not running); ping output parsing, log levels, CSV / copy / column chooser; ping, traceroute and the events log (groups, search, levels) against the mock; SMS part counting, data usage parsing; SMS read / send / delete and data usage against the mock; backup file names, firmware check / FOTA progress parsing, Fleet answer parsing, speed test phases and server choice; Fleet (online / wrong password / no password / offline, cells, filter) and a speed test (done + unreachable server) against the mock; merging of DHCP / ARP / scan entries; Clients against the mock (ARP-only device, scan, filter, Wake on LAN good / bad MAC, double-click ping); backup download (plain + encrypted), user's default, batch backup (good / wrong password / no password), restore and firmware upgrade (server download, rejected and good image, restart, new version) against the mock |

README screenshots (`docs/screenshots/` in the repository root) come from a test with its own profile and demo
routers on `rutos-mock`, so no real address book shows up:

```powershell
$env:QT_QPA_PLATFORM = "windows"; $env:TELTOBOX_README_SHOTS = "..\docs\screenshots"
build/Release/teltobox-window-tests.exe readmeScreenshots
```

## Check a real router (read-only)

```powershell
./tools/run-probe.ps1 192.168.1.1 admin -Out probe-result   # asks for the password; add -Https if needed
```

`teltobox-probe` logs in, reads every endpoint the pages use (and runs them through TeltoBox's own parsers), reads
every settings page of the router's menu from its API spec, and saves page screenshots made with the router's data.
It changes nothing: GET requests only, plus a ping of the router itself. The report (`report.txt`, `responses/`,
`pages/`) masks IMEI / IMSI / ICCID, serial numbers, phone numbers, SMS text, MAC and IP addresses.

Checked on a RUT260 (RutOS 7.24.3): its `static.model` is the board name "Teltonika RUT2M" while the spec lists models
by product name, so the product name comes from `static.device_name` ("RUT260"); without that only 59 of 385 menu
pages showed. Pages of optional packages that aren't installed (about half of them on a stock RUT260) answer
"not implemented" (122 / 404 / 501): the page then says so and offers the Packages page. 7.24 also lists packages with `type` / `type_str` / `tlt_name` instead of `installed` / `installed_version`.

## Develop without a router

`rutos-mock.exe` is a fake RutOS API (login `admin` / `admin01`, live random-walk signal and traffic).
It also loads the newest cached spec (or `--spec <file>`) and answers every path in it: collections are
kept in memory (GET / POST / PUT / DELETE), single settings can be changed, status endpoints return the
spec's examples, actions succeed and downloads return a file. Port fields reject non-numbers with a 422
error so field validation can be tried. The package manager is stateful. Ping / traceroute / nslookup return
BusyBox-like output (`10.255.x.x` never answers), and the events log grows by a random entry every 7 s.
The SMS inbox has a few messages (a new one arrives every 90 s; sending checks the number), and data usage
returns stable numbers per interval / modem / SIM. Backups can be downloaded (gzip, or 7z when encrypted),
uploaded (non-archives are refused) and applied; firmware is `RUTX_R_00.07.20` with `00.07.21` "on the
server" (download takes ~4 s); an uploaded image is valid unless it starts with `BAD`, and its version is read
from the file (`RUTX_R_00.07.xx` in the first bytes). The ARP table adds a printer without a DHCP lease, the topology scan (~3 s) also finds a NAS, and Wake on LAN
checks the MAC. The speed test offers three servers and takes ~7 s (≈49 Mbit/s down, ≈15 up); a URL with "unreachable"
is refused. Reboot, firmware upgrade and backup restore make the mock
**restart**: it stops answering for 8 s (`RUTOS_MOCK_RESTART_SECS`, 0 = off) and forgets all sessions.

```powershell
build/Debug/rutos-mock.exe --port 8080
build/Debug/teltobox.exe --http 127.0.0.1:8080 admin admin01
```

`/api/ddns/...` answers "code 122: not implemented" in the mock, like a router without the DDNS package: the
DDNS settings page shows "Not installed on this router" with a button to the Packages page.
`/api/wireless/...` is intentionally missing in the mock, to show how a
"code 122: Endpoint not implemented" answer looks in the UI.

## Look and brand

- Mark: "Port T", a rounded tile with an Ethernet-port T cut out of it. Sources in `branding/`
  (`teltobox-mark.svg`, a simpler `teltobox-mark-small.svg` for 16 to 32 px, black and white versions).
  Brand colour `#1FA2B3`. In code: `Icons::brandMark()`; the app, tray and exe icons are built from it.
- Theme: graphite neutrals (`#141415` window, `#0f0f10` sidebar on dark; `#fafafa` / `#f4f4f5` on light),
  one teal accent (`#3cc0cf` dark, `#0e7d8b` light) kept for focus, selection in tables, progress and
  "update available". The primary button is off-white with dark text on dark, ink on light.
- Selected navigation rows and checked tools are one surface step up, not coloured.
- Labels in sentence case, weights 400 to 600, tabular figures app-wide (Qt 6.7+).
- Status dots are drawn as small panel LEDs.
- `packaging/windows/teltobox.ico` comes from `teltobox --export-icon <dir>` packed into one .ico.

## Layout

| Path | What |
|---|---|
| `src/api/RutosClient` | async RutOS API client: bearer token, auto re-login, self-signed TLS, no proxy |
| `src/api/Endpoints.h` | endpoint paths used by the hand-made pages (Overview, Mobile, ...) |
| `src/api/ApiSpec` | OpenAPI parser: menu tree (`x-web.menu`), endpoint kinds, `$ref`/`allOf` resolution, fields in spec order |
| `src/api/SpecProvider` | picks, downloads, caches and parses the spec for a model + firmware |
| `src/ui/SpecForm` | form generated from schema fields (input types, enums, depends, errors, change tracking) |
| `src/ui/ConfigPage` | one WebUI page: collection editor, single editor, status tables, actions panel |
| `src/ui/DeviceWindow` (router menu) | spec menu → sidebar flyouts, quick search, one window per page |
| `src/ui/SettingsBrowser` | alternative all-in-one tree view of the menu (not in the sidebar any more) |
| `src/ui/PackagesView` | Package Manager page |
| `src/core/DeviceStore` | address book (`devices.json`); passwords through `SecretBox` |
| `src/core/SecretBox` | saved passwords: DPAPI (Windows), Secret Service via libsecret (Linux), base64 fallback |
| `packaging/linux/` | `.desktop` entry and icon for the RPM / tar.gz |
| `packaging/windows/` | exe icon (`teltobox.ico`) and version info resource |
| `tools/build-static-qt.ps1` | builds the static Qt for the single exe |
| `tools/probe/`, `tools/run-probe.ps1` | read-only check of a real router (report + page screenshots) |
| `src/core/Format` | value formatting: bytes, bit rates, durations, readable column names |
| `src/core/CrashHandler` | stack trace on crash (stderr + `%TEMP%\teltobox-crash.txt`) |
| `src/net/NeighborScanner` | subnet probe + ARP table, Teltonika MAC OUI detection |
| `src/net/ReachabilityProbe` | periodic TCP reachability / latency of saved routers |
| `src/ui/Theme`, `Icons`, `Widgets` | design tokens + style sheet, SVG icon set and brand mark, cards / metric tiles, LED status dot |
| `branding/` | TeltoBox mark (SVG masters, renders, concept sheet) |
| `src/ui/LauncherWindow` | the main window: connect panel, Saved / Discovered / Fleet lists, connected router sessions as pages |
| `src/ui/DeviceWindow` | sidebar, tabs / floating windows, link-health banner, API log, terminal, reboot |
| `src/ui/FloatingFrame` | frame of a floating window: title bar, shadow, move / snap / resize |
| `src/ui/DashboardView` | Overview page |
| `src/ui/InterfacesView` | interfaces table with rates + traffic graph |
| `src/ui/JsonTableView` | generic live table for any endpoint (adapts to the JSON shape, derives rates) |
| `src/ui/MobileView` | modem signal tiles + graph |
| `src/ui/SignalGraph` | live line graph (fixed ranges or auto-scale) |
| `src/ui/ApiExplorer` | send any request, see highlighted JSON / table |
| `src/ui/MessagesView` | SMS inbox, reading pane, compose dialog |
| `src/ui/UsageView` | mobile data usage: bar chart + table |
| `src/ui/Tray` | tray icon and desktop notifications |
| `src/ui/LogView` | router events log with groups, search, levels, follow |
| `src/ui/ToolsView` | ping / traceroute / nslookup on the router |
| `src/api/Backup` | backup download helper, file naming, batch runner for several routers |
| `src/ui/MaintenanceView` | Backup & Firmware page |
| `src/ui/BatchBackupDialog` | launcher: back up several saved routers |
| `src/api/Fleet` | polls all saved routers (state, firmware, update, uptime, load, RAM, signal) |
| `src/ui/FleetView` | launcher Fleet tab, alerts dialog |
| `src/api/FleetAlerts` | alert rules over the fleet's states (start / end events) |
| `src/ui/BulkJob`, `BulkDialog` | reboot / firmware update / snapshot of several routers |
| `src/ui/FleetScheduler` | daily backups / snapshots, retention, configuration-change detection |
| `src/ui/SpeedTestView` | speed test run by the router |
| `src/api/ConfigSnapshot` | reads all settings pages into a snapshot, file format, differences |
| `src/ui/SnapshotsView` | Snapshots page |
| `src/ui/ClientsView` | LAN devices from DHCP + ARP + topology scan, Wake on LAN |
| `src/ui/TableTools` | copy rows, CSV export, column chooser shared by all tables |
| `src/term/TerminalEmulator` | VT100 / xterm screen model (parser, cells, history, alternate screen) |
| `src/term/TerminalWidget` | draws the emulator, keyboard / mouse / clipboard |
| `src/term/PtyProcess` | program in a pseudo terminal: ConPTY (Windows), forkpty (Linux / macOS) |
| `src/ui/SshView` | Terminal page: connection bar + terminal running `ssh` |
| `mock/` | fake RutOS API server |
| `tests/` | QtTest UI tests |

## Endpoint status

The hand-made pages use endpoints checked against the official spec for RutOS 7.20 (API v1.12):
`/system/device/status` (`static.model`, `static.fw_version`, `mnfinfo.*`), `/system/device/usage/status`
(`uptime_seconds`, `load.min1/5/15`, `memory.ram_*` in MB), `/modems/status`, `/interfaces/status`
(`ipaddrs`, `rx_bytes`, `tx_bytes`), `/wireless/interfaces/status`, `/dhcp/leases/ipv4/status`,
`/gps/position/status`, `/system/actions/reboot`. Older firmware may differ; the Router settings pages
always follow the spec of the router's own firmware.
