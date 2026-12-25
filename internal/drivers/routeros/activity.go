package routeros

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/api"
	"nettoolbox/internal/model"
)

var (
	_ driver.ClientLister   = (*session)(nil)
	_ driver.ClientScanner  = (*session)(nil)
	_ driver.Waker          = (*session)(nil)
	_ driver.NeighborLister = (*session)(nil)
	_ driver.LogReader      = (*session)(nil)
)

// missing: the router has no such menu (a package that is not installed, an older version). Only the
// message tells: RouterOS 7 sends its refusals without a category, whatever they are about.
func missing(err error) bool {
	var te *api.Error
	return errors.As(err, &te) && strings.Contains(te.Message, "no such command")
}

// optional runs a print that some routers do not have; for those it is just empty.
func (s *session) optional(ctx context.Context, cmd string, args ...string) ([]map[string]string, error) {
	items, err := s.run(ctx, cmd, args...)
	if err != nil && missing(err) {
		return nil, nil
	}
	return items, err
}

// --- clients ---

type scanState struct {
	mu      sync.Mutex
	running bool
	found   map[string]map[string]string // by address
	at      time.Time
}

const scanCounts = 15 * time.Minute // how long a finished scan says something about who is there

func (s *session) Clients(ctx context.Context) ([]model.Client, error) {
	var (
		wg                       sync.WaitGroup
		leases, arp, wifi, wlan  []map[string]string
		lerr, aerr, wferr, wlerr error
	)
	wg.Add(4)
	go func() { defer wg.Done(); leases, lerr = s.optional(ctx, "/ip/dhcp-server/lease/print") }()
	go func() { defer wg.Done(); arp, aerr = s.run(ctx, "/ip/arp/print") }()
	// Wi-Fi clients: the "wifi" package of RouterOS 7, or the older "wireless" one.
	go func() { defer wg.Done(); wifi, wferr = s.optional(ctx, "/interface/wifi/registration-table/print") }()
	go func() { defer wg.Done(); wlan, wlerr = s.optional(ctx, "/interface/wireless/registration-table/print") }()
	wg.Wait()
	// A failed read must not look like an empty network.
	if err := errors.Join(lerr, aerr); err != nil {
		return nil, err
	}
	_ = errors.Join(wferr, wlerr) // nice to have

	s.scan.mu.Lock()
	var scan []map[string]string
	if time.Since(s.scan.at) < scanCounts {
		for _, v := range s.scan.found {
			scan = append(scan, v)
		}
	}
	s.scan.mu.Unlock()
	return mergeClients(leases, arp, append(wifi, wlan...), scan), nil
}

var notHex = regexp.MustCompile(`[^0-9a-f]`)

func normMAC(mac string) string {
	h := notHex.ReplaceAllString(strings.ToLower(mac), "")
	if len(h) != 12 || h == "000000000000" {
		return ""
	}
	return h[0:2] + ":" + h[2:4] + ":" + h[4:6] + ":" + h[6:8] + ":" + h[8:10] + ":" + h[10:12]
}

// signal of a registration: "-58" (wifi), "-58@HT40" or "-58dBm" (wireless).
var signalRe = regexp.MustCompile(`^-?\d+(\.\d+)?`)

func mergeClients(leases, arp, radios, scan []map[string]string) []model.Client {
	var out []*model.Client
	byMAC, byIP := map[string]*model.Client{}, map[string]*model.Client{}
	find := func(mac, ip, source string) *model.Client {
		c := byMAC[mac]
		if mac == "" {
			c = nil
		}
		if c == nil && ip != "" {
			c = byIP[ip]
			if c != nil && mac != "" && c.MAC != "" && c.MAC != mac {
				c = nil // another device took the address
			}
		}
		if c == nil {
			c = &model.Client{State: model.ClientUnknown}
			out = append(out, c)
		}
		if c.MAC == "" {
			c.MAC = mac
		}
		if c.IP == "" {
			c.IP = ip
		}
		if c.MAC != "" {
			byMAC[c.MAC] = c
		}
		if c.IP != "" {
			byIP[c.IP] = c
		}
		if !slices.Contains(c.Sources, source) {
			c.Sources = append(c.Sources, source)
		}
		return c
	}
	first := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}

	for _, e := range leases {
		if yes(e["disabled"]) || e["status"] == "offered" {
			continue
		}
		ip := firstNonEmpty(e["active-address"], e["address"])
		mac := normMAC(firstNonEmpty(e["active-mac-address"], e["mac-address"]))
		if ip == "" && mac == "" {
			continue
		}
		c := find(mac, ip, "dhcp")
		// A comment is the name an admin gave the lease: it wins over what the client calls itself.
		first(&c.Name, firstNonEmpty(e["comment"], e["host-name"], e["active-host-name"]))
		if left := e["expires-after"]; left != "" && left != "never" {
			sec := Seconds(left)
			c.LeaseSec = &sec
		}
	}
	for _, e := range arp {
		ip, mac := e["address"], normMAC(e["mac-address"])
		st := e["status"] // RouterOS 7: reachable, stale, delay, probe, failed, incomplete, permanent
		if ip == "" || yes(e["invalid"]) || st == "incomplete" || (mac == "" && st != "failed") {
			continue
		}
		c := find(mac, ip, "arp")
		first(&c.Interface, e["interface"])
		switch {
		case st == "reachable" || st == "permanent" || st == "delay" || st == "probe":
			c.State = model.ClientOnline
		case st == "" && yes(e["complete"]): // RouterOS 6 says only that the entry is complete
			if c.State != model.ClientOnline {
				c.State = model.ClientIdle
			}
		case c.State == model.ClientOnline:
		case st == "stale":
			c.State = model.ClientIdle
		case st == "failed" && c.State != model.ClientIdle:
			c.State = model.ClientOffline
		}
	}
	for _, e := range radios {
		mac := normMAC(e["mac-address"])
		if mac == "" {
			continue
		}
		c := find(mac, e["last-ip"], "wifi")
		c.State = model.ClientOnline // associated now
		c.Interface = firstNonEmpty(e["interface"], c.Interface)
		if m := signalRe.FindString(firstNonEmpty(e["signal"], e["signal-strength"])); m != "" {
			if v, ok := number(m); ok {
				c.Signal = &v
			}
		}
		first(&c.Name, e["comment"])
	}
	for _, e := range scan {
		c := find(normMAC(e["mac-address"]), e["address"], "scan")
		if c.State != model.ClientOffline { // the ARP table is newer than the scan
			c.State = model.ClientOnline
		}
		first(&c.Name, firstNonEmpty(e["dns"], e["netbios"], e["snmp"]))
		first(&c.Interface, e["interface"])
	}

	list := make([]model.Client, len(out))
	for i, c := range out {
		list[i] = *c
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, aerr := netip.ParseAddr(list[i].IP)
		b, berr := netip.ParseAddr(list[j].IP)
		if aerr != nil || berr != nil {
			return aerr == nil && berr != nil // without an address last
		}
		return a.Less(b)
	})
	return list
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// lanInterfaces: where a scan may look. Only interfaces with a private address: a scan of the provider's
// network would be rude at best.
func (s *session) lanInterfaces(ctx context.Context) ([]string, error) {
	addrs, err := s.run(ctx, "/ip/address/print", "=.proplist=address,interface,disabled")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a["address"])
		if err != nil || yes(a["disabled"]) || !p.Addr().IsPrivate() || p.Bits() < 16 || slices.Contains(out, a["interface"]) {
			continue
		}
		out = append(out, a["interface"])
	}
	return out, nil
}

// ScanStart runs /tool/ip-scan on every LAN interface for a while, in the background: it goes on when the
// page that started it is closed.
func (s *session) ScanStart(ctx context.Context) error {
	ifs, err := s.lanInterfaces(ctx)
	if err != nil {
		return err
	}
	if len(ifs) == 0 {
		return &config.WriteError{Message: "The device has no LAN with a private address to scan"}
	}
	s.scan.mu.Lock()
	if s.scan.running {
		s.scan.mu.Unlock()
		return nil
	}
	s.scan.running = true
	s.scan.found = map[string]map[string]string{}
	s.scan.mu.Unlock()

	c, err := s.connection(ctx)
	if err != nil {
		s.scan.mu.Lock()
		s.scan.running = false
		s.scan.mu.Unlock()
		return err
	}
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), scanFor+5*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, ifc := range ifs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c.Stream(bg, func(it map[string]string) bool {
					if a := it["address"]; a != "" {
						if it["interface"] == "" {
							it["interface"] = ifc
						}
						s.scan.mu.Lock()
						s.scan.found[a] = it
						s.scan.mu.Unlock()
					}
					return true
				}, "/tool/ip-scan", "=interface="+ifc, fmt.Sprintf("=duration=%ds", int(scanFor.Seconds())))
			}()
		}
		wg.Wait()
		s.scan.mu.Lock()
		s.scan.running, s.scan.at = false, time.Now()
		s.scan.mu.Unlock()
	}()
	return nil
}

var scanFor = 20 * time.Second

func (s *session) ScanStatus(context.Context) (driver.ScanStatus, error) {
	s.scan.mu.Lock()
	defer s.scan.mu.Unlock()
	return driver.ScanStatus{Running: s.scan.running, Found: len(s.scan.found)}, nil
}

// Wake sends the magic packet out of the interface the computer was last seen on, or out of every one.
func (s *session) Wake(ctx context.Context, mac, _ string) error {
	m := normMAC(mac)
	if m == "" {
		return &config.WriteError{Message: "Not a MAC address"}
	}
	args := []string{"=mac=" + strings.ToUpper(m)}
	if arp, err := s.run(ctx, "/ip/arp/print", "?mac-address="+strings.ToUpper(m), "=.proplist=interface"); err == nil && len(arp) > 0 && arp[0]["interface"] != "" {
		args = append(args, "=interface="+arp[0]["interface"])
	}
	_, err := s.run(ctx, "/tool/wol", args...)
	return writeError(err)
}

// writeError turns a refusal of the router into a message for the person who asked.
func writeError(err error) error {
	var te *api.Error
	if errors.As(err, &te) {
		return &config.WriteError{Message: capital(te.Message)}
	}
	return err
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// --- neighbours ---

func (s *session) Neighbors(ctx context.Context) ([]model.Neighbor, error) {
	items, err := s.run(ctx, "/ip/neighbor/print")
	if err != nil {
		return nil, err
	}
	return parseNeighbors(items), nil
}

func parseNeighbors(items []map[string]string) []model.Neighbor {
	out := make([]model.Neighbor, 0, len(items))
	for _, e := range items {
		n := model.Neighbor{
			// RouterOS writes "ether2,bridge" when it hears the neighbour on a bridge port.
			Interface:   e["interface"],
			RemotePort:  e["interface-name"],
			Address:     firstNonEmpty(e["address4"], e["address"]),
			Address6:    e["address6"],
			MAC:         strings.ToUpper(normMAC(e["mac-address"])),
			Identity:    e["identity"],
			Platform:    e["platform"],
			Board:       e["board"],
			Version:     e["version"],
			Description: e["system-description"],
			Caps:        firstNonEmpty(e["system-caps-enabled"], e["system-caps"]),
		}
		if strings.Contains(n.Address, ":") && n.Address6 == "" { // an IPv6 neighbour without IPv4
			n.Address6, n.Address = n.Address, ""
		}
		if up := e["uptime"]; up != "" {
			sec := Seconds(up)
			n.UptimeSec = &sec
		}
		for _, p := range strings.Split(e["discovered-by"], ",") {
			if p = strings.TrimSpace(p); p != "" {
				n.Protocols = append(n.Protocols, p)
			}
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Interface != out[j].Interface {
			return out[i].Interface < out[j].Interface
		}
		return out[i].Identity < out[j].Identity
	})
	return out
}

// --- log ---

// Topics a log line can be filed under; a line has several ("dhcp,info").
var logGroups = []string{"system", "account", "interface", "dhcp", "wireless", "firewall", "ppp", "script", "critical"}

func (s *session) LogGroups() []string { return logGroups }

func (s *session) Log(ctx context.Context, q driver.LogQuery) ([]model.LogEntry, error) {
	if q.Group != "" && !slices.Contains(logGroups, q.Group) {
		return nil, &config.WriteError{Message: "No such log"}
	}
	// The router keeps the log in memory (1000 lines by default) and filters by exact values only, so it
	// is read whole and searched here.
	items, err := s.run(ctx, "/log/print", "=.proplist=.id,time,topics,message")
	if err != nil {
		return nil, err
	}
	return parseLog(items, q), nil
}

var levelWords = map[string]bool{"info": true, "warning": true, "error": true, "critical": true, "debug": true, "raw": true, "packet": true}

func parseLog(items []map[string]string, q driver.LogQuery) []model.LogEntry {
	search := strings.ToLower(strings.TrimSpace(q.Search))
	out := []model.LogEntry{}
	for i := len(items) - 1; i >= 0; i-- { // newest first
		e := items[i]
		topics := strings.Split(e["topics"], ",")
		if q.Group != "" && !slices.Contains(topics, q.Group) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(e["message"]+" "+e["topics"]), search) {
			continue
		}
		var kind []string
		level := "info"
		for _, t := range topics {
			switch {
			case t == "error" || t == "critical":
				level = "error"
			case t == "warning" && level == "info":
				level = "warning"
			case !levelWords[t] && t != "":
				kind = append(kind, t)
			}
		}
		le := model.LogEntry{ID: e[".id"], Time: e["time"], Text: e["message"], Level: level}
		if len(kind) > 0 {
			le.Group = kind[0]
			le.Sender = strings.Join(kind[1:], ", ")
		}
		out = append(out, le)
		if q.Limit > 0 && len(out) >= q.Limit {
			break
		}
	}
	return out
}
