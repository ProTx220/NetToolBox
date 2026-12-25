package routeros

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"nettoolbox/internal/drivers/routeros/api"
	"nettoolbox/internal/model"
)

func (s *session) Facts(ctx context.Context) (model.Facts, error) {
	var (
		wg                         sync.WaitGroup
		res, rb, id, mac           map[string]string
		health, routes             []map[string]string
		resErr, rbErr, idErr, hErr error
	)
	wg.Add(5)
	go func() { defer wg.Done(); res, resErr = s.one(ctx, "/system/resource/print") }()
	go func() { defer wg.Done(); rb, rbErr = s.one(ctx, "/system/routerboard/print") }() // CHR has none
	go func() { defer wg.Done(); id, idErr = s.one(ctx, "/system/identity/print") }()
	go func() { defer wg.Done(); health, hErr = s.run(ctx, "/system/health/print") }()
	go func() {
		defer wg.Done()
		routes, _ = s.run(ctx, "/ip/route/print", "?dst-address=0.0.0.0/0", "=.proplist=gateway,active,disabled,distance")
	}()
	wg.Wait()
	if resErr != nil {
		return model.Facts{}, resErr
	}
	if rbErr != nil {
		rb = nil
	}
	if idErr != nil {
		id = nil
	}
	if hErr != nil {
		health = nil
	}
	// The first Ethernet port's address is the one printed on the box.
	if items, err := s.run(ctx, "/interface/print", "?type=ether", "=.proplist=name,default-name,mac-address"); err == nil {
		mac = firstEther(items)
	}
	f := parseFacts(res, rb, id, mac, health)
	f.Gateway = gatewayOf(routes)
	return f, nil
}

func (s *session) Health(ctx context.Context) (model.Health, error) {
	var (
		wg     sync.WaitGroup
		res    map[string]string
		health []map[string]string
		err    error
	)
	wg.Add(2)
	go func() { defer wg.Done(); res, err = s.one(ctx, "/system/resource/print") }()
	go func() { defer wg.Done(); health, _ = s.run(ctx, "/system/health/print") }() // missing on CHR and some boards
	wg.Wait()
	if err != nil {
		return model.Health{}, err
	}
	return parseHealth(res, health), nil
}

func (s *session) Interfaces(ctx context.Context) ([]model.Interface, error) {
	var (
		wg               sync.WaitGroup
		list, addrs, poe []map[string]string
		err, addrErr     error
	)
	wg.Add(3)
	go func() { defer wg.Done(); poe = s.poeStatus(ctx) }()
	go func() {
		defer wg.Done()
		list, err = s.run(ctx, "/interface/print",
			"=.proplist=.id,name,default-name,type,running,disabled,rx-byte,tx-byte,comment,mac-address")
	}()
	go func() {
		defer wg.Done()
		addrs, addrErr = s.run(ctx, "/ip/address/print", "=.proplist=address,interface,disabled")
	}()
	wg.Wait()
	if err != nil {
		return nil, err
	}
	if addrErr != nil {
		addrs = nil
	}
	out := parseInterfaces(list, addrs)
	for i := range out {
		for _, p := range poe {
			if p["name"] == out[i].ID {
				on := p["poe-out-status"] == "powered-on"
				w, _ := number(strings.TrimRight(p["poe-out-power"], "Ww ")) // some boards do not measure it
				out[i].Feeds, out[i].PoEWatts = on, &w
			}
		}
	}
	return out, nil
}

// poePorts are the ports that can feed others. A router keeps them for life, so they are asked for once.
type poePorts struct {
	mu    sync.Mutex
	known bool
	ids   string
}

func (s *session) poeStatus(ctx context.Context) []map[string]string {
	s.poe.mu.Lock()
	if !s.poe.known {
		list, err := s.run(ctx, "/interface/ethernet/poe/print", "=.proplist=.id")
		var trap *api.Error
		if err == nil || errors.As(err, &trap) { // no such menu: a board without PoE
			var ids []string
			for _, p := range list {
				if p[".id"] != "" {
					ids = append(ids, p[".id"])
				}
			}
			s.poe.known, s.poe.ids = true, strings.Join(ids, ",")
		}
	}
	ids := s.poe.ids
	s.poe.mu.Unlock()
	if ids == "" {
		return nil
	}
	list, _ := s.run(ctx, "/interface/ethernet/poe/monitor", "=numbers="+ids, "=once=")
	return list
}

// gatewayOf the active default route: an address, or the name of an interface (PPPoE, LTE).
func gatewayOf(routes []map[string]string) string {
	for _, r := range routes {
		if yes(r["active"]) && !yes(r["disabled"]) && r["gateway"] != "" {
			g, _, _ := strings.Cut(r["gateway"], ",")
			g, _, _ = strings.Cut(g, "%")
			return g
		}
	}
	return ""
}

// --- parsing (shared with tests) ---

// yes: RouterOS 7 says "true"/"false", RouterOS 6 "yes"/"no".
func yes(v string) bool { return v == "true" || v == "yes" }

func number(v string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	return f, err == nil
}

var durRe = regexp.MustCompile(`(\d+)([wdhms])`)

// Seconds of a RouterOS duration: "1w2d3h4m5s"; RouterOS 6 may also write "3d04:05:06".
func Seconds(v string) int64 {
	var n int64
	if d, hms, ok := strings.Cut(v, "d"); ok && strings.Count(hms, ":") == 2 {
		days, _ := strconv.ParseInt(d, 10, 64)
		v = hms
		n = days * 86400
	}
	if strings.Count(v, ":") == 2 {
		p := strings.Split(v, ":")
		h, _ := strconv.ParseInt(p[0], 10, 64)
		m, _ := strconv.ParseInt(p[1], 10, 64)
		sec, _ := strconv.ParseFloat(p[2], 64)
		return n + h*3600 + m*60 + int64(sec)
	}
	unit := map[string]int64{"w": 604800, "d": 86400, "h": 3600, "m": 60, "s": 1}
	for _, m := range durRe.FindAllStringSubmatch(v, -1) {
		k, _ := strconv.ParseInt(m[1], 10, 64)
		n += k * unit[m[2]]
	}
	return n
}

func firstEther(items []map[string]string) map[string]string {
	sort.SliceStable(items, func(i, j int) bool {
		return etherOrder(items[i]) < etherOrder(items[j])
	})
	for _, it := range items {
		if it["mac-address"] != "" {
			return it
		}
	}
	return nil
}

// etherOrder: ether1 before ether2 before ether10 before anything renamed.
func etherOrder(it map[string]string) int {
	name := it["default-name"]
	if name == "" {
		name = it["name"]
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(name, "ether")); err == nil && strings.HasPrefix(name, "ether") {
		return n
	}
	return 1 << 20
}

// healthValue finds a sensor in /system/health: RouterOS 7 lists {name, value, type}, RouterOS 6 gives one
// item with every sensor as a property.
func healthValue(health []map[string]string, names ...string) (float64, bool) {
	for _, name := range names {
		for _, h := range health {
			if h["name"] == name {
				if f, ok := number(h["value"]); ok {
					return f, true
				}
			}
			if v, ok := h[name]; ok {
				if f, ok := number(v); ok {
					return f, true
				}
			}
		}
	}
	return 0, false
}

func parseFacts(res, rb, id, ether map[string]string, health []map[string]string) model.Facts {
	version, channel, _ := strings.Cut(res["version"], " ")
	channel = strings.Trim(channel, "()")
	f := model.Facts{
		Vendor:   "MikroTik",
		Model:    rb["model"],
		Hostname: id["name"],
		Serial:   rb["serial-number"],
		MAC:      ether["mac-address"],
		Firmware: version,
		Extra:    map[string]string{},
	}
	if f.Model == "" {
		f.Model = res["board-name"] // CHR, x86
	}
	if n, ok := number(res["cpu-count"]); ok {
		f.CPUCount = int(n)
	}
	cpu := res["cpu"]
	if mhz := res["cpu-frequency"]; mhz != "" && mhz != "0" {
		cpu = strings.TrimSpace(cpu + " " + mhz + " MHz")
	}
	add := func(label, v string) {
		if v != "" {
			f.Extra[label] = v
		}
	}
	add("Channel", channel)
	add("Processor", cpu)
	add("Architecture", res["architecture-name"])
	add("Built", res["build-time"])
	add("Factory software", res["factory-software"])
	if b := res["board-name"]; b != "" && b != f.Model {
		add("Board", b)
	}
	if cur := rb["current-firmware"]; cur != "" {
		if up := rb["upgrade-firmware"]; up != "" && up != cur {
			cur += " (" + up + " ready to install)"
		}
		add("RouterBOOT", cur)
	}
	if total, ok := number(res["total-hdd-space"]); ok && total > 0 {
		free, _ := number(res["free-hdd-space"])
		add("Storage", strconv.FormatFloat((total-free)/1048576, 'f', 0, 64)+" of "+
			strconv.FormatFloat(total/1048576, 'f', 0, 64)+" MB used")
	}
	if v, ok := healthValue(health, "voltage"); ok {
		add("Voltage", strconv.FormatFloat(v, 'f', 1, 64)+" V")
	}
	return f
}

func parseHealth(res map[string]string, health []map[string]string) model.Health {
	h := model.Health{UptimeSec: Seconds(res["uptime"])}
	if v, ok := number(res["cpu-load"]); ok {
		h.CPUPct = model.F(v)
	}
	total, okT := number(res["total-memory"])
	free, okF := number(res["free-memory"])
	if okT && total > 0 {
		h.MemTotalMB = model.F(total / 1048576)
		if okF {
			h.MemUsedMB = model.F((total - free) / 1048576)
			h.MemPct = model.F((total - free) * 100 / total)
		}
	}
	if t, ok := healthValue(health, "cpu-temperature", "temperature", "board-temperature1", "sfp-temperature"); ok {
		h.TempC = model.F(t)
	}
	return h
}

var typeNames = map[string]string{
	"ether": "Ethernet", "bridge": "Bridge", "vlan": "VLAN", "wg": "WireGuard", "wlan": "Wi-Fi", "wifi": "Wi-Fi",
	"lte": "LTE", "pppoe-out": "PPPoE", "pppoe-in": "PPPoE server", "l2tp-out": "L2TP", "sstp-out": "SSTP",
	"ovpn-out": "OpenVPN", "ovpn-in": "OpenVPN server", "gre-tunnel": "GRE", "eoip": "EoIP", "ipip-tunnel": "IPIP",
	"vrrp": "VRRP", "bond": "Bond", "loopback": "Loopback", "cap": "CAPsMAN", "veth": "Container", "vxlan": "VXLAN",
}

func parseInterfaces(list, addrs []map[string]string) []model.Interface {
	byIface := map[string][]string{}
	for _, a := range addrs {
		if !yes(a["disabled"]) && a["address"] != "" {
			byIface[a["interface"]] = append(byIface[a["interface"]], a["address"])
		}
	}
	out := make([]model.Interface, 0, len(list))
	for _, it := range list {
		name := it["name"]
		label := it["comment"]
		if label == "" && it["default-name"] != "" && it["default-name"] != name {
			label = it["default-name"]
		}
		typ := typeNames[it["type"]]
		if typ == "" {
			typ = it["type"]
		}
		i := model.Interface{
			ID:    name,
			Name:  label,
			Type:  typ,
			MAC:   normMAC(it["mac-address"]),
			Up:    yes(it["running"]) && !yes(it["disabled"]),
			Addrs: byIface[name],
		}
		if yes(it["disabled"]) {
			i.Proto = "disabled"
		}
		if n, ok := number(it["rx-byte"]); ok && n >= 0 {
			i.RxBytes = uint64(n)
		}
		if n, ok := number(it["tx-byte"]); ok && n >= 0 {
			i.TxBytes = uint64(n)
		}
		out = append(out, i)
	}
	return out
}
