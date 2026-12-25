package topology

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func dirs(t *Tree) string {
	var out []string
	for b, l := range t.Up {
		for _, a := range l {
			out = append(out, b+"<"+a)
		}
	}
	for a, l := range t.Beside {
		for _, b := range l {
			if a < b {
				out = append(out, a+"="+b)
			}
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestTree(t *testing.T) {
	office := func(change func(h map[string]*Host)) *Tree {
		n := newNetwork(true)
		n.cable("gw", "e2", "sw", "e1")
		n.cable("gw", "e3", "dumb", "1")
		n.cable("dumb", "2", "desk", "e1")
		n.cable("dumb", "3", "meet", "e1")
		n.cable("sw", "e2", "hall", "e1")
		n.cable("sw", "e3", "far", "e1")
		n.cable("far", "e2", "yard", "e1")
		n.silent["dumb"] = true
		hosts := n.hosts()
		by := map[string]*Host{}
		for i := range hosts {
			by[hosts[i].Name] = &hosts[i]
		}
		change(by)
		return treeOf(Build(hosts, nil, nil, now), hosts)
	}
	inside := func(h map[string]*Host) {
		h["gw"].Addrs = []string{"10.0.0.1", "192.168.88.1"}
		for name, x := range h {
			if name != "gw" {
				x.Gateway, x.Addrs = "10.0.0.1", []string{"192.168.88.1"} // the address of the factory is everywhere
			}
		}
	}
	const all = "desk<gw far<sw hall<sw meet<gw sw<gw yard<far"
	for _, c := range []struct {
		what   string
		change func(map[string]*Host)
		want   string
	}{
		{"nothing known", func(map[string]*Host) {}, "far=sw far=yard gw=sw hall=sw"},
		{"the others lead to it", inside, all},
		{"it leads out", func(h map[string]*Host) { inside(h); h["gw"].Gateway = "203.0.113.1" }, all},
		{"over PPPoE, and only it tells", func(h map[string]*Host) { h["gw"].Gateway = "pppoe-out1" }, all},
		{"all by one that is not here", func(h map[string]*Host) {
			for _, x := range h {
				x.Gateway = "10.0.0.254"
			}
		}, "far=sw far=yard gw=sw hall=sw"},
		{"a factory address for the gateway", func(h map[string]*Host) {
			inside(h)
			h["yard"].Gateway = "192.168.88.1" // its own
		}, all},
		{"a switch that feeds the gateway", func(h map[string]*Host) { inside(h); h["sw"].Feeds = []string{"e1"} }, strings.Replace(all, "sw<gw", "gw<sw", 1)},
		{"only the power", func(h map[string]*Host) { h["sw"].Feeds = []string{"e2", "e3"} }, "far<sw far=yard gw=sw hall<sw"},
		{"only the uplinks", func(h map[string]*Host) { h["sw"].Uplinks, h["yard"].Uplinks = []string{"e1"}, []string{"e1"} }, "far=sw hall=sw sw<gw yard<far"},
	} {
		got := strings.Fields(dirs(office(c.change)))
		want := strings.Fields(c.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", c.what, got, want)
		}
	}
	tr := office(inside)
	if got := fmt.Sprint(tr.Behind("sw"), tr.Related("far"), tr.Behind("yard")); got != "[far hall yard] [gw sw yard] []" {
		t.Error(got)
	}
	order, after := tr.Order([]string{"gw", "far", "sw", "desk", "yard"})
	if got := fmt.Sprint(order); got != "[desk yard far sw gw]" {
		t.Error(got)
	}
	slices.Sort(after["gw"])
	if got := fmt.Sprint(after); got != "map[far:[yard] gw:[desk sw] sw:[far]]" {
		t.Error(got)
	}
	// One that is left out of the job does not break the chain.
	if _, after = tr.Order([]string{"gw", "yard"}); fmt.Sprint(after) != "map[gw:[yard]]" {
		t.Error(after)
	}
}

func TestTreeHasNoCircles(t *testing.T) {
	r := NewTree()
	if !r.Put("a", "b") || !r.Put("b", "c") || r.Put("c", "a") || r.Put("a", "a") || r.Put("a", "b") {
		t.Error(r.Up)
	}
	// A ring of switches, two ways to the gateway: whoever is in between has both above it.
	g := Graph{}
	for _, l := range []string{"gw s1", "gw s2", "s1 s3", "s2 s3", "s1 s2"} {
		a, b, _ := strings.Cut(l, " ")
		g.Links = append(g.Links, Link{ID: l, A: a, B: b, Kind: "wire"})
	}
	var hosts []Host
	for _, n := range strings.Fields("gw s1 s2 s3") {
		g.Nodes = append(g.Nodes, Node{ID: n, Kind: "device"})
		hosts = append(hosts, Host{ID: n})
	}
	hosts[0].Gateway = "lte1"
	if got := dirs(treeOf(g, hosts)); got != "s1<gw s1=s2 s2<gw s3<s1 s3<s2" {
		t.Error(got)
	}
	g.Links[0].Kind = "tunnel" // not what the network of a place hangs on
	if got := dirs(treeOf(g, hosts)); got != "gw=s1 s1<s2 s1=s3 s2<gw s3<s2" {
		t.Error(got)
	}
}
