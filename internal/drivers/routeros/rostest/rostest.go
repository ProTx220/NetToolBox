// Package rostest is a pretend MikroTik router that speaks the RouterOS API, for tests and for trying the
// driver without a router (cmd/routeros-mock). Its answers copy the shape of RouterOS 7 on an RB5009;
// with V6 set, booleans and health come as RouterOS 6 gives them.
package rostest

import (
	"bufio"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/drivers/routeros/api"
)

type Server struct {
	User, Password string
	V6             bool          // answer like RouterOS 6 ("yes"/"no", health as one item)
	RebootFor      time.Duration // how long a reboot keeps the router away; 0 = 15 s
	Uptime         time.Duration // how long it has been up when it starts serving
	Step           time.Duration // between ping replies, traceroute rounds and scan finds; 0 = 1 s

	Policy string // what scheduler entries may do; "" = Everything

	StallAfter int // the first connection stops answering after so many /console/inspect; 0 = never

	mu        sync.Mutex
	inspects  int
	started   time.Time
	downTill  time.Time
	conns     map[net.Conn]struct{}
	commands  []string
	Identity  string
	Woken     []string // MAC@interface of every Wake-on-LAN packet sent
	fs        fsState
	sched     []*entry
	nextEntry int
	updated   bool // the update is installed
	st        store
	pk        []*mpkg
	net       *Net // it is one of several
	nth       int
	extra     map[string]func(args map[string]string) ([]map[string]string, *api.Error)
}

// Asked lists every command the router was given, in order.
func (s *Server) Asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

// Rename sets the identity, as another session would.
func (s *Server) Rename(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Identity = name
}

// Name is the router's identity now.
func (s *Server) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Identity
}

// Handle adds or replaces a command, for tests of what the router does not know by default.
func (s *Server) Handle(cmd string, fn func(args map[string]string) ([]map[string]string, *api.Error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.extra == nil {
		s.extra = map[string]func(map[string]string) ([]map[string]string, *api.Error){}
	}
	s.extra[cmd] = fn
}

// Serve answers API connections on ln until it is closed.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.started.IsZero() {
		s.started = time.Now().Add(-s.Uptime)
	}
	if s.Identity == "" {
		s.Identity = "MikroTik"
	}
	if s.conns == nil {
		s.conns = map[net.Conn]struct{}{}
	}
	s.mu.Unlock()
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		s.mu.Lock()
		down := time.Now().Before(s.downTill) || s.refuses()
		if !down {
			s.conns[c] = struct{}{}
		}
		s.mu.Unlock()
		if down { // restarting, or closed: the port is there but nothing answers
			c.Close()
			continue
		}
		go s.handle(c)
	}
}

func (s *Server) handle(c net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		c.Close()
	}()
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	var wm sync.Mutex
	send := func(words ...string) {
		wm.Lock()
		defer wm.Unlock()
		api.WriteSentence(w, words)
	}
	logged := false
	streams := map[string]chan struct{}{} // tag -> stop
	stalled := false
	var sm sync.Mutex
	for {
		ws, err := api.ReadSentence(r)
		if err != nil {
			return
		}
		if len(ws) == 0 {
			continue
		}
		cmd := ws[0]
		args := map[string]string{}
		var query [][2]string
		tag := ""
		for _, w := range ws[1:] {
			switch {
			case strings.HasPrefix(w, ".tag="):
				tag = w[5:]
			case strings.HasPrefix(w, "=.proplist="):
				args[".proplist"] = w[len("=.proplist="):]
			case strings.HasPrefix(w, ".proplist="):
				args[".proplist"] = w[len(".proplist="):]
			case strings.HasPrefix(w, "="):
				k, v, _ := strings.Cut(w[1:], "=")
				args[k] = v
			case strings.HasPrefix(w, "?"):
				k, v, ok := strings.Cut(w[1:], "=")
				if !ok {
					v = exists
				}
				query = append(query, [2]string{k, v})
			}
		}
		tagged := func(words ...string) []string {
			if tag != "" {
				words = append(words, ".tag="+tag)
			}
			return words
		}
		s.mu.Lock()
		s.commands = append(s.commands, cmd)
		s.mu.Unlock()

		if cmd == "/login" {
			if args["name"] == s.User && args["password"] == s.Password {
				logged = true
				send(tagged("!done")...)
			} else {
				send(tagged("!trap", "=message=invalid user name or password (6)")...)
				send(tagged("!done")...)
			}
			continue
		}
		if !logged {
			send("!fatal", "not logged in")
			return
		}
		switch cmd {
		case "/quit":
			send("!fatal", "session terminated on request")
			return
		case "/cancel":
			sm.Lock()
			if stop := streams[args["tag"]]; stop != nil {
				close(stop)
				delete(streams, args["tag"])
			}
			sm.Unlock()
			send(tagged("!done")...)
			continue
		case "/system/reboot":
			send(tagged("!done")...)
			s.reboot()
			return
		case "/system/package/apply-changes":
			if s.V6 { // RouterOS 6 (and 7 before 7.18) applies them with a reboot
				send(tagged("!trap", "=category=0", "=message=no such command")...)
				send(tagged("!done")...)
				continue
			}
			send(tagged("!done")...)
			s.reboot()
			return
		case "/interface/monitor-traffic":
			// Goes on answering every second until cancelled, as the router does.
			stop := make(chan struct{})
			sm.Lock()
			streams[tag] = stop
			sm.Unlock()
			go func() {
				names := strings.Split(args["interface"], ",")
				t := time.NewTicker(time.Second)
				defer t.Stop()
				for {
					for _, n := range names {
						rx := 2_000_000 + int64(time.Now().UnixMilli()%997)*1000
						send(tagged("!re", "=name="+n, "=rx-bits-per-second="+strconv.FormatInt(rx, 10),
							"=tx-bits-per-second="+strconv.FormatInt(rx/4, 10))...)
					}
					select {
					case <-stop:
						send(tagged("!trap", "=category=2", "=message=interrupted")...)
						send(tagged("!done")...)
						return
					case <-t.C:
					}
				}
			}()
			continue
		}
		// Commands that take their time and answer bit by bit, cancellable like the rest.
		if run := s.slow(cmd, args); run != nil {
			stop := make(chan struct{})
			sm.Lock()
			streams[tag] = stop
			sm.Unlock()
			go func() {
				step := s.Step
				if step == 0 {
					step = time.Second
				}
				wait := func() bool {
					select {
					case <-stop:
						return false
					case <-time.After(step):
						return true
					}
				}
				done, trap := run(func(it map[string]string) { send(tagged(words(it)...)...) }, wait)
				select {
				case <-stop:
					send(tagged("!trap", "=category=2", "=message=interrupted")...)
					send(tagged("!done")...)
					return
				default:
				}
				if trap != nil {
					send(tagged("!trap", "=message="+trap.Message)...)
				}
				end := []string{"!done"}
				for k, v := range done {
					end = append(end, "="+k+"="+v)
				}
				send(tagged(end...)...)
			}()
			continue
		}
		if cmd == "/console/inspect" && s.StallAfter > 0 {
			s.mu.Lock()
			s.inspects++
			stalled = stalled || s.inspects == s.StallAfter
			s.mu.Unlock()
		}
		if stalled {
			continue
		}
		if s.V6 && cmd == "/system/identity/print" && args[".proplist"] == ".id" { // this kills the API of 6.49
			s.mu.Lock()
			for c := range s.conns {
				c.Close()
			}
			s.mu.Unlock()
			return
		}
		items, done, trap := s.reply(cmd, args)
		if trap != nil {
			if s.V6 {
				send(tagged("!trap", "=category="+strconv.Itoa(trap.Category), "=message="+trap.Message)...)
			} else { // RouterOS 7 does not say the category
				send(tagged("!trap", "=message="+trap.Message)...)
			}
			send(tagged("!done")...)
			continue
		}
		var props []string
		if p := args[".proplist"]; p != "" {
			props = strings.Split(p, ",")
		}
		n := 0
		for _, it := range items {
			if !matches(it, query) {
				continue
			}
			n++
			words := []string{"!re"}
			keys := props
			if keys == nil {
				for k := range it {
					keys = append(keys, k)
				}
				sort.Strings(keys)
			}
			for _, k := range keys {
				if v, ok := it[k]; ok {
					words = append(words, "="+k+"="+v)
				}
			}
			send(tagged(words...)...)
		}
		if n == 0 && strings.HasSuffix(cmd, "/print") && !s.V6 {
			send(tagged("!empty")...)
		}
		end := []string{"!done"}
		for k, v := range done {
			end = append(end, "="+k+"="+v)
		}
		send(tagged(end...)...)
	}
}

// reply: the settings menus first, as they keep what is added and set; then everything else.
func (s *Server) reply(cmd string, args map[string]string) ([]map[string]string, map[string]string, *api.Error) {
	s.mu.Lock()
	fn := s.extra[cmd]
	s.mu.Unlock()
	if fn == nil {
		if cmd == "/console/inspect" {
			items, trap := s.inspect(args)
			return items, nil, trap
		}
		if items, done, trap, ok := s.menuCommand(cmd, args); ok {
			return items, done, trap
		}
		if items, done, trap, ok := s.schedulerCommand(cmd, args); ok {
			return items, done, trap
		}
		if items, trap, ok := s.packageCommands(cmd, args); ok {
			return items, nil, trap
		}
	}
	items, trap := s.answer(cmd, args)
	return items, nil, trap
}

// words of a "!re" with the attributes in a fixed order.
func words(it map[string]string) []string {
	keys := make([]string, 0, len(it))
	for k := range it {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []string{"!re"}
	for _, k := range keys {
		out = append(out, "="+k+"="+it[k])
	}
	return out
}

const exists = "(exists)" // a query word with no value

// matches: every "?name=value" holds (the router's default is AND); "?name" means the property exists.
func matches(it map[string]string, q [][2]string) bool {
	for _, kv := range q {
		v, ok := it[kv[0]]
		if kv[1] == exists {
			if !ok {
				return false
			}
		} else if v != kv[1] {
			return false
		}
	}
	return true
}

func (s *Server) reboot() {
	d := s.RebootFor
	if d == 0 {
		d = 15 * time.Second
	}
	s.mu.Lock()
	s.downTill = time.Now().Add(d)
	s.started = s.downTill
	s.install()
	s.initPackages()
	s.applyPackages()
	s.drop()
	if s.net != nil {
		for _, o := range s.net.fed(s) {
			o.mu.Lock()
			o.downTill = s.downTill.Add(d / 2) // it starts once it has power again
			o.started = o.downTill
			o.drop()
		}
	}
}

// drop closes the connections, and s.mu with them.
func (s *Server) drop() {
	conns := s.conns
	s.conns = map[net.Conn]struct{}{}
	s.mu.Unlock()
	for c := range conns {
		c.Close()
	}
}

func (s *Server) bool(b bool) string {
	switch {
	case s.V6 && b:
		return "yes"
	case s.V6:
		return "no"
	case b:
		return "true"
	}
	return "false"
}

// Duration the way RouterOS writes it: 1w2d3h4m5s.
func Duration(d time.Duration) string {
	sec := int64(d / time.Second)
	if sec <= 0 {
		return "0s"
	}
	var b strings.Builder
	for _, u := range []struct {
		n int64
		s string
	}{{604800, "w"}, {86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"}} {
		if sec >= u.n {
			fmt.Fprintf(&b, "%d%s", sec/u.n, u.s)
			sec %= u.n
		}
	}
	return b.String()
}

type iface struct {
	name, typ, mac, comment string
	running, disabled       bool
	rate                    int64 // bytes per second received; sent is a third of it
}

var ifaces = []iface{
	{"ether1", "ether", "48:A9:8A:10:00:01", "WAN", true, false, 1_250_000},
	{"ether2", "ether", "48:A9:8A:10:00:02", "", true, false, 400_000},
	{"ether3", "ether", "48:A9:8A:10:00:03", "", true, false, 20_000},
	{"ether4", "ether", "48:A9:8A:10:00:04", "", false, false, 0},
	{"ether5", "ether", "48:A9:8A:10:00:05", "", false, true, 0},
	{"sfp-sfpplus1", "ether", "48:A9:8A:10:00:09", "uplink", false, false, 0},
	{"bridge", "bridge", "48:A9:8A:10:00:02", "", true, false, 410_000},
	{"vlan20", "vlan", "48:A9:8A:10:00:02", "cameras", true, false, 90_000},
	{"wg0", "wg", "", "office", true, false, 3_000},
}

func (s *Server) answer(cmd string, args map[string]string) ([]map[string]string, *api.Error) {
	s.mu.Lock()
	fn := s.extra[cmd]
	up := time.Since(s.started)
	ident := s.Identity
	installed := s.installed()
	s.mu.Unlock()
	if fn != nil {
		return fn(args)
	}
	if items, trap, ok := s.fileCommands(cmd, args); ok {
		return items, trap
	}
	if s.net != nil {
		if items, ok := s.net.about(s, cmd); ok {
			return items, nil
		}
	}
	secs := up.Seconds()
	switch cmd {
	case "/system/identity/print":
		return []map[string]string{{"name": ident}}, nil
	case "/system/identity/set":
		s.mu.Lock()
		s.Identity = args["name"]
		s.mu.Unlock()
		return nil, nil
	case "/system/resource/print":
		load := 3 + int(secs)%9
		free := 862_420_992 - int64(secs)%4096*1024
		return []map[string]string{{
			"uptime": Duration(up), "version": installed + " (stable)", "build-time": "2024-10-10 14:03:32",
			"factory-software": "7.0.4", "free-memory": strconv.FormatInt(free, 10), "total-memory": "1073741824",
			"cpu": "ARM64", "cpu-count": "4", "cpu-frequency": "1400", "cpu-load": strconv.Itoa(load),
			"free-hdd-space": "862339072", "total-hdd-space": "1073741824", "architecture-name": "arm64",
			"board-name": "RB5009UG+S+", "platform": "MikroTik", "bad-blocks": "0",
		}}, nil
	case "/system/routerboard/print":
		return []map[string]string{{
			"routerboard": s.bool(true), "board-name": "RB5009UG+S+", "model": "RB5009UG+S+",
			"serial-number": "HD4087A8J9K", "firmware-type": "70x0", "factory-firmware": "7.4beta4",
			"current-firmware": "7.15.3", "upgrade-firmware": "7.16.1",
		}}, nil
	case "/system/health/print":
		temp := strconv.Itoa(44 + int(secs)%5)
		if s.V6 {
			return []map[string]string{{"voltage": "24.1", "temperature": temp}}, nil
		}
		return []map[string]string{
			{".id": "*D", "name": "voltage", "value": "24.1", "type": "V"},
			{".id": "*E", "name": "cpu-temperature", "value": temp, "type": "C"},
		}, nil
	case "/interface/print":
		out := make([]map[string]string, 0, len(ifaces))
		for i, f := range ifaces {
			m := map[string]string{
				".id": fmt.Sprintf("*%X", i+1), "name": f.name, "type": f.typ, "mtu": "1500", "actual-mtu": "1500",
				"running": s.bool(f.running && !f.disabled), "disabled": s.bool(f.disabled),
				"rx-byte":    strconv.FormatInt(9_000_000_000*int64(i%3)+int64(float64(f.rate)*secs), 10),
				"tx-byte":    strconv.FormatInt(3_000_000_000*int64(i%3)+int64(float64(f.rate/3)*secs), 10),
				"link-downs": "0",
			}
			if f.mac != "" {
				m["mac-address"] = macAt(f.mac, s.nth)
			}
			if f.typ == "ether" {
				m["default-name"] = f.name
			}
			if f.comment != "" {
				m["comment"] = f.comment
			}
			out = append(out, m)
		}
		return out, nil
	}
	if items, ok := s.tables(cmd, up); ok {
		return items, nil
	}
	if cmd == "/tool/wol" {
		if args["mac"] == "" {
			return nil, &api.Error{Category: 1, Message: "missing value(s) of argument(s) mac"}
		}
		s.mu.Lock()
		s.Woken = append(s.Woken, args["mac"]+"@"+args["interface"])
		s.mu.Unlock()
		return nil, nil
	}
	return nil, &api.Error{Message: "no such command prefix"}
}

// tables the pretend router lists: who is on its networks, who is next to it, what it logged.
func (s *Server) tables(cmd string, up time.Duration) ([]map[string]string, bool) {
	b := s.bool
	switch cmd {
	case "/ip/dhcp-server/lease/print":
		return []map[string]string{
			{".id": "*1", "address": "192.168.88.10", "mac-address": "3C:22:FB:10:AA:01", "host-name": "macbook",
				"server": "defconf", "status": "bound", "expires-after": "8m12s", "dynamic": b(true), "disabled": b(false)},
			{".id": "*2", "address": "192.168.88.11", "mac-address": "F0:18:98:11:BB:02", "host-name": "iphone",
				"server": "defconf", "status": "bound", "expires-after": "4m3s", "dynamic": b(true), "disabled": b(false)},
			{".id": "*3", "address": "192.168.88.50", "mac-address": "00:0C:29:50:CC:03", "comment": "printer",
				"server": "defconf", "status": "waiting", "dynamic": b(false), "disabled": b(false)},
			{".id": "*4", "address": "10.20.0.17", "mac-address": "BC:AD:28:17:DD:04", "host-name": "cam-gate",
				"server": "cameras", "status": "bound", "expires-after": "1h2m", "dynamic": b(true), "disabled": b(false)},
		}, true
	case "/ip/arp/print":
		st := func(v string) string {
			if s.V6 {
				return ""
			}
			return v
		}
		out := []map[string]string{
			{".id": "*1", "address": "192.168.88.10", "mac-address": "3C:22:FB:10:AA:01", "interface": "bridge", "status": st("reachable"), "complete": b(true), "dynamic": b(true)},
			{".id": "*2", "address": "192.168.88.11", "mac-address": "F0:18:98:11:BB:02", "interface": "bridge", "status": st("stale"), "complete": b(true), "dynamic": b(true)},
			{".id": "*3", "address": "10.20.0.17", "mac-address": "BC:AD:28:17:DD:04", "interface": "vlan20", "status": st("reachable"), "complete": b(true), "dynamic": b(true)},
			{".id": "*4", "address": "203.0.113.1", "mac-address": "00:00:5E:00:01:01", "interface": "ether1", "status": st("reachable"), "complete": b(true), "dynamic": b(true)},
			{".id": "*5", "address": "192.168.88.77", "interface": "bridge", "status": st("failed"), "complete": b(false), "dynamic": b(true)},
		}
		return out, true
	case "/interface/wifi/registration-table/print":
		if s.V6 {
			return nil, false
		}
		return []map[string]string{
			{".id": "*1", "interface": "wifi1", "ssid": "office", "mac-address": "F0:18:98:11:BB:02", "signal": "-61", "uptime": "2h3m"},
			{".id": "*2", "interface": "wifi2", "ssid": "office", "mac-address": "7C:2E:BD:22:EE:05", "signal": "-48", "uptime": "15m"},
		}, true
	case "/interface/wireless/registration-table/print":
		if !s.V6 {
			return nil, false
		}
		return []map[string]string{
			{".id": "*1", "interface": "wlan1", "mac-address": "F0:18:98:11:BB:02", "signal-strength": "-61@HT20-7", "last-ip": "192.168.88.11"},
		}, true
	case "/ip/route/print":
		return []map[string]string{{".id": "*1", "dst-address": "0.0.0.0/0", "gateway": "203.0.113.1", "distance": "1", "active": s.bool(true)}}, true
	case "/ip/neighbor/print":
		if s.net != nil {
			return s.net.neighbors(s.nth), true
		}
		n := []map[string]string{
			{".id": "*1", "interface": "ether2,bridge", "address": "192.168.88.2", "mac-address": "48:A9:8A:20:00:01",
				"identity": "sw-floor2", "platform": "MikroTik", "version": "7.15.3 (stable)", "board": "CRS326-24G-2S+",
				"uptime": "21d4h", "interface-name": "ether24", "system-caps": "bridge,router", "system-caps-enabled": "bridge",
				"discovered-by": "mndp,lldp"},
			{".id": "*2", "interface": "ether3,bridge", "address": "192.168.88.3", "mac-address": "00:1E:42:30:00:02",
				"identity": "rut-backup", "platform": "Teltonika", "board": "RUTX11", "system-description": "Teltonika RUTX11 RUTX_R_00.07.20",
				"interface-name": "lan1", "discovered-by": "lldp"},
			{".id": "*3", "interface": "sfp-sfpplus1", "address": "10.255.0.1", "mac-address": "70:6D:15:40:00:03",
				"identity": "core-sw.example", "platform": "Cisco IOS", "version": "15.2(7)E8", "board": "WS-C2960X-48TS-L",
				"interface-name": "TenGigabitEthernet1/0/1", "system-caps": "bridge,router", "discovered-by": "cdp"},
		}
		if s.V6 {
			for _, it := range n {
				delete(it, "discovered-by")
			}
		}
		return n, true
	case "/log/print":
		t := func(ago time.Duration) string { return time.Now().Add(-ago).Format("2006-01-02 15:04:05") }
		return []map[string]string{
			{".id": "*1", "time": t(up), "topics": "system,info", "message": "router rebooted"},
			{".id": "*2", "time": t(up - 5*time.Second), "topics": "interface,info", "message": "ether1 link up (speed 1G, full duplex)"},
			{".id": "*3", "time": t(40 * time.Minute), "topics": "dhcp,info", "message": "defconf assigned 192.168.88.10 for 3C:22:FB:10:AA:01 macbook"},
			{".id": "*4", "time": t(30 * time.Minute), "topics": "system,error,critical", "message": "login failure for user admin from 198.51.100.7 via ssh"},
			{".id": "*5", "time": t(20 * time.Minute), "topics": "wireless,info", "message": "F0:18:98:11:BB:02@wifi1: connected, signal strength -61"},
			{".id": "*6", "time": t(10 * time.Minute), "topics": "interface,warning", "message": "sfp-sfpplus1 link down"},
			{".id": "*7", "time": t(2 * time.Minute), "topics": "system,info,account", "message": "user admin logged in from 192.168.88.10 via api"},
		}, true
	}
	return nil, false
}

// --- what takes its time ---

type slowFn func(emit func(map[string]string), wait func() bool) (done map[string]string, trap *api.Error)

// names the pretend resolver knows.
var names = map[string]string{"example.com": "93.184.215.14", "mikrotik.com": "159.148.147.251", "dns.google": "8.8.8.8"}

func lookup(host string) (string, bool) {
	if ip, ok := names[host]; ok {
		return ip, true
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return host, true
	}
	return "", false
}

func (s *Server) slow(cmd string, args map[string]string) slowFn {
	switch cmd {
	case "/ping":
		return func(emit func(map[string]string), wait func() bool) (map[string]string, *api.Error) {
			ip, ok := lookup(args["address"])
			if !ok && s.V6 {
				return nil, &api.Error{Message: "invalid value for argument address:\n    invalid value of mac-address, mac address required\n" +
					"    invalid value for argument ipv6-address\n    while resolving ip-address: could not resolve hostname"}
			}
			if !ok {
				return nil, &api.Error{Message: "could not resolve hostname"}
			}
			count, _ := strconv.Atoi(args["count"])
			if count <= 0 {
				count = 4
			}
			sent, recv := 0, 0
			for i := range count {
				sent++
				it := map[string]string{"seq": strconv.Itoa(i), "host": ip, "sent": strconv.Itoa(sent)}
				// 10.0.0.99 never answers; others lose the third packet now and then.
				if ip == "10.0.0.99" || (i == 2 && time.Now().Second()%3 == 0) {
					it["status"] = "timeout"
				} else {
					recv++
					it["size"], it["ttl"] = "56", "57"
					it["time"] = fmt.Sprintf("%dms%dus", 11+i, 100+i*37)
				}
				it["received"] = strconv.Itoa(recv)
				it["packet-loss"] = strconv.Itoa((sent - recv) * 100 / sent)
				if recv > 0 {
					it["min-rtt"], it["avg-rtt"], it["max-rtt"] = "11ms100us", "12ms600us", "15ms248us"
				}
				emit(it)
				if i < count-1 && !wait() {
					return nil, nil
				}
			}
			return nil, nil
		}
	case "/tool/traceroute":
		return func(emit func(map[string]string), wait func() bool) (map[string]string, *api.Error) {
			ip, ok := lookup(args["address"])
			if !ok {
				return nil, &api.Error{Message: "could not resolve hostname"}
			}
			hops := []string{"192.168.88.254", "100.64.0.1", "", "203.0.113.1", ip}
			count, _ := strconv.Atoi(args["count"])
			if count <= 0 {
				count = 3
			}
			for round := 1; round <= count; round++ {
				for i, h := range hops {
					it := map[string]string{".section": strconv.Itoa(round - 1), "address": h, "sent": strconv.Itoa(round)}
					if !s.V6 { // plain numbers, and in the first table a hop still waits for its answer
						ms := fmt.Sprintf("%d.%d", 1+i*4, round)
						switch {
						case h == "":
							it["loss"], it["last"], it["status"] = "100", "timeout", ""
						case i == 3 && round == 1:
							it["address"], it["loss"], it["last"], it["status"] = "", "0", "0", ""
						default:
							it["loss"], it["last"], it["avg"], it["best"], it["worst"] = "0", ms, ms, ms, ms
						}
					} else if h == "" {
						it["loss"], it["last"], it["status"] = "100%", "timeout", ""
					} else {
						ms := fmt.Sprintf("%d.%d", 1+i*4, round)
						it["loss"], it["last"], it["avg"], it["best"], it["worst"] = "0%", ms+"ms", ms+"ms", ms+"ms", ms+"ms"
					}
					emit(it)
				}
				if round < count && !wait() {
					return nil, nil
				}
			}
			return nil, nil
		}
	case "/tool/ip-scan":
		return func(emit func(map[string]string), wait func() bool) (map[string]string, *api.Error) {
			if args["interface"] == "" {
				return nil, &api.Error{Message: "interface or address-range required"}
			}
			found := []map[string]string{
				{"address": "192.168.88.20", "mac-address": "B8:27:EB:00:00:20", "dns": "pi.lan", "time": "1ms"},
				{"address": "192.168.88.30", "mac-address": "00:11:32:00:00:30", "netbios": "NAS", "time": "2ms"},
				{"address": "192.168.88.40", "mac-address": "AC:DE:48:00:00:40", "time": "1ms"},
			}
			if args["interface"] != "bridge" { // the devices are on 192.168.88.0/24, behind the bridge
				found = nil
			}
			for _, f := range found {
				f["interface"] = args["interface"]
				emit(f)
				if !wait() {
					return nil, nil
				}
			}
			return nil, nil
		}
	case "/system/package/update/download":
		return s.download
	case "/execute":
		return func(func(map[string]string), func() bool) (map[string]string, *api.Error) {
			script := args["script"]
			if _, ok := args["as-string"]; !ok || s.V6 {
				return nil, &api.Error{Message: "unknown parameter as-string"}
			}
			host := ""
			if i := strings.Index(script, `:resolve "`); i >= 0 {
				host, _, _ = strings.Cut(script[i+len(`:resolve "`):], `"`)
			}
			ip, ok := lookup(host)
			if !ok {
				return map[string]string{"ret": "failure: dns name does not exist (:resolve; line 1)"}, nil
			}
			return map[string]string{"ret": ip}, nil
		}
	}
	return nil
}
