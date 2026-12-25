package uisptest

import (
	"fmt"
	"time"
)

// ID of the device with this number.
func ID(n int) string { return fmt.Sprintf("5f0c1a2b-0000-4000-8000-%012d", n) }

var (
	Router    = ID(1)
	Switch    = ID(2)
	AP        = ID(3)
	LinkNorth = ID(4)
	LinkSouth = ID(5)
	OLT       = ID(6)
	Power     = ID(7)
	Mail      = ID(8) // a blackBox: UISP only pings it
	Found     = ID(9) // seen, not taken over
	Home1     = ID(101)
)

func mac(n int) string { return fmt.Sprintf("24:5a:4c:00:%02x:%02x", n>>8, n&255) }

func site(name string) obj {
	return obj{"id": "site-" + name, "name": name, "type": "site", "status": "active", "parent": nil}
}

func home(name, tower string) obj {
	return obj{"id": "site-" + name, "name": name, "type": "endpoint", "status": "active", "parent": obj{"id": "site-" + tower, "name": tower, "type": "site"}}
}

func (s *Server) port(n, i int, name, kind string, up bool, rate float64) obj {
	reports := float64(time.Since(s.begun) / s.Report)
	p := obj{"enabled": true, "canDisplayStatistics": true,
		"identification": obj{"name": name, "displayName": name, "description": nil, "type": kind, "mac": mac(n), "position": i},
		"addresses":      []obj{},
		"status":         obj{"status": "disconnected", "plugged": false, "currentSpeed": nil, "speed": "auto"},
		"statistics":     obj{"rxrate": 0, "txrate": 0, "rxbytes": 0, "txbytes": 0, "dropped": 0, "errors": 0, "poePower": nil}}
	if up {
		p["status"] = obj{"status": "active", "plugged": true, "currentSpeed": "1000-full", "speed": "auto", "description": "1 Gbps - Full Duplex"}
		moved := rate / 8 * s.Report.Seconds() * reports
		p["statistics"] = obj{"rxrate": rate, "txrate": rate / 5, "rxbytes": 5e10 + moved, "txbytes": 1e10 + moved/5, "dropped": 0, "errors": 0, "poePower": nil}
	}
	return p
}

type spec struct {
	n                             int
	name, typ, role, model, title string
	site                          obj
	ip, fw, latest                string
	over                          obj
	ports                         []obj
	attrs                         obj
}

func (s *Server) device(d spec) obj {
	id, status := ID(d.n), "active"
	up, seen := time.Since(s.begun)+time.Duration(d.n)*7*time.Hour, time.Now()
	if at, away := s.lost[id]; away {
		status, seen = "disconnected", at
	}
	if at, ok := s.restarts[id]; ok {
		if since := time.Since(at); since < s.Away {
			status, seen = "disconnected", at
		} else {
			up = since - s.Away
		}
	}
	over := obj{"status": status, "uptime": int(up.Seconds()), "cpu": 7 + d.n%20, "ram": 31 + d.n%30, "temperature": nil, "lastSeen": seen.UTC().Format(time.RFC3339Nano),
		"signal": nil, "frequency": nil, "stationsCount": nil}
	for k, v := range d.over {
		over[k] = v
	}
	if status != "active" {
		over["uptime"], over["cpu"], over["ram"] = nil, nil, nil
	}
	return obj{"enabled": true, "ipAddress": d.ip + "/24", "mode": nil, "overview": over, "interfaces": d.ports, "attributes": d.attrs,
		"firmware": obj{"current": d.fw, "latest": d.latest, "compatible": true}, "meta": obj{"alias": nil, "note": nil, "maintenance": false},
		"identification": obj{"id": id, "name": d.name, "displayName": d.name, "hostname": d.name, "mac": mac(d.n), "serialNumber": fmt.Sprintf("245A4C%06X", d.n),
			"model": d.model, "modelName": d.title, "type": d.typ, "role": d.role, "category": "wired", "firmwareVersion": d.fw, "status": status, "authorized": true,
			"wanInterfaceId": map[bool]any{true: "eth0", false: nil}[d.role == "router"], "site": d.site, "vendor": "Ubiquiti"}}
}

func (s *Server) devices() []obj {
	north, south := site("Tower North"), site("Tower South")
	var routerPorts, switchPorts []obj
	for i := range 6 {
		routerPorts = append(routerPorts, s.port(1, i, fmt.Sprintf("eth%d", i), "eth", i < 3, 240e6/float64(i+1)))
	}
	routerPorts[0]["addresses"] = []obj{{"cidr": "198.51.100.2/30"}}
	routerPorts[0]["identification"].(obj)["description"] = "Upstream"
	routerPorts[1]["addresses"] = []obj{{"cidr": "10.20.0.1/24"}}
	for i := range 8 {
		p := s.port(2, i, fmt.Sprintf("eth%d", i), "eth", i < 5, 30e6)
		if i > 0 && i < 5 {
			p["statistics"].(obj)["poePower"] = 6.4 + float64(i)/10
		}
		switchPorts = append(switchPorts, p)
	}
	radio := func(n int, rate float64) []obj {
		return []obj{s.port(n, 0, "eth0", "eth", true, rate), s.port(n, 1, "ath0", "wlan", true, rate)}
	}
	link := func(signal int) obj {
		return obj{"frequency": 60480, "channelWidth": 2160, "transmitPower": 38, "signal": signal, "distance": 4210, "downlinkCapacity": 1950e6, "uplinkCapacity": 1850e6, "temperature": 41}
	}
	apPorts := radio(3, 95e6)
	stations := []obj{{"mac": "18:e8:29:aa:00:01", "name": "old-nanostation", "model": "NanoStation M5", "ipAddress": "10.20.1.250", "rxSignal": -74, "connected": true}}
	all := []obj{
		s.device(spec{n: 1, name: "gw-north", typ: "uispr", role: "router", model: "UISP-R-Pro", title: "UISP Router Pro", site: north, ip: "10.20.0.1", fw: "2.2.1", latest: "2.3.0", over: obj{"temperature": 52}, ports: routerPorts}),
		s.device(spec{n: 2, name: "sw-north", typ: "uisps", role: "switch", model: "UISP-S-Pro", title: "UISP Switch Pro", site: north, ip: "10.20.0.2", fw: "2.2.1", latest: "2.2.1", ports: switchPorts}),
		s.device(spec{n: 4, name: "link-north", typ: "airFiber", role: "ap", model: "AF60-LR", title: "airFiber 60 LR", site: north, ip: "10.20.0.4", fw: "2.6.2", latest: "2.6.2", over: link(-52), ports: radio(4, 180e6), attrs: obj{"ssid": "bridge-60"}}),
		s.device(spec{n: 5, name: "link-south", typ: "airFiber", role: "station", model: "AF60-LR", title: "airFiber 60 LR", site: south, ip: "10.20.0.5", fw: "2.6.2", latest: "2.6.2", over: link(-53), ports: radio(5, 180e6),
			attrs: obj{"ssid": "bridge-60", "apDevice": obj{"id": LinkNorth, "name": "link-north"}}}),
		s.device(spec{n: 6, name: "olt-south", typ: "olt", role: "gpon", model: "UF-OLT", title: "UFiber OLT", site: south, ip: "10.20.0.6", fw: "4.5.1", latest: "4.5.1", ports: []obj{s.port(6, 0, "pon1", "pon", true, 60e6), s.port(6, 1, "sfp+1", "sfp", true, 60e6)}}),
		s.device(spec{n: 7, name: "power-south", typ: "uispp", role: "ups", model: "UISP-P-Pro", title: "UISP Power Pro", site: south, ip: "10.20.0.7", fw: "1.4.0", latest: "1.4.0", over: obj{"voltage": 54.3, "batteryCapacity": 96, "runningOnBattery": false}}),
	}
	for i := range s.Customers {
		n := 101 + i
		name, signal := fmt.Sprintf("Home %03d", i+1), -58-i%17
		all = append(all, s.device(spec{n: n, name: name, typ: "airMax", role: "station", model: "LBE-5AC-Gen2", title: "LiteBeam 5AC Gen2", site: home(fmt.Sprintf("Customer %03d", i+1), "Tower North"),
			ip: fmt.Sprintf("10.20.%d.%d", 1+i/200, 10+i%200), fw: "8.7.11", latest: "8.7.14", ports: radio(n, 4e6),
			over:  obj{"frequency": 5600, "channelWidth": 40, "transmitPower": 23, "signal": signal, "distance": 700 + 90*i, "downlinkCapacity": 210e6, "uplinkCapacity": 160e6},
			attrs: obj{"ssid": "north-5g", "apDevice": obj{"id": AP, "name": "ap-north"}}}))
		if s.lost[ID(n)].IsZero() {
			stations = append(stations, obj{"mac": mac(n), "name": name, "model": "LiteBeam 5AC Gen2", "rxSignal": signal, "connected": true})
		}
	}
	apPorts[1]["stations"] = stations
	all = append(all, s.device(spec{n: 3, name: "ap-north", typ: "airMax", role: "ap", model: "LAP-120", title: "LiteAP 5AC", site: north, ip: "10.20.0.3", fw: "8.7.11", latest: "8.7.14", ports: apPorts, attrs: obj{"ssid": "north-5g"},
		over: obj{"frequency": 5600, "channelWidth": 40, "transmitPower": 27, "signal": -58, "stationsCount": len(stations), "downlinkCapacity": 320e6, "uplinkCapacity": 240e6}}))
	// Little is known of a device UISP only pings, and fields may be null altogether.
	all = append(all, obj{"identification": obj{"id": Mail, "name": "mail", "type": "blackBox", "role": "server", "mac": nil, "model": "blackbox", "authorized": true, "status": "active", "site": south},
		"ipAddress": "10.20.0.25", "overview": obj{"status": "active", "uptime": nil}, "interfaces": nil, "firmware": nil, "attributes": nil, "meta": nil})
	all = append(all, obj{"identification": obj{"id": Found, "name": "ubnt", "type": "airMax", "role": "station", "mac": mac(9), "model": "LBE-5AC-Gen2", "authorized": false, "status": "unauthorized", "site": nil},
		"ipAddress": "10.20.0.90", "overview": obj{"status": "unauthorized"}})
	out := []obj{}
	for _, d := range all {
		if !s.removed[d["identification"].(obj)["id"].(string)] {
			out = append(out, d)
		}
	}
	return out
}

func (s *Server) links() []obj {
	end := func(id, name, port string) obj {
		return obj{"device": obj{"identification": obj{"id": id, "name": name}}, "site": obj{"identification": obj{"id": "s", "name": "Tower"}}, "interface": obj{"identification": obj{"name": port}}}
	}
	l := []obj{
		{"id": "l1", "type": "ethernet", "from": end(Router, "gw-north", "eth1"), "to": end(Switch, "sw-north", "eth0")},
		{"id": "l2", "type": "ethernet", "from": end(Switch, "sw-north", "eth1"), "to": end(AP, "ap-north", "eth0")},
		{"id": "l3", "type": "ethernet", "from": end(LinkNorth, "link-north", "eth0"), "to": end(Switch, "sw-north", "eth2")},
		{"id": "l4", "type": "wireless", "from": end(LinkNorth, "link-north", "ath0"), "to": end(LinkSouth, "link-south", "ath0")},
	}
	for i := range s.Customers {
		l = append(l, obj{"id": fmt.Sprintf("c%d", i), "type": "wireless", "from": end(AP, "ap-north", "ath0"), "to": end(ID(101+i), fmt.Sprintf("Home %03d", i+1), "ath0")})
	}
	return l
}
