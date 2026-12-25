package topology

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/model"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// net is a pretend network without loops: what every device hears follows from the cables.
type network struct {
	names  []string
	cables map[string]map[string]string // node -> port -> other node
	silent map[string]bool              // passes everything on and never speaks: a simple switch
	mute   map[string]bool              // speaks, but is not asked (not in the list, or cannot tell)
	extern map[string]bool              // not in the list
	lldp   bool
}

func newNetwork(lldp bool) *network {
	return &network{cables: map[string]map[string]string{}, silent: map[string]bool{}, mute: map[string]bool{}, extern: map[string]bool{}, lldp: lldp}
}

func (n *network) cable(a, pa, b, pb string) {
	for _, x := range [][3]string{{a, pa, b}, {b, pb, a}} {
		if n.cables[x[0]] == nil {
			n.cables[x[0]] = map[string]string{}
			n.names = append(n.names, x[0])
		}
		n.cables[x[0]][x[1]] = x[2]
	}
}

func macOf(name, port string) string {
	h := uint32(2166136261)
	for _, c := range name + "/" + port {
		h = (h ^ uint32(c)) * 16777619
	}
	return fmt.Sprintf("02:00:%02x:%02x:%02x:%02x", byte(h>>24), byte(h>>16), byte(h>>8), byte(h))
}

func (n *network) portTo(a, b string) string {
	for p, o := range n.cables[a] {
		if o == b {
			return p
		}
	}
	return ""
}

func (n *network) hosts() []Host {
	var out []Host
	for _, x := range n.names {
		if n.silent[x] || n.extern[x] {
			continue
		}
		h := Host{ID: x, Name: x, Fresh: true, At: now, Ports: map[string]string{}}
		for p := range n.cables[x] {
			h.MACs = append(h.MACs, macOf(x, p))
			h.Ports[p] = "Ethernet"
		}
		if !n.mute[x] {
			for p, o := range n.cables[x] {
				n.walk(&h, p, x, o, true)
			}
		}
		slices.SortFunc(h.Heard, func(a, b Heard) int { return strings.Compare(a.MAC, b.MAC) })
		out = append(out, h)
	}
	return out
}

func (n *network) walk(h *Host, port, from, at string, next bool) {
	if !n.silent[at] {
		p := n.portTo(at, from)
		x := Heard{model.Neighbor{Interface: port + ",bridge", RemotePort: "bridge/" + p, MAC: strings.ToUpper(macOf(at, p)), Identity: at, Protocols: []string{"mndp"}}, now}
		if next && n.lldp {
			x.Protocols = []string{"mndp", "lldp"}
		}
		h.Heard = append(h.Heard, x)
		next = false
	}
	for p, o := range n.cables[at] {
		if p != n.portTo(at, from) {
			n.walk(h, port, at, o, next)
		}
	}
}

func text(g Graph) []string {
	name := map[string]string{}
	for _, x := range g.Nodes {
		name[x.ID] = x.Name
		if x.Kind == "shared" {
			name[x.ID] = "*"
		}
	}
	var out []string
	for _, l := range g.Links {
		a, b := name[l.A]+":"+l.PortA, name[l.B]+":"+l.PortB
		if name[l.A] == "*" || name[l.B] != "*" && a > b {
			a, b = b, a
		}
		s := a + "-" + b
		if l.Old {
			s += " old"
		}
		if l.Guess {
			s += " guess"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func expect(t *testing.T, what string, g Graph, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := text(g); !slices.Equal(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

// Every tree of cables comes out as it is, though every device hears all the others.
func TestTrees(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 300 {
		n := newNetwork(round%2 == 0)
		var want []string
		size := 2 + r.IntN(12)
		for i := 1; i < size; i++ {
			a, b := fmt.Sprintf("n%02d", r.IntN(i)), fmt.Sprintf("n%02d", i)
			pa, pb := fmt.Sprintf("ether%d", len(n.cables[a])+1), "ether1"
			n.cable(a, pa, b, pb)
			want = append(want, min(a+":"+pa+"-"+b+":"+pb, b+":"+pb+"-"+a+":"+pa))
		}
		for _, x := range n.names { // leaves that cannot tell, like a RutOS router
			if len(n.cables[x]) == 1 && size > 2 && r.IntN(2) == 0 {
				n.mute[x] = true
			}
		}
		g := Build(n.hosts(), nil, nil, now)
		if len(want) == 1 && len(g.Links) == 0 {
			continue
		}
		for i := range g.Links { // a leaf that cannot tell: the other end says its port as "bridge/ether1"
			g.Links[i].PortA, g.Links[i].PortB = strings.TrimPrefix(g.Links[i].PortA, "bridge/"), strings.TrimPrefix(g.Links[i].PortB, "bridge/")
		}
		expect(t, fmt.Sprintf("round %d", round), g, want...)
		if t.Failed() {
			return
		}
	}
}

func TestSilentSwitch(t *testing.T) {
	for _, lldp := range []bool{false, true} {
		n := newNetwork(lldp)
		n.cable("core", "e2", "sw", "1")
		n.cable("sw", "2", "ap1", "e1")
		n.cable("sw", "3", "ap2", "e1")
		n.cable("core", "e3", "ap3", "e1")
		n.cable("ap2", "e2", "cam", "e1")
		n.silent["sw"] = true
		n.extern["cam"] = true
		expect(t, fmt.Sprint("lldp ", lldp), Build(n.hosts(), nil, nil, now),
			"core:e2-*:", "ap1:e1-*:", "ap2:e1-*:", "ap3:e1-core:e3", "ap2:e2-cam:bridge/e1")
	}
	// Two on such a switch look like a cable, and are one for this map.
	n := newNetwork(false)
	n.cable("a", "e1", "sw", "1")
	n.cable("sw", "2", "b", "e1")
	n.silent["sw"] = true
	expect(t, "two", Build(n.hosts(), nil, nil, now), "a:e1-b:e1")
}

func heard(port, mac, name string, more ...string) Heard {
	h := Heard{model.Neighbor{Interface: port, MAC: mac, Identity: name}, now}
	for _, m := range more {
		if k, v, ok := strings.Cut(m, "="); ok {
			switch k {
			case "ip":
				h.Address = v
			case "port":
				h.RemotePort = v
			}
		} else {
			h.Protocols = append(h.Protocols, m)
		}
	}
	return h
}

func host(id string, list ...Heard) Host {
	return Host{ID: id, Name: id, MACs: []string{"02:00:00:00:00:" + id}, Fresh: true, At: now, Heard: list, Ports: map[string]string{}}
}

const m = "02:00:00:00:00:"

func TestController(t *testing.T) { // UniFi: the uplink and LLDP, with other names for the same port
	sw := host("0a", heard("Port 3", m+"0b", "ap", "lldp", "port=eth0"), heard("Port 3", "00:1e:42:00:00:01", "phone", "lldp"), heard("Port 25", m+"0c", "gw", "lldp", "port=eth10"))
	ap := host("0b", heard("eth0", m+"0a", "sw", "uplink", "port=Port 3"))
	gw := host("0c", heard("Port 11", m+"0a", "sw", "lldp", "port=Port 25"))
	mesh := host("0d", heard("vwire2", m+"0b", "ap", "mesh"))
	g := Build([]Host{sw, ap, gw, mesh}, nil, nil, now)
	expect(t, "unifi", g, "0a:Port 3-0b:eth0", "0a:Port 25-0c:Port 11", "0b:-0d:vwire2", "0b:-phone: guess")
	for _, l := range g.Links {
		if want := map[bool]string{true: "wireless", false: "wire"}[l.B == "0d"]; l.Kind != want {
			t.Errorf("%+v", l)
		}
	}
}

func TestRadios(t *testing.T) { // many stations of one access point are links of their own, not a shared network
	ap := host("0a", heard("ath0", m+"0b", "s1", "uisp", "port=ath0"), heard("ath0", m+"0c", "s2", "uisp", "port=ath0"))
	g := Build([]Host{ap, host("0b", heard("ath0", m+"0a", "ap", "airmax")), host("0c")}, nil, nil, now)
	expect(t, "stations", g, "0a:ath0-0b:ath0", "0a:ath0-0c:ath0")
	if g.Links[0].Kind != "wireless" {
		t.Errorf("%+v", g.Links[0])
	}
}

func TestParallelAndVirtual(t *testing.T) {
	a := host("0a", heard("ether1", m+"0b", "b", "port=ether5"), heard("ether2", m+"0b", "b", "port=ether6"), heard("vlan10", m+"0b", "b", "port=vlan10"), heard("wg1", m+"0c", "c"))
	a.Ports = map[string]string{"vlan10": "VLAN", "wg1": "WireGuard"}
	b := host("0b", heard("ether6", m+"0a", "a"), heard("ether5", m+"0a", "a"), heard("ether5", m+"0b", "b")) // hears itself, too
	g := Build([]Host{a, b, host("0c")}, nil, nil, now)
	expect(t, "two cables", g, "0a:ether1-0b:ether5", "0a:ether2-0b:ether6", "0a:wg1-0c:")
	if g.Links[2].Kind != "tunnel" {
		t.Errorf("%+v", g.Links[2])
	}
}

func TestWhoIsIt(t *testing.T) {
	a := host("0a", heard("e1", "", "RUTX", "ip=10.0.0.5"), heard("e2", "02:00:00:ff:00:01", "", "ip=192.168.88.1"), heard("e3", "02:00:00:ff:00:02", "branch"), heard("e4", "02:00:00:ff:00:03", "MikroTik", "ip=192.168.88.1"))
	a.Site = "X"
	rut := Host{ID: "r", Name: "Rut", Addrs: []string{"10.0.0.5"}, Site: "X"}
	near := Host{ID: "near", Name: "near", Addrs: []string{"192.168.88.1"}, Site: "X", MACs: []string{"02:00:00:ff:00:01", "02:00:00:ff:00:09", "02:00:00:ff:00:0a"}}
	far := Host{ID: "far", Name: "MikroTik", Addrs: []string{"192.168.88.1"}, Site: "Y", MACs: []string{"04:00:00:00:00:01"}}
	other := Host{ID: "other", Name: "Branch", Site: "Y", MACs: []string{"04:00:00:00:00:02", "04:00:00:00:00:03", "04:00:00:00:00:04"}} // another one of this name
	g := Build([]Host{a, rut, near, far, other}, nil, nil, now)
	expect(t, "who", g, "0a:e1-Rut:", "0a:e2-near:", "0a:e3-branch:", "0a:e4-MikroTik:")
}

func TestPortOfSilentEnd(t *testing.T) { // only one end tells, with "bridge/" before the port of the other
	a, b := host("0a", heard("ether1", macOf("0b", "ether3"), "0b")), host("0b")
	a.Heard[0].RemotePort = "bridge/ether3"
	b.MACs = append(b.MACs, macOf("0b", "ether3"))
	b.Ports = map[string]string{"ether3": "ether", "3": "ether", "bridge": "bridge"}
	g := Build([]Host{a, b}, nil, nil, now)
	if len(g.Links) != 1 || g.Links[0].PortA != "ether1" || g.Links[0].PortB != "ether3" {
		t.Fatalf("%+v", g.Links)
	}
}

func TestOneNeighborForAll(t *testing.T) { // not in the list, heard by two devices on different ports of it
	g := Build([]Host{host("0a", heard("e1", "00:11:22:33:44:01", "core-sw", "ip=10.0.0.9", "cdp")), host("0b", heard("e1", "00:11:22:33:44:02", "core-sw", "ip=10.0.0.9", "cdp"))}, nil, nil, now)
	expect(t, "one", g, "0a:e1-core-sw:", "0b:e1-core-sw:")
	if len(g.Nodes) != 3 {
		t.Errorf("%+v", g.Nodes)
	}
	id := g.Nodes[2].ID
	expect(t, "hidden", Build([]Host{host("0a", heard("e1", "00:11:22:33:44:01", "core-sw", "ip=10.0.0.9"))}, map[string]bool{id: true}, nil, now))
	expect(t, "hidden link", Build([]Host{host("0a", heard("e1", m+"0b", "b")), host("0b")}, map[string]bool{"0a|0b": true}, nil, now))
}

func TestOld(t *testing.T) {
	was := func(h Heard, ago time.Duration) Heard { h.Seen = now.Add(-ago); return h }
	// b died: a remembers it. c moved from e2 of a to d.
	a := host("0a", was(heard("e1", m+"0b", "b"), time.Hour), was(heard("e2", m+"0c", "c"), time.Hour), was(heard("e3", "00:11:22:33:44:01", "phone"), 25*time.Hour), heard("e4", m+"0d", "d"))
	d := host("0d", heard("e1", m+"0a", "a"), heard("e2", m+"0c", "c"))
	g := Build([]Host{a, host("0b"), host("0c"), d}, nil, nil, now)
	expect(t, "old", g, "0a:e1-0b: old", "0a:e4-0d:e1", "0c:-0d:e2")
	if l := g.Links[0]; l.Seen == nil || !l.Seen.Equal(now.Add(-time.Hour)) {
		t.Errorf("%+v", l)
	}

	// The whole site is away: the map stays as it was.
	n := newNetwork(false)
	n.cable("a", "e1", "b", "e1")
	n.cable("b", "e2", "c", "e1")
	l := n.hosts()
	for i := range l {
		l[i].Fresh = false
	}
	expect(t, "away", Build(l, nil, nil, now.Add(48*time.Hour)), "a:e1-b:e1 old", "b:e2-c:e1 old")
}

func TestDrawnAndFor(t *testing.T) {
	l := []Host{host("0a", heard("e1", m+"0b", "b"), heard("e2", "00:11:22:33:44:01", "isp")), host("0b", heard("e2", "00:11:22:33:44:02", "cam")), host("0c"), host("0d")}
	g := Build(l, nil, []Drawn{{ID: "1", A: "0b", B: "0a", PortB: "E1", Note: "heard as well"}, {ID: "2", A: "0c", B: "0b", PortA: "lan", Kind: "wireless"}, {ID: "3", A: "0c", B: "gone"}}, now)
	expect(t, "drawn", g, "0a:e1-0b:", "0a:e2-isp:", "0b:e2-cam:", "0b:-0c:lan")
	if g.Links[0].Drawn != "1" || g.Links[0].Note == "" || g.Links[0].Sources != nil {
		t.Errorf("%+v", g.Links[0])
	}
	f := g.For(func(id string) bool { return id != "0b" })
	expect(t, "without b", f, "0a:e2-isp:")
	if len(f.Nodes) != 4 { // a, c, d and the neighbour
		t.Errorf("%+v", f.Nodes)
	}

	n := newNetwork(false)
	for i := range 3 {
		n.cable("sw", fmt.Sprint(i), fmt.Sprintf("r%d", i), "e1")
	}
	n.silent["sw"] = true
	g = Build(n.hosts(), nil, nil, now)
	expect(t, "shared, one gone", g.For(func(id string) bool { return id != "r0" }), "r1:e1-*:", "r2:e1-*:")
	f = g.For(func(id string) bool { return id == "r1" })
	expect(t, "shared, alone", f)
	if len(f.Nodes) != 1 {
		t.Errorf("%+v", f.Nodes)
	}
}

func TestBig(t *testing.T) {
	n := newNetwork(false)
	for i := range 300 {
		if i > 0 {
			n.cable(fmt.Sprintf("n%03d", (i-1)/8), fmt.Sprintf("e%d", 2+(i-1)%8), fmt.Sprintf("n%03d", i), "e1")
		}
	}
	h := n.hosts()
	begun := time.Now()
	g := Build(h, nil, nil, now)
	if d := time.Since(begun); len(g.Links) != 299 || d > 5*time.Second {
		t.Errorf("%d links in %v", len(g.Links), d)
	} else {
		t.Logf("300 devices that all hear each other: %v", d)
	}
}
