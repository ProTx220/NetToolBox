package rostest

import (
	"fmt"
	"strings"
	"time"
)

// Net is a pretend flat network of routers, all ports of each in one bridge: MNDP passes through, so
// everybody hears everybody else, and LLDP goes to the next one only.
type Net struct {
	nodes []*netNode
	byID  map[string]*netNode
}

type netNode struct {
	name   string
	srv    *Server // nil: something that is no router of ours
	n      int
	silent bool // a simple switch
	cables map[string]*netNode
	feeds  []string // ports with PoE that somebody lives on
}

func (n *Net) node(name string) *netNode {
	if n.byID == nil {
		n.byID = map[string]*netNode{}
	}
	x := n.byID[name]
	if x == nil {
		x = &netNode{name: name, n: len(n.nodes) + 1, cables: map[string]*netNode{}}
		n.byID[name] = x
		n.nodes = append(n.nodes, x)
	}
	return x
}

// Cable connects two of them. All cables before the first question.
func (n *Net) Cable(a, portA, b, portB string) {
	x, y := n.node(a), n.node(b)
	x.cables[portA], y.cables[portB] = y, x
}

// Silent: this one is a switch without a management.
func (n *Net) Silent(name string) { n.node(name).silent = true }

// Feed: these ports of a router give power to what is on them. When it is down, so are they.
func (n *Net) Feed(name string, ports ...string) { n.node(name).feeds = ports }

func (n *Net) fed(s *Server) (out []*Server) {
	x := n.nodes[s.nth-1]
	for _, p := range x.feeds {
		if o := x.cables[p]; o != nil && o.srv != nil {
			out = append(out, o.srv)
		}
	}
	return out
}

// about tells where a router of the net leads and whom it feeds.
func (n *Net) about(s *Server, cmd string) ([]map[string]string, bool) {
	x := n.nodes[s.nth-1]
	switch cmd {
	case "/ip/route/print":
		gw := "10.0.0.1"
		if x.n == 1 {
			gw = "203.0.113.1"
		}
		return []map[string]string{{".id": "*1", "dst-address": "0.0.0.0/0", "gateway": gw, "distance": "1", "active": s.bool(true)}}, true
	case "/interface/ethernet/poe/print", "/interface/ethernet/poe/monitor":
		out := []map[string]string{}
		for _, p := range x.feeds {
			out = append(out, map[string]string{".id": "*" + strings.TrimPrefix(p, "ether"), "name": p, "poe-out": "auto-on",
				"poe-out-status": "powered-on", "poe-out-voltage": "52.3", "poe-out-current": "118", "poe-out-power": "6.1"})
		}
		return out, true
	}
	return nil, false
}

// Add makes s the router of this name.
func (n *Net) Add(s *Server) {
	x := n.node(s.Identity)
	x.srv, s.net, s.nth = s, n, x.n
}

// macAt gives every router MAC addresses of its own.
func macAt(mac string, nth int) string {
	if nth == 0 || len(mac) != 17 {
		return mac
	}
	return mac[:12] + fmt.Sprintf("%02X", nth) + mac[14:]
}

func (x *netNode) portTo(o *netNode) string {
	for p, y := range x.cables {
		if y == o {
			return p
		}
	}
	return ""
}

func (x *netNode) alive() bool {
	if x.srv == nil {
		return true
	}
	x.srv.mu.Lock()
	defer x.srv.mu.Unlock()
	return !time.Now().Before(x.srv.downTill)
}

func (n *Net) neighbors(of int) []map[string]string {
	me := n.nodes[of-1]
	out := []map[string]string{}
	var walk func(port string, from, at *netNode, next bool)
	walk = func(port string, from, at *netNode, next bool) {
		if !at.alive() {
			return
		}
		theirs := at.portTo(from)
		if !at.silent {
			e := map[string]string{".id": fmt.Sprintf("*%X", len(out)+1), "interface": port + ",bridge", "address": fmt.Sprintf("10.0.0.%d", at.n), "identity": at.name,
				"mac-address": macAt("48:A9:8A:10:00:0"+theirs[len(theirs)-1:], at.n), "platform": "MikroTik", "version": "7.16.1 (stable)", "board": "RB5009UG+S+",
				"interface-name": "bridge/" + theirs, "discovered-by": "mndp,cdp", "system-caps-enabled": "bridge,router"}
			if at.srv == nil { // tells over LLDP only, and that goes no further
				e["platform"], e["version"], e["board"], e["interface-name"], e["discovered-by"], e["system-caps-enabled"] = "Teltonika", "", "RUTX11", "lan1", "lldp", "router"
			} else if next {
				e["discovered-by"] = "mndp,cdp,lldp"
			}
			if at.srv != nil || next {
				out = append(out, e)
			}
			next = false
		}
		for _, o := range at.cables {
			if o != from {
				walk(port, at, o, next)
			}
		}
	}
	for p, o := range me.cables {
		walk(p, me, o, true)
	}
	return out
}

// Office is a small network to look at: a gateway, a simple switch with two access points, and a
// managed one with two more and a Teltonika.
func Office(user, password string, uptime time.Duration) []*Server {
	n := &Net{}
	n.Cable("gw-lviv", "ether2", "simple switch", "1")
	n.Cable("gw-lviv", "ether3", "sw-hall", "ether1")
	n.Cable("simple switch", "2", "ap-desk", "ether1")
	n.Cable("simple switch", "3", "ap-meeting", "ether1")
	n.Cable("sw-hall", "ether2", "ap-hall", "ether1")
	n.Cable("sw-hall", "ether3", "ap-stairs", "ether1")
	n.Cable("sw-hall", "ether4", "rut-backup", "lan1")
	n.Silent("simple switch")
	n.Feed("sw-hall", "ether2", "ether3")
	var out []*Server
	for i, name := range strings.Fields("gw-lviv sw-hall ap-desk ap-meeting ap-hall ap-stairs") {
		s := &Server{User: user, Password: password, Identity: name, Uptime: uptime + time.Duration(i)*5*time.Hour, RebootFor: 90 * time.Second}
		n.Add(s)
		out = append(out, s)
	}
	return out
}
