package topology

import (
	"cmp"
	"maps"
	"net"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/model"
)

// Host is a device of the list, as far as the map needs it.
type Host struct {
	ID, Name, Hostname, Site string
	Child                    bool // reached through a controller
	MACs, Addrs              []string
	Ports                    map[string]string // name -> type
	Fresh                    bool              // its report is of now
	At                       time.Time
	Heard                    []Heard
	Gateway                  string
	Feeds, Uplinks           []string // ports
}

// Heard is a neighbour and when the device heard it last.
type Heard struct {
	model.Neighbor
	Seen time.Time `json:"seen"`
}

type Node struct {
	ID       string     `json:"id"`   // of the device; "n:..." of a neighbour that is not in the list; "s:..." of a shared network
	Kind     string     `json:"kind"` // device, neighbor, shared
	Name     string     `json:"name"`
	Address  string     `json:"address,omitempty"`
	MAC      string     `json:"mac,omitempty"`
	Platform string     `json:"platform,omitempty"`
	Board    string     `json:"board,omitempty"`
	Version  string     `json:"version,omitempty"`
	Caps     string     `json:"caps,omitempty"`
	Seen     *time.Time `json:"seen,omitempty"`
}

type Link struct {
	ID    string `json:"id"`
	A     string `json:"a"`
	B     string `json:"b"`
	PortA string `json:"portA,omitempty"`
	PortB string `json:"portB,omitempty"`
	Kind  string `json:"kind"` // wire, wireless, tunnel
	// Sources: over what it is known (lldp, mndp, uplink ...); empty for one that was only drawn.
	Sources []string   `json:"sources,omitempty"`
	Old     bool       `json:"old,omitempty"`   // nobody hears it now
	Seen    *time.Time `json:"seen,omitempty"`  // of an old one: when it was heard last
	Guess   bool       `json:"guess,omitempty"` // B is somewhere behind A
	Drawn   string     `json:"drawn,omitempty"` // id of the link somebody drew
	Note    string     `json:"note,omitempty"`
}

type Graph struct {
	Nodes []Node `json:"nodes"`
	Links []Link `json:"links"`
}

const lostNeighbor = 24 * time.Hour // how long one that is not in the list stays on the map unheard

// entry: device x hears node y on a port.
type entry struct {
	x, y   int
	port   string
	remote string // the port of y, as y calls it
	protos []string
	direct bool // the protocol tells the other end of the link, not who is on the network
	old    bool
	seen   time.Time
}

type builder struct {
	hosts []Host
	nodes []Node
	list  []*entry
}

// Build puts the map together from what every device hears.
//
// The difficulty: MNDP and CDP pass through bridges and switches, so on a flat network every router hears
// every other one, and a link for each pair would be a tangle. Kept are the links nothing speaks against:
//   - a protocol that knows the other end (a controller's uplink, the radio link) is taken at its word;
//   - the only LLDP neighbour of a port is at the other end of the cable, as switches do not pass LLDP on;
//     the others on that port are behind it;
//   - X and Y are not next to each other when some Z that X hears on the same port hears the two on
//     different ports: it stands between them.
//
// What is left on a port with several neighbours is a shared network: a switch that does not speak, or a radio.
func Build(hosts []Host, hidden map[string]bool, drawn []Drawn, now time.Time) Graph {
	b := &builder{hosts: hosts}
	for _, h := range hosts {
		b.nodes = append(b.nodes, Node{ID: h.ID, Kind: "device", Name: h.Name})
	}
	b.collect(hidden, now)
	b.dropOld()
	links := b.links()

	out := Graph{Nodes: []Node{}, Links: []Link{}}
	for _, l := range links {
		if !hidden[PairKey(l.A, l.B)] {
			out.Links = append(out.Links, l)
		}
	}
	addDrawn(&out, hosts, drawn)
	used := map[string]bool{}
	for _, l := range out.Links {
		used[l.A], used[l.B] = true, true
	}
	for _, n := range b.nodes {
		if n.Kind == "device" || used[n.ID] {
			out.Nodes = append(out.Nodes, n)
		}
	}
	return out
}

func PairKey(a, b string) string { return min(a, b) + "|" + max(a, b) }

// portName: RouterOS writes "ether2,bridge" for a port of a bridge.
func portName(s string) string {
	p, _, _ := strings.Cut(s, ",")
	return strings.TrimSpace(p)
}

// samePort: the neighbour may call its port "bridge/ether2".
func samePort(claimed, name string) bool {
	claimed, name = strings.ToLower(portName(claimed)), strings.ToLower(name)
	return claimed != "" && name != "" && (claimed == name || strings.HasSuffix(claimed, "/"+name))
}

// ownPort is the name the device itself has for the port that a neighbour calls so.
func ownPort(ports map[string]string, claimed string) string {
	best := ""
	for name := range ports {
		if samePort(claimed, name) && len(name) > len(best) {
			best = name
		}
	}
	return cmp.Or(best, claimed)
}

var directProtos = []string{"uplink", "mesh", "uisp", "airmax"}

func normMAC(s string) string {
	m, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(m) != 6 || strings.Trim(m.String(), "0:") == "" {
		return ""
	}
	return m.String()
}

// names a device has when nobody gave it one.
var noName = map[string]bool{"": true, "mikrotik": true, "teltonika": true, "ubnt": true, "ubiquiti": true, "router": true, "switch": true, "openwrt": true, "localhost": true}

type finder struct {
	hosts           []Host
	mac, addr, name map[string][]int
}

func newFinder(hosts []Host) *finder {
	f := &finder{hosts: hosts, mac: map[string][]int{}, addr: map[string][]int{}, name: map[string][]int{}}
	add := func(m map[string][]int, k string, i int) {
		if k != "" && !slices.Contains(m[k], i) {
			m[k] = append(m[k], i)
		}
	}
	for i, h := range hosts {
		for _, m := range h.MACs {
			add(f.mac, normMAC(m), i)
		}
		for _, a := range h.Addrs {
			add(f.addr, a, i)
		}
		for _, n := range []string{h.Name, h.Hostname} {
			if n = strings.ToLower(strings.TrimSpace(n)); !noName[n] {
				add(f.name, n, i)
			}
		}
	}
	return f
}

// one of several: those of the same site first. sure: when it still is not clear, none.
func (f *finder) one(x int, l []int, sure bool) int {
	if len(l) > 1 {
		if near := slices.DeleteFunc(slices.Clone(l), func(i int) bool { return f.hosts[i].Site != f.hosts[x].Site }); len(near) > 0 {
			l = near
		}
	}
	if len(l) > 1 && !sure { // added by itself and through its controller
		if own := slices.DeleteFunc(slices.Clone(l), func(i int) bool { return f.hosts[i].Child }); len(own) > 0 {
			l = own
		}
		return l[0]
	}
	if len(l) == 1 {
		return l[0]
	}
	return -1
}

// device finds the device of the list a neighbour is, -1 when it is none.
func (f *finder) device(x int, n model.Neighbor) int {
	m := normMAC(n.MAC)
	if m != "" {
		if slices.Contains(f.mac[m], x) {
			return x
		}
		if i := f.one(x, f.mac[m], false); i >= 0 {
			return i
		}
	}
	name := strings.ToLower(strings.TrimSpace(n.Identity))
	// Another MAC than the ones known: another port of the device, or another device with the same address
	// (192.168.88.1 is everywhere). RouterOS tells the MAC of every port, others only one or two.
	fits := func(i int) bool {
		h := f.hosts[i]
		if m == "" || len(h.MACs) == 0 {
			return true
		}
		return len(h.MACs) <= 2 && slices.ContainsFunc(h.MACs, func(o string) bool { o = normMAC(o); return o != "" && o[:8] == m[:8] })
	}
	for _, a := range []string{n.Address, n.Address6} {
		if i := f.one(x, f.addr[a], true); a != "" && i >= 0 && (fits(i) || name != "" && slices.Contains(f.name[name], i)) {
			return i
		}
	}
	if i := f.one(x, f.name[name], true); !noName[name] && i >= 0 && fits(i) {
		return i
	}
	return -1
}

func (b *builder) collect(hidden map[string]bool, now time.Time) {
	f := newFinder(b.hosts)
	type found struct {
		x int
		n Heard
	}
	var others []found
	index := map[[3]string]*entry{}
	add := func(x, y int, n Heard) {
		h := b.hosts[x]
		if x == y {
			return
		}
		port := portName(n.Interface)
		k := [3]string{h.ID, port, b.nodes[y].ID}
		e := index[k]
		if e == nil {
			e = &entry{x: x, y: y, port: port, old: true}
			index[k] = e
			b.list = append(b.list, e)
		}
		if e.remote == "" {
			e.remote = portName(n.RemotePort)
		}
		for _, p := range n.Protocols {
			if !slices.Contains(e.protos, p) {
				e.protos = append(e.protos, p)
			}
			e.direct = e.direct || slices.Contains(directProtos, p)
		}
		e.old = e.old && (!h.Fresh || n.Seen.Before(h.At))
		if n.Seen.After(e.seen) {
			e.seen = n.Seen
		}
	}
	for x, h := range b.hosts {
		for _, n := range h.Heard {
			if y := f.device(x, n.Neighbor); y >= 0 {
				if !hidden[b.nodes[y].ID] {
					add(x, y, n)
				}
			} else if now.Sub(n.Seen) < lostNeighbor || !h.Fresh {
				others = append(others, found{x, n})
			}
		}
	}

	// Those that are not in the list: one node for each, however many hear it, and on whichever of its ports.
	group := make([]int, len(others))
	seen := map[string]int{}
	for i, o := range others {
		group[i] = i
		for _, k := range otherKeys(o.n) {
			if j, ok := seen[k]; ok {
				from, to := root(group, i), root(group, j)
				group[max(from, to)] = min(from, to)
			} else {
				seen[k] = i
			}
		}
	}
	members := map[int][]found{}
	var order []int
	for i, o := range others {
		r := root(group, i)
		if members[r] == nil {
			order = append(order, r)
		}
		members[r] = append(members[r], o)
	}
	for _, r := range order {
		var keys []string
		n := Node{Kind: "neighbor"}
		var last time.Time
		for _, o := range members[r] {
			keys = append(keys, otherKeys(o.n)...)
			for _, p := range []struct {
				to   *string
				from string
			}{{&n.Name, o.n.Identity}, {&n.Address, cmp.Or(o.n.Address, o.n.Address6)}, {&n.MAC, normMAC(o.n.MAC)}, {&n.Platform, o.n.Platform},
				{&n.Board, o.n.Board}, {&n.Version, o.n.Version}, {&n.Caps, o.n.Caps}} {
				*p.to = cmp.Or(*p.to, p.from)
			}
			if o.n.Seen.After(last) {
				last = o.n.Seen
			}
		}
		if len(keys) == 0 || slices.ContainsFunc(keys, func(k string) bool { return hidden[k] }) {
			continue
		}
		n.ID, n.Seen = slices.Min(keys), &last
		n.Name = cmp.Or(n.Name, n.Address, n.MAC)
		b.nodes = append(b.nodes, n)
		for _, o := range members[r] {
			add(o.x, len(b.nodes)-1, o.n)
		}
	}
}

func otherKeys(n Heard) []string {
	var out []string
	if m := normMAC(n.MAC); m != "" {
		out = append(out, "n:"+m)
	}
	if name := strings.ToLower(n.Identity); !noName[name] && (n.Address != "" || len(out) == 0) {
		out = append(out, "n:~"+name+"@"+n.Address)
	} else if len(out) == 0 && n.Address != "" {
		out = append(out, "n:~@"+n.Address)
	}
	return out
}

func root(l []int, i int) int {
	for l[i] != i {
		l[i] = l[l[i]]
		i = l[i]
	}
	return i
}

// dropOld: what was heard before stands until both ends are heard somewhere again.
func (b *builder) dropOld() {
	fresh := make([]bool, len(b.nodes))
	for _, e := range b.list {
		if !e.old {
			fresh[e.x], fresh[e.y] = true, true
		}
	}
	b.list = slices.DeleteFunc(b.list, func(e *entry) bool { return e.old && fresh[e.x] && fresh[e.y] })

	// A VLAN or a bridge on top of a port hears the same neighbour once more.
	real := map[[2]int]bool{}
	over := func(e *entry) bool {
		switch b.hosts[e.x].Ports[e.port] {
		case "VLAN", "Bridge", "VRRP", "Loopback":
			return true
		}
		return false
	}
	for _, e := range b.list {
		if !over(e) {
			real[[2]int{e.x, e.y}] = true
		}
	}
	b.list = slices.DeleteFunc(b.list, func(e *entry) bool { return over(e) && real[[2]int{e.x, e.y}] })
}

func (b *builder) kind(x int, port string, protos []string) string {
	if slices.Contains(protos, "mesh") || slices.Contains(protos, "airmax") {
		return "wireless"
	}
	if x < len(b.hosts) {
		switch b.hosts[x].Ports[port] {
		case "Wi-Fi", "Wireless", "CAPsMAN":
			return "wireless"
		case "WireGuard", "L2TP", "SSTP", "OpenVPN", "OpenVPN server", "GRE", "EoIP", "IPIP", "VXLAN", "PPPoE", "PPPoE server":
			return "tunnel"
		}
	}
	for _, p := range []string{"ath", "wlan", "wifi", "wds"} {
		if strings.HasPrefix(strings.ToLower(port), p) {
			return "wireless"
		}
	}
	return "wire"
}

type end struct {
	node int
	port string
}

func (b *builder) links() []Link {
	// at[z][y]: the port z hears y on; 0 none, -1 more than one.
	at := make([][]int32, len(b.hosts))
	ports := map[end][]*entry{}
	portID := map[end]int32{}
	pairs := map[[2]int][]*entry{}
	for _, e := range b.list {
		k := end{e.x, e.port}
		if portID[k] == 0 {
			portID[k] = int32(len(portID) + 1)
		}
		ports[k] = append(ports[k], e)
		pairs[[2]int{e.x, e.y}] = append(pairs[[2]int{e.x, e.y}], e)
		if at[e.x] == nil {
			at[e.x] = make([]int32, len(b.nodes))
		}
		if at[e.x][e.y] == 0 {
			at[e.x][e.y] = portID[k]
		} else {
			at[e.x][e.y] = -1
		}
	}
	// A link one end is sure of, the other end is sure of too.
	for _, e := range b.list {
		if e.direct {
			back := pairs[[2]int{e.y, e.x}]
			for _, o := range back {
				if len(back) == 1 || samePort(e.remote, o.port) || samePort(o.remote, e.port) {
					o.direct = true
				}
			}
		}
	}

	apart := map[[2]int]bool{}
	type behind struct{ y, front, x int }
	var hides []behind
	split := func(x, y int) { apart[[2]int{x, y}], apart[[2]int{y, x}] = true, true }
	for k, l := range ports {
		if len(l) < 2 {
			continue
		}
		var front *entry
		sure, lldp := 0, 0
		for _, e := range l {
			if e.direct {
				sure++
			}
		}
		for _, e := range l {
			if sure == 0 && slices.Contains(e.protos, "lldp") {
				lldp++
				front = e
			} else if sure == 1 && e.direct {
				front = e
			}
		}
		if sure == 0 && lldp != 1 || sure > 1 {
			front = nil
		}
		for _, e := range l {
			if e.direct || e == front {
				continue
			}
			if front != nil && b.kind(k.node, k.port, front.protos) != "wireless" {
				split(e.x, e.y)
				hides = append(hides, behind{e.y, front.y, e.x})
				continue
			}
			for _, z := range l {
				if z == e || z.y >= len(at) || at[z.y] == nil {
					continue
				}
				if p, q := at[z.y][e.x], at[z.y][e.y]; p > 0 && q > 0 && p != q {
					split(e.x, e.y)
					hides = append(hides, behind{e.y, z.y, e.x})
					break
				}
			}
		}
	}

	// Pair what the two ends say. Without a report of the other end, it is only where x hears it.
	type pair struct {
		a, b   end
		es     []*entry
		direct bool
	}
	var joined []pair
	keys := slices.SortedFunc(maps.Keys(pairs), func(p, q [2]int) int { return cmp.Or(cmp.Compare(p[0], q[0]), cmp.Compare(p[1], q[1])) })
	for _, k := range keys {
		mine, theirs := pairs[k], pairs[[2]int{k[1], k[0]}]
		if k[0] > k[1] && theirs != nil {
			continue // done from the other side
		}
		keep := func(e *entry) bool { return e.direct || !apart[[2]int{e.x, e.y}] }
		var l, r []*entry
		for _, e := range mine {
			if keep(e) {
				l = append(l, e)
			}
		}
		for _, e := range theirs {
			if keep(e) {
				r = append(r, e)
			}
		}
		byPort := func(p, q *entry) int { return cmp.Compare(p.port, q.port) }
		slices.SortFunc(l, byPort)
		slices.SortFunc(r, byPort)
		take := func(e, o *entry) {
			joined = append(joined, pair{end{e.x, e.port}, end{o.x, o.port}, []*entry{e, o}, e.direct || o.direct})
		}
		l = slices.DeleteFunc(l, func(e *entry) bool {
			i := slices.IndexFunc(r, func(o *entry) bool { return samePort(e.remote, o.port) })
			if i < 0 {
				i = slices.IndexFunc(r, func(o *entry) bool { return samePort(o.remote, e.port) })
			}
			if i < 0 {
				return false
			}
			take(e, r[i])
			r = slices.Delete(r, i, i+1)
			return true
		})
		n := min(len(l), len(r))
		for i := range n {
			take(l[i], r[i])
		}
		for _, e := range append(l[n:], r[n:]...) {
			joined = append(joined, pair{end{e.x, e.port}, end{e.y, ""}, []*entry{e}, e.direct})
		}
	}

	var out []Link
	link := func(x, y end, es []*entry) {
		l := Link{A: b.nodes[x.node].ID, B: b.nodes[y.node].ID, PortA: x.port, PortB: y.port, Kind: "wire", Old: true}
		var last time.Time
		for _, e := range es {
			if e.x == x.node && l.PortB == "" {
				l.PortB = e.remote
				if y.node < len(b.hosts) {
					l.PortB = ownPort(b.hosts[y.node].Ports, e.remote)
				}
			}
			for _, p := range e.protos {
				if !slices.Contains(l.Sources, p) {
					l.Sources = append(l.Sources, p)
				}
			}
			l.Old = l.Old && e.old
			if e.seen.After(last) {
				last = e.seen
			}
			if k := b.kind(e.x, e.port, e.protos); k != "wire" {
				l.Kind = k
			}
		}
		if l.Old {
			l.Seen = &last
		}
		if l.A > l.B {
			l.A, l.B, l.PortA, l.PortB = l.B, l.A, l.PortB, l.PortA
		}
		slices.Sort(l.Sources)
		l.ID = strings.Join([]string{l.A, l.PortA, l.B, l.PortB}, "|")
		out = append(out, l)
	}

	// Ports that hear each other are one network; with more than two on it, it gets a node of its own.
	net := map[end]end{}
	var find func(end) end
	find = func(e end) end {
		if p, ok := net[e]; ok && p != e {
			r := find(p)
			net[e] = r
			return r
		}
		return e
	}
	for _, p := range joined {
		if p.direct {
			link(p.a, p.b, p.es)
		} else if len(p.es) == 2 {
			net[find(p.a)] = find(p.b)
		}
	}
	type member struct {
		at end
		es []*entry
	}
	nets := map[end][]*member{}
	var order []end
	join := func(r, e end, es []*entry) {
		for _, m := range nets[r] {
			if m.at == e {
				m.es = append(m.es, es...)
				return
			}
		}
		if nets[r] == nil {
			order = append(order, r)
		}
		nets[r] = append(nets[r], &member{e, es})
	}
	for _, p := range joined {
		if !p.direct {
			r := find(p.a)
			join(r, p.a, p.es)
			join(r, p.b, p.es)
		}
	}
	for _, r := range order {
		l := nets[r]
		nodes := map[int]bool{}
		for _, m := range l {
			nodes[m.at.node] = true
		}
		// Somebody without a report who is also here with a port of its own.
		l = slices.DeleteFunc(l, func(m *member) bool {
			return m.at.port == "" && slices.ContainsFunc(l, func(o *member) bool { return o.at.node == m.at.node && o.at.port != "" })
		})
		if len(nodes) == 2 {
			var x, y []*member
			for _, m := range l {
				if m.at.node == l[0].at.node {
					x = append(x, m)
				} else {
					y = append(y, m)
				}
			}
			for i := range max(len(x), len(y)) {
				p, q := x[min(i, len(x)-1)], y[min(i, len(y)-1)]
				link(p.at, q.at, p.es)
			}
			continue
		}
		var names []string
		for _, m := range l {
			names = append(names, b.nodes[m.at.node].ID+"/"+m.at.port)
		}
		hub := Node{ID: "s:" + slices.Min(names), Kind: "shared", Name: "Shared network"}
		b.nodes = append(b.nodes, hub)
		for _, m := range l {
			e := m.at
			if e.port == "" { // it does not tell; the others may, when they agree
				for _, o := range m.es {
					if o.y == e.node && o.remote != "" {
						e.port = o.remote
					}
				}
			}
			link(e, end{len(b.nodes) - 1, ""}, own(m.es))
		}
	}

	// Whoever is only known to be behind another, and is not connected in any other way.
	id := map[string]int{}
	for i, n := range b.nodes {
		id[n.ID] = i
	}
	group := make([]int, len(b.nodes))
	for i := range group {
		group[i] = i
	}
	for _, l := range out {
		group[root(group, id[l.A])] = root(group, id[l.B])
	}
	slices.SortFunc(hides, func(p, q behind) int {
		return cmp.Or(cmp.Compare(p.y, q.y), cmp.Compare(p.front, q.front), cmp.Compare(p.x, q.x))
	})
	for _, h := range hides {
		if p, q := root(group, h.y), root(group, h.front); p != q {
			group[p] = q
			l := Link{A: b.nodes[h.front].ID, B: b.nodes[h.y].ID, Kind: "wire", Guess: true}
			l.ID = l.A + "|?|" + l.B
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(p, q Link) int { return strings.Compare(p.ID, q.ID) })
	return out
}

// own: the entries without what they say of the other port, for a link to the middle of a shared network.
func own(es []*entry) []*entry {
	out := make([]*entry, len(es))
	for i, e := range es {
		c := *e
		c.remote = ""
		out[i] = &c
	}
	return out
}

func addDrawn(g *Graph, hosts []Host, drawn []Drawn) {
	for _, d := range drawn {
		known := func(id string) bool { return slices.ContainsFunc(hosts, func(h Host) bool { return h.ID == id }) }
		if !known(d.A) || !known(d.B) {
			continue
		}
		fits := func(want, have string) bool { return want == "" || have == "" || strings.EqualFold(want, have) }
		i := slices.IndexFunc(g.Links, func(l Link) bool {
			return l.Drawn == "" && !l.Guess && (l.A == d.A && l.B == d.B && fits(d.PortA, l.PortA) && fits(d.PortB, l.PortB) ||
				l.A == d.B && l.B == d.A && fits(d.PortA, l.PortB) && fits(d.PortB, l.PortA))
		})
		if i >= 0 { // heard as well
			g.Links[i].Drawn, g.Links[i].Note = d.ID, d.Note
			continue
		}
		g.Links = append(g.Links, Link{ID: "d:" + d.ID, A: d.A, B: d.B, PortA: d.PortA, PortB: d.PortB, Kind: d.Kind, Drawn: d.ID, Note: d.Note})
	}
}

// For keeps what somebody who sees only these devices may know of.
func (g Graph) For(sees func(id string) bool) Graph {
	kind, spokes := map[string]string{}, map[string]int{}
	for _, n := range g.Nodes {
		kind[n.ID] = n.Kind
	}
	gone := func(id string) bool { return kind[id] == "device" && !sees(id) }
	out := Graph{Nodes: []Node{}, Links: []Link{}}
	for _, l := range g.Links {
		if !gone(l.A) && !gone(l.B) {
			out.Links = append(out.Links, l)
			spokes[l.A]++
			spokes[l.B]++
		}
	}
	// Neighbours nobody of theirs hears, and networks with nothing else on them.
	loose := map[string]bool{}
	for id, k := range kind {
		loose[id] = k == "shared" && spokes[id] < 2
	}
	mine := map[string]bool{}
	out.Links = slices.DeleteFunc(out.Links, func(l Link) bool { return loose[l.A] || loose[l.B] })
	for changed := true; changed; { // what is reached from their devices
		changed = false
		for _, l := range out.Links {
			a, b := mine[l.A] || kind[l.A] == "device", mine[l.B] || kind[l.B] == "device"
			if a != b {
				mine[l.A], mine[l.B], changed = true, true, true
			}
		}
	}
	out.Links = slices.DeleteFunc(out.Links, func(l Link) bool { return kind[l.A] != "device" && !mine[l.A] })
	for _, n := range g.Nodes {
		if kind[n.ID] == "device" && sees(n.ID) || kind[n.ID] != "device" && mine[n.ID] {
			out.Nodes = append(out.Nodes, n)
		}
	}
	return out
}
