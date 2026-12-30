package rostest

import (
	"fmt"
	"sort"
	"strconv"

	"nettoolbox/internal/drivers/routeros/api"
)

// The pretend router's files, its export and backup, and RouterOS updates. With V6 it has no
// /file/read, as before RouterOS 7.13, and "contents" stops at 4 KB.

type mfile struct {
	id, name, typ string
	data          []byte
	saved         *saved // of a backup
}

type fsState struct {
	files   map[string]*mfile // by name
	next    int
	checked bool // check-for-updates has run
	ready   bool // RouterOS 7: the update is downloaded, and no file shows it
}

// LatestVersion is the firmware the routers find on the update server.
var LatestVersion = "7.16.2"

const installedVersion = "7.16.1"

// Installed is the RouterOS version the pretend router runs: the latest after an update.
func (s *Server) Installed() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installed()
}

func (s *Server) installed() string {
	if s.updated {
		return LatestVersion
	}
	return installedVersion
}

// Files lists the names of the files on the pretend router.
func (s *Server) Files() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for n := range s.fs.files {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (s *Server) putFile(name, typ string, data []byte) {
	if s.fs.files == nil {
		s.fs.files = map[string]*mfile{}
	}
	if f := s.fs.files[name]; f != nil {
		f.data = data
		return
	}
	s.fs.next++
	s.fs.files[name] = &mfile{id: fmt.Sprintf("*%X", s.fs.next), name: name, typ: typ, data: data}
}

// export is what /export writes, with the router's identity in it so a change shows.
func (s *Server) export(secrets bool) string {
	stamp := "2026-12-08 09:00:00 by RouterOS " + s.installed()
	if s.V6 {
		stamp = "dec/08/2026 09:00:00 by RouterOS 6.49.15"
	}
	wg := "add listen-port=13231 mtu=1420 name=wg0"
	if secrets {
		wg += " private-key=\"uK8Cq9mT2xvR4bN6pH1sY3wZ5aE7dF0gJ2kL4mN6oP8=\""
	}
	return `# ` + stamp + `
# software id = AB12-CD34
#
# model = RB5009UG+S+
# serial number = HD4087A8J9K
/interface bridge
add admin-mac=48:A9:8A:10:00:02 auto-mac=no comment=defconf name=bridge
/interface wireguard
` + wg + `
/interface vlan
add interface=bridge name=vlan20 vlan-id=20
/ip address
add address=192.168.88.1/24 comment=defconf interface=bridge network=\
    192.168.88.0
add address=10.20.0.1/24 interface=vlan20 network=10.20.0.0
/ip dhcp-server network
add address=192.168.88.0/24 comment=defconf dns-server=192.168.88.1 gateway=\
    192.168.88.1
/ip firewall filter
add action=accept chain=input comment=\
    "defconf: accept established,related,untracked" connection-state=\
    established,related,untracked
add action=drop chain=input comment="defconf: drop invalid" connection-state=\
    invalid
add action=accept chain=input comment="defconf: accept ICMP" protocol=icmp
add action=drop chain=input comment="defconf: drop all not coming from LAN" \
    in-interface-list=!LAN
/system clock
set time-zone-name=Europe/Kyiv
/system identity
set name=` + s.Identity + `
`
}

// fileCommands answers what is about files, the export, the backup and updates.
func (s *Server) fileCommands(cmd string, args map[string]string) ([]map[string]string, *api.Error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch cmd {
	case "/export":
		_, hide := args["hide-sensitive"]
		if hide && !s.V6 {
			return nil, &api.Error{Category: 1, Message: "unknown parameter hide-sensitive"}, true
		}
		text := s.export(s.V6 && !hide)
		if args["file"] == "" {
			return nil, nil, true // through the API an export without a file gives nothing
		}
		s.putFile(args["file"]+".rsc", "script", []byte(text))
		return nil, nil, true
	case "/system/backup/save":
		name := args["name"]
		if name == "" {
			name = "MikroTik-20261208-0900"
		}
		// Every byte value, as a real backup has.
		data := []byte("\x88\xac\xa1\xb1" + args["password"])
		for i := range 70_000 {
			data = append(data, byte(i*7))
		}
		s.putFile(name+".backup", "backup", data)
		s.initStore()
		s.fs.files[name+".backup"].saved = &saved{args["password"], s.Identity, s.st.clone()}
		return nil, nil, true
	case "/file/print":
		var out []map[string]string
		for _, f := range s.fs.files {
			it := map[string]string{".id": f.id, "name": f.name, "type": f.typ, "size": strconv.Itoa(len(f.data))}
			if f.typ == "script" {
				c := f.data
				if s.V6 && len(c) > 4095 {
					c = c[:4095]
				}
				it["contents"] = string(c)
			}
			out = append(out, it)
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["name"] < out[j]["name"] })
		return out, nil, true
	case "/file/read":
		if s.V6 {
			return nil, &api.Error{Message: "no such command"}, true
		}
		f := s.fs.files[args["file"]]
		if f == nil {
			return nil, &api.Error{Category: 1, Message: "no such file"}, true
		}
		size, _ := strconv.Atoi(args["chunk-size"])
		off, _ := strconv.Atoi(args["offset"])
		if size < 1 || size > 32768 {
			return nil, &api.Error{Category: 1, Message: "chunk-size out of range 1..32768"}, true
		}
		if off > len(f.data) {
			return nil, &api.Error{Category: 1, Message: "offset beyond end of file"}, true
		}
		return []map[string]string{{"data": string(f.data[off:min(len(f.data), off+size)])}}, nil, true
	case "/file/remove":
		for n, f := range s.fs.files {
			if f.id == args[".id"] || n == args["numbers"] {
				delete(s.fs.files, n)
				return nil, nil, true
			}
		}
		return nil, &api.Error{Category: 1, Message: "no such item"}, true
	case "/system/package/update/print":
		u := map[string]string{"channel": "stable", "installed-version": s.installed()}
		switch {
		case s.downloaded():
			u["latest-version"], u["status"] = LatestVersion, "Downloaded, please reboot router to upgrade it"
		case s.fs.checked && !s.updated:
			u["latest-version"], u["status"] = LatestVersion, "New version is available"
		case s.fs.checked:
			u["latest-version"], u["status"] = LatestVersion, "System is already up to date"
		}
		return []map[string]string{u}, nil, true
	case "/system/package/update/check-for-updates":
		s.fs.checked = true
		return nil, nil, true
	case "/system/package/update/cancel":
		s.fs.ready = false
		return nil, nil, true
	}
	return nil, nil, false
}

func (s *Server) downloaded() bool {
	if s.fs.ready {
		return true
	}
	for _, f := range s.fs.files {
		if f.typ == "package" {
			return true
		}
	}
	return false
}

// download fills the files of the update bit by bit, as /system/package/update/download does.
func (s *Server) download(emit func(map[string]string), wait func() bool) (map[string]string, *api.Error) {
	s.mu.Lock()
	ready := s.fs.checked && !s.updated
	s.mu.Unlock()
	if !ready {
		return nil, &api.Error{Message: "no new version to download"}
	}
	for p := 0; p <= 100; p += 20 {
		emit(map[string]string{"status": fmt.Sprintf("Downloaded %d%% (%.1fMiB)", p, 13.4*float64(p)/100)})
		if p < 100 && !wait() {
			return nil, nil
		}
	}
	s.mu.Lock()
	if s.V6 {
		s.putFile("routeros-"+LatestVersion+"-arm64.npk", "package", make([]byte, 13_400_000))
		s.putFile("wifi-qcom-"+LatestVersion+"-arm64.npk", "package", make([]byte, 2_100_000))
	} else {
		s.fs.ready = true
	}
	s.mu.Unlock()
	emit(map[string]string{"status": "Downloaded, please reboot router to upgrade it"})
	return nil, nil
}

// install: what a restart does with downloaded packages. Called with s.mu held.
func (s *Server) install() {
	if !s.downloaded() {
		return
	}
	for n, f := range s.fs.files {
		if f.typ == "package" {
			delete(s.fs.files, n)
		}
	}
	s.updated, s.fs.ready = true, false
}
