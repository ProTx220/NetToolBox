package routeros

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
	"nettoolbox/internal/model"
)

var _ driver.AccessReader = (*session)(nil)

type rows = []map[string]string

// Access reads the services and works out from the firewall who gets to them. Nothing is tried from outside.
func (s *session) Access(ctx context.Context) (model.Access, error) {
	ask := []string{"/ip/service/print", "/ip/address/print", "/ip/route/print ?dst-address=0.0.0.0/0", "/ip/firewall/raw/print",
		"/ip/firewall/filter/print", "/interface/list/print", "/interface/list/member/print", "/ipv6/address/print",
		"/ipv6/route/print ?dst-address=::/0", "/ipv6/firewall/raw/print", "/ipv6/firewall/filter/print", "/snmp/print", "/snmp/community/print",
		"/ip/dns/print", "/ip/proxy/print", "/ip/socks/print", "/tool/bandwidth-server/print", "/ip/smb/print"}
	got, errs := make([]rows, len(ask)), make([]error, len(ask))
	var wg sync.WaitGroup
	for i, q := range ask {
		wg.Go(func() {
			w := strings.Fields(q)
			got[i], errs[i] = s.optional(ctx, w[0], w[1:]...)
		})
	}
	wg.Wait()
	a := map[string]rows{}
	for i, q := range ask {
		if errs[i] != nil { // half an answer would look better than it is
			return model.Access{}, errs[i]
		}
		a[strings.TrimSuffix(strings.Fields(q)[0], "/print")] = got[i]
	}
	return parseAccess(a), nil
}

var rosServices = map[string]model.Service{
	"telnet":  {ID: "telnet", Name: "Telnet", Plain: true},
	"ftp":     {ID: "ftp", Name: "FTP", Plain: true},
	"www":     {ID: "http", Name: "WebFig (HTTP)", Plain: true},
	"www-ssl": {ID: "https", Name: "WebFig (HTTPS)"},
	"ssh":     {ID: "ssh", Name: "SSH"},
	"api":     {ID: "api", Name: "API", Plain: true},
	"api-ssl": {ID: "api-tls", Name: "API over TLS"},
	"winbox":  {ID: "winbox", Name: "WinBox"},
}

func on(it map[string]string) bool {
	return !yes(it["disabled"]) && !yes(it["invalid"]) && !yes(it["dynamic"]) && !yes(it["connection"])
}

func parseAccess(a map[string]rows) model.Access {
	lists := listMembers(a["/interface/list"], a["/interface/list/member"])
	var public []netip.Addr
	var nets []route
	for _, it := range slices.Concat(a["/ip/address"], a["/ipv6/address"]) {
		p, err := netip.ParsePrefix(it["address"])
		if err != nil || yes(it["disabled"]) || yes(it["invalid"]) {
			continue
		}
		nets = append(nets, route{p, firstNonEmpty(it["actual-interface"], it["interface"])})
		if netx.Public(p.Addr()) {
			public = append(public, p.Addr())
		}
	}
	out := model.Access{Services: []model.Service{}, Looked: []string{"snmp", "dns", "proxy", "socks", "btest", "smb", "cli"}} // there is no "cli"
	for _, v := range rosServices {
		out.Looked = append(out.Looked, v.ID)
	}
	slices.Sort(out.Looked)
	for _, p := range public {
		out.Public = append(out.Public, p.String())
	}
	var sides []*side
	for _, v6 := range []bool{false, true} {
		pre := "/ip"
		if v6 {
			pre = "/ipv6"
		}
		x := &side{v6: v6, wans: ways(a[pre+"/route"], nets), raw: a[pre+"/firewall/raw"], filter: a[pre+"/firewall/filter"], lists: lists}
		for _, p := range public {
			if p.Is6() == v6 {
				x.public = append(x.public, p)
			}
		}
		if len(x.public) > 0 && len(x.wans) > 0 {
			sides = append(sides, x)
		}
	}
	add := func(v model.Service, from ...string) {
		if v.Proto == "" {
			v.Proto = "tcp"
		}
		for _, f := range from {
			v.From = append(v.From, strings.FieldsFunc(f, func(r rune) bool { return r == ',' || r == ' ' })...)
		}
		v.Reach, v.Unsure = reach(sides, v)
		out.Services = append(out.Services, v)
	}
	for _, it := range a["/ip/service"] {
		if v, ok := rosServices[it["name"]]; ok && on(it) {
			v.Port, v.Page = it["port"], []string{"IP", "Services"}
			add(v, firstNonEmpty(it["available-from"], it["address"])) // the newest versions call it by the first name
		}
	}
	single := func(path, key string) (map[string]string, bool) {
		if l := a[path]; len(l) > 0 && yes(l[0][key]) {
			return l[0], true
		}
		return nil, false
	}
	if _, ok := single("/snmp", "enabled"); ok {
		v := model.Service{ID: "snmp", Name: "SNMP", Proto: "udp", Port: "161", Page: []string{"System", "SNMP"}}
		var from []string
		all, some := false, false
		for _, c := range a["/snmp/community"] {
			if yes(c["disabled"]) || !yes(firstNonEmpty(c["read-access"], "yes")) && !yes(c["write-access"]) {
				continue
			}
			some = true
			if c["security"] == "" || c["security"] == "none" { // else SNMP 3 with a password
				v.Plain = true
				v.Guessable = v.Guessable || c["name"] == "public" || c["name"] == "private"
				v.Write = v.Write || yes(c["write-access"])
			}
			all = all || c["addresses"] == "" || strings.Contains(c["addresses"], "/0") // the factory setting ::/0 is IPv4 as well
			from = append(from, c["addresses"])
		}
		if all {
			from = nil
		}
		if some {
			add(v, from...)
		}
	}
	if _, ok := single("/ip/dns", "allow-remote-requests"); ok {
		add(model.Service{ID: "dns", Name: "DNS server", Proto: "udp", Port: "53", Page: []string{"IP", "DNS"}})
	}
	if it, ok := single("/ip/proxy", "enabled"); ok {
		add(model.Service{ID: "proxy", Name: "Web proxy", Port: firstNonEmpty(it["port"], "8080")})
	}
	if it, ok := single("/ip/socks", "enabled"); ok {
		add(model.Service{ID: "socks", Name: "SOCKS proxy", Port: firstNonEmpty(it["port"], "1080")})
	}
	if _, ok := single("/tool/bandwidth-server", "enabled"); ok {
		add(model.Service{ID: "btest", Name: "Bandwidth test server", Port: "2000"})
	}
	if _, ok := single("/ip/smb", "enabled"); ok {
		add(model.Service{ID: "smb", Name: "SMB file sharing", Port: "445"})
	}
	return out
}

type route struct {
	net   netip.Prefix
	iface string
}

// ways are the interfaces default routes lead out of. One that only waits to take over lets in as well.
func ways(routes rows, nets []route) []string {
	var out []string
	put := func(v string) {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, r := range routes {
		if yes(r["disabled"]) {
			continue
		}
		for _, st := range strings.Split(r["gateway-status"], ",") { // 6: "10.0.0.1 reachable via  ether1"
			if _, via, ok := strings.Cut(st, " via "); ok {
				put(via)
			}
		}
		for _, g := range strings.Split(firstNonEmpty(r["immediate-gw"], r["gateway"]), ",") {
			g, _, _ = strings.Cut(strings.TrimSpace(g), "@") // a VRF
			ip, port, _ := strings.Cut(g, "%")
			addr, err := netip.ParseAddr(ip)
			switch {
			case port != "":
				put(port)
			case err != nil:
				put(g)
			default:
				for _, n := range nets {
					if n.net.Contains(addr) {
						put(n.iface)
					}
				}
			}
		}
	}
	return out
}

// listMembers resolves the interface lists, with those they include and exclude.
func listMembers(lists, members rows) map[string]map[string]bool {
	own, def := map[string]map[string]bool{}, map[string]map[string]string{}
	for _, l := range lists {
		own[l["name"]], def[l["name"]] = map[string]bool{}, l
	}
	for _, m := range members {
		if x := own[m["list"]]; x != nil && !yes(m["disabled"]) {
			x[m["interface"]] = true
		}
	}
	var get func(name string, depth int) map[string]bool
	get = func(name string, depth int) map[string]bool {
		out := map[string]bool{}
		if own[name] == nil || depth > 8 {
			return out
		}
		each := func(key string, f func(string)) {
			for _, n := range strings.Split(def[name][key], ",") {
				for i := range get(n, depth+1) {
					f(i)
				}
			}
		}
		each("include", func(i string) { out[i] = true })
		each("exclude", func(i string) { delete(out, i) })
		for i := range own[name] {
			out[i] = true
		}
		return out
	}
	out := map[string]map[string]bool{}
	for n := range own {
		out[n] = get(n, 0)
	}
	return out
}

// side is IPv4 or IPv6, as the internet sees it.
type side struct {
	v6          bool
	public      []netip.Addr
	wans        []string
	raw, filter rows
	lists       map[string]map[string]bool
}

// reach takes the worst of all ways in.
func reach(sides []*side, v model.Service) (string, bool) {
	best, unsure := 0, false
	for _, x := range sides {
		own := x.lets(v.From)
		if own == 0 {
			continue
		}
		for _, wan := range x.wans {
			w := &walk{side: x, wan: wan, proto: v.Proto, port: v.Port}
			got := min(own, w.judge())
			if got > best {
				best, unsure = got, w.unsure
			} else if got == best {
				unsure = unsure && w.unsure
			}
		}
	}
	return []string{model.ReachInside, model.ReachSome, model.ReachInternet}[best], best > 0 && unsure
}

// lets: whom the address list of the service lets in: 0 nobody on the internet, 1 some, 2 anybody.
func (x *side) lets(from []string) int {
	if len(from) == 0 {
		return 2
	}
	out := 0
	for _, f := range from {
		out = max(out, x.strangers(f))
	}
	return out
}

// strangers: how much of the internet an address, a network or a range is: 0 nothing, 1 some, 2 all.
func (x *side) strangers(v string) int {
	lo, hi, ranged := strings.Cut(v, "-")
	if ranged {
		a, err := netip.ParseAddr(lo)
		b, err2 := netip.ParseAddr(hi)
		if err != nil || err2 != nil {
			return 1
		}
		if a.Is6() != x.v6 || !netx.Public(a) && !netx.Public(b) {
			return 0
		}
		return 1
	}
	p, err := netip.ParsePrefix(v)
	if err != nil {
		a, err := netip.ParseAddr(v)
		if err != nil {
			return 1
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	switch {
	case p.Addr().Is6() != x.v6:
		return 0
	case p.Bits() == 0:
		return 2
	case p.Bits() >= 8 && !netx.Public(p.Masked().Addr()):
		return 0
	}
	return 1
}

// walk follows a new connection from the internet through the firewall.
type walk struct {
	*side
	wan, proto, port string
	some             bool // a rule lets certain addresses in
	unsure           bool // a rule that may stop it could not be judged
}

func (w *walk) judge() int {
	most := 2
	if w.chain(w.raw, "prerouting", 0) == "drop" {
		if !w.some {
			return 0
		}
		most = 1 // those it knows go on to the filter
	}
	w.some = false
	if w.chain(w.filter, "input", 0) == "drop" {
		if !w.some {
			return 0
		}
		most = 1
	}
	return most
}

// chain gives "accept", "drop", or "" when no rule decides.
func (w *walk) chain(rules rows, name string, depth int) string {
	if depth > 10 {
		w.unsure = true
		return ""
	}
	for _, r := range rules {
		if r["chain"] != name || yes(r["disabled"]) || yes(r["invalid"]) {
			continue
		}
		m, but := w.match(r)
		if m == never {
			continue
		}
		switch firstNonEmpty(r["action"], "accept") {
		case "accept":
			switch m {
			case always, willing:
				return "accept"
			}
			w.some = true
		case "drop", "reject", "tarpit":
			switch m {
			case always:
				w.some = w.some || but
				return "drop"
			case unknown:
				w.unsure = true
			}
		case "return":
			if m == always {
				return ""
			}
		case "jump":
			sub := w
			if m != always && m != willing { // only some go there
				c := *w
				sub = &c
			}
			got := sub.chain(rules, r["jump-target"], depth+1)
			switch {
			case sub == w && got == "drop" && m == willing: // it can stay out of it
			case sub == w && got != "":
				return got
			case sub != w:
				w.some = w.some || got == "accept" || sub.some
				w.unsure = w.unsure || got == "drop" && m == unknown
			}
		}
	}
	return ""
}

// How a rule fits somebody unknown on the internet.
type fit int

const (
	never   fit = iota
	few         // certain addresses only
	unknown     // it depends on something not looked at here
	willing     // when they wish, or some of the time: a rate limit, a source port
	always
)

// Not a condition, or nothing that changes the way of a packet.
var noCondition = map[string]bool{"chain": true, "action": true, "comment": true, "disabled": true, "dynamic": true, "invalid": true,
	"bytes": true, "packets": true, "log": true, "log-prefix": true, "reject-with": true, "jump-target": true, "address-list": true,
	"address-list-timeout": true, "creation-time": true, "default": true}

var chosen = map[string]bool{"src-port": true, "limit": true, "dst-limit": true, "connection-limit": true, "connection-rate": true,
	"connection-bytes": true, "nth": true, "random": true, "time": true, "psd": true, "packet-size": true, "tcp-flags": true,
	"tcp-mss": true, "ttl": true, "hop-limit": true, "dscp": true, "fragment": true, "ipv4-options": true, "headers": true,
	"tls-host": true, "content": true, "layer7-protocol": true}

// match also says whether certain addresses are excepted.
func (w *walk) match(r map[string]string) (out fit, but bool) {
	out = always
	for k, v := range r {
		if v == "" || noCondition[k] || strings.HasPrefix(k, ".") {
			continue
		}
		bare, not := strings.CutPrefix(v, "!")
		f := unknown
		is := func(hit bool) {
			f = never
			if hit != not {
				f = always
			}
		}
		switch k {
		case "protocol":
			is(bare == w.proto || bare == map[string]string{"tcp": "6", "udp": "17"}[w.proto])
		case "dst-port", "port":
			is(hasPort(bare, w.port))
		case "connection-state":
			is(slices.Contains(strings.Split(bare, ","), "new"))
		case "connection-nat-state":
			is(false)
		case "in-interface":
			if !strings.HasPrefix(bare, "all-") {
				is(bare == w.wan)
			}
		case "in-interface-list":
			switch bare {
			case "all":
				is(true)
			case "none":
				is(false)
			case "dynamic", "static":
			default:
				is(w.lists[bare][w.wan])
			}
		case "src-address":
			switch n := w.strangers(bare); {
			case n == 1 && !not:
				f = few
			default:
				is(n == 2)
				but = but || n == 1
			}
		case "src-address-list":
			f = few
			if not { // everybody who is not known
				f, but = always, true
			}
		case "dst-address":
			is(slices.ContainsFunc(w.public, func(a netip.Addr) bool { return covers(bare, a) }))
		case "dst-address-type":
			is(slices.Contains(strings.Split(bare, ","), "local"))
		case "src-address-type":
			is(slices.Contains(strings.Split(bare, ","), "unicast"))
		case "src-mac-address":
			is(false)
		case "ipsec-policy":
			is(strings.HasSuffix(bare, ",none"))
		case "packet-mark", "connection-mark", "routing-mark":
			if bare == "no-mark" {
				is(true)
			}
		default:
			if chosen[k] {
				f = willing
			}
		}
		out = min(out, f)
	}
	return out, but
}

func covers(v string, a netip.Addr) bool {
	if lo, hi, ok := strings.Cut(v, "-"); ok {
		x, err := netip.ParseAddr(lo)
		y, err2 := netip.ParseAddr(hi)
		return err == nil && err2 == nil && x.Compare(a) <= 0 && a.Compare(y) <= 0
	}
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Contains(a)
	}
	x, err := netip.ParseAddr(v)
	return err == nil && x == a
}

// hasPort: "22,8000-8100" has 8080.
func hasPort(list, port string) bool {
	n, ok := number(port)
	for _, p := range strings.Split(list, ",") {
		lo, hi, ranged := strings.Cut(p, "-")
		if !ranged {
			hi = lo
		}
		a, ok1 := number(lo)
		b, ok2 := number(hi)
		if ok && ok1 && ok2 && a <= n && n <= b {
			return true
		}
	}
	return false
}
