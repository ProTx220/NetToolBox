package snmptest

import (
	"fmt"
	"maps"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nettoolbox/internal/snmp"
)

type objects = map[string]snmp.Value

func hw(s string) []byte { m, _ := net.ParseMAC(s); return m }

func dotted(b []byte) string {
	p := make([]string, len(b))
	for i, c := range b {
		p[i] = strconv.Itoa(int(c))
	}
	return strings.Join(p, ".")
}

// Device is a pretend one whose counters go on.
type Device struct {
	since atomic.Int64
	base  objects
	live  func(up time.Duration, out objects)

	mu    sync.Mutex
	links map[string]bool // ports that were changed: row of the table -> up
}

// Link takes a port down or up.
func (d *Device) Link(row string, up bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.links == nil {
		d.links = map[string]bool{}
	}
	d.links[row] = up
}

// Row is where the n-th port stands in the table of ports.
func (d *Device) Row(n int) string {
	if row := strconv.Itoa(10100 + n); d.base["1.3.6.1.2.1.2.2.1.1."+row].Exists() {
		return row
	}
	return strconv.Itoa(n)
}

func (d *Device) Objects() objects {
	up := time.Since(time.Unix(0, d.since.Load()))
	out := maps.Clone(d.base)
	out["1.3.6.1.2.1.1.3.0"] = Ticks(up)
	d.live(up, out)
	d.mu.Lock()
	defer d.mu.Unlock()
	for row, up := range d.links {
		out["1.3.6.1.2.1.2.2.1.8."+row] = Int(map[bool]int{true: 1, false: 2}[up])
	}
	return out
}

// Boot starts it anew: ago is how long it has been running.
func (d *Device) Boot(ago time.Duration) { d.since.Store(time.Now().Add(-ago).UnixNano()) }

func system(descr, oid, name, location string) objects {
	return objects{"1.3.6.1.2.1.1.1.0": Text(descr), "1.3.6.1.2.1.1.2.0": OID(oid), "1.3.6.1.2.1.1.4.0": Text("noc@example.com"),
		"1.3.6.1.2.1.1.5.0": Text(name), "1.3.6.1.2.1.1.6.0": Text(location), "1.3.6.1.2.1.1.7.0": Int(6)}
}

func (o named) port(i, kind int, descr, name, alias, mac string, mbps uint64, up bool) {
	const t, x = "1.3.6.1.2.1.2.2.1.", "1.3.6.1.2.1.31.1.1.1."
	n := "." + strconv.Itoa(i)
	state := 2
	if up {
		state = 1
	}
	o[t+"1"+n], o[t+"2"+n], o[t+"3"+n], o[t+"5"+n] = Int(i), Text(descr), Int(kind), Gauge(min(mbps*1_000_000, 1<<32-1))
	o[t+"6"+n], o[t+"7"+n], o[t+"8"+n] = Raw(hw(mac)...), Int(1), Int(state)
	if name != "" {
		o[x+"1"+n], o[x+"15"+n], o[x+"18"+n] = Text(name), Gauge(mbps), Text(alias)
	}
}

type named map[string]snmp.Value

// Peer is a device next to the switch.
type Peer struct {
	Port                       int
	Name, MAC, Remote, Address string
	About                      string
	Caps                       byte
	CDP                        bool
}

// Switch is a 24-port switch with two uplinks: 64-bit counters, LLDP, CDP, a MAC table and a serial number.
func Switch(name, address string, peers ...Peer) *Device {
	o := named(system("Cisco IOS Software, C2960X Software (C2960X-UNIVERSALK9-M), Version 15.2(7)E10, RELEASE SOFTWARE (fc1)\r\nCopyright (c) 1986-2024 by Cisco Systems, Inc.",
		"1.3.6.1.4.1.9.1.1208", name, "Server room, rack 2"))
	mac := func(n int) string { return fmt.Sprintf("00:1b:54:aa:%02x:%02x", len(name), n) }
	o["1.3.6.1.2.1.17.1.1.0"] = Raw(hw(mac(0))...)
	busy := map[int]uint64{1: 90, 2: 12, 5: 3, 7: 1, 25: 160}
	label := map[int]string{1: "Router", 2: "AP hall", 5: "Printer", 7: "Camera gate", 25: "Uplink to core"}
	for i := 1; i <= 26; i++ {
		n, d, speed := fmt.Sprintf("Gi1/0/%d", i), fmt.Sprintf("GigabitEthernet1/0/%d", i), uint64(1000)
		if i > 24 {
			n, d, speed = fmt.Sprintf("Te1/0/%d", i-24), fmt.Sprintf("TenGigabitEthernet1/0/%d", i-24), 10000
		}
		o.port(10100+i, 6, d, n, label[i], mac(i), speed, busy[i] > 0)
		o[fmt.Sprintf("1.3.6.1.2.1.17.1.4.1.2.%d", i)] = Int(10100 + i)
		o[fmt.Sprintf("1.0.8802.1.1.2.1.3.7.1.2.%d", i)] = Int(5)
		o[fmt.Sprintf("1.0.8802.1.1.2.1.3.7.1.3.%d", i)] = Text(n)
		o[fmt.Sprintf("1.0.8802.1.1.2.1.3.7.1.4.%d", i)] = Text(d)
	}
	o.port(1, 53, "Vlan1", "Vl1", "Management", mac(0), 1000, true)
	o["1.3.6.1.2.1.4.20.1.2."+address], o["1.3.6.1.2.1.4.20.1.3."+address] = Int(1), IP("255.255.255.0")
	gw := address[:strings.LastIndex(address, ".")] + ".1"
	o["1.3.6.1.2.1.4.24.4.1.4.0.0.0.0.0.0.0.0.0."+gw] = IP(gw)
	o["1.3.6.1.2.1.4.22.1.2.1."+gw], o["1.3.6.1.2.1.4.22.1.4.1."+gw] = Raw(hw("48:a9:8a:00:00:01")...), Int(3)
	host := func(vlan, port int, m string) {
		o[fmt.Sprintf("1.3.6.1.2.1.17.7.1.2.2.1.2.%d.%s", vlan, dotted(hw(m)))] = Int(port)
		o[fmt.Sprintf("1.3.6.1.2.1.17.7.1.2.2.1.3.%d.%s", vlan, dotted(hw(m)))] = Int(3)
	}
	host(1, 1, "48:a9:8a:00:00:01")
	host(10, 1, "48:a9:8a:00:00:01") // the same router in another VLAN
	host(10, 5, "00:80:77:31:01:07")
	host(20, 7, "bc:ad:28:10:20:30")
	o["1.3.6.1.2.1.17.7.1.2.2.1.2.1."+dotted(hw(mac(0)))], o["1.3.6.1.2.1.17.7.1.2.2.1.3.1."+dotted(hw(mac(0)))] = Int(0), Int(4)

	const e = "1.3.6.1.2.1.47.1.1.1.1."
	for i, c := range map[int][]string{1: {"3", "WS-C2960X-24TS-L", "FOC2041X0AB", "15.2(7)E10", "WS-C2960X-24TS-L"},
		1006: {"8", "Hotspot Temperature Sensor", "", "", "Inlet"}, 1050: {"8", "GigabitEthernet1/1/1 Transceiver Temperature Sensor", "", "", "SFP"}} {
		n := strconv.Itoa(i)
		k, _ := strconv.Atoi(c[0])
		o[e+"5."+n], o[e+"2."+n], o[e+"11."+n], o[e+"10."+n], o[e+"13."+n], o[e+"7."+n] = Int(k), Text(c[1]), Text(c[2]), Text(c[3]), Text(c[4]), Text(c[1])
	}
	const s = "1.3.6.1.2.1.99.1.1.1."
	for i, t := range map[int]int{1006: 415, 1050: 633} {
		n := strconv.Itoa(i)
		o[s+"1."+n], o[s+"2."+n], o[s+"3."+n], o[s+"4."+n], o[s+"5."+n] = Int(8), Int(9), Int(1), Int(t), Int(1)
	}
	o["1.3.6.1.4.1.9.9.48.1.1.1.5.1"], o["1.3.6.1.4.1.9.9.48.1.1.1.6.1"] = Gauge(96<<20), Gauge(160<<20)

	o["1.0.8802.1.1.2.1.3.1.0"], o["1.0.8802.1.1.2.1.3.2.0"] = Int(4), Raw(hw(mac(0))...)
	const r, cdp = "1.0.8802.1.1.2.1.4.1.1.", "1.3.6.1.4.1.9.9.23.1.2.1.1."
	for k, p := range peers {
		n := fmt.Sprintf(".1200.%d.%d", p.Port, k+1)
		o[r+"4"+n], o[r+"5"+n], o[r+"6"+n], o[r+"7"+n] = Int(4), Raw(hw(p.MAC)...), Int(5), Text(p.Remote)
		o[r+"8"+n], o[r+"9"+n], o[r+"10"+n], o[r+"12"+n] = Text(""), Text(p.Name), Text(p.About), Raw(p.Caps)
		if p.Address != "" {
			o["1.0.8802.1.1.2.1.4.2.1.3"+n+".1.4."+p.Address] = Int(2)
		}
		if p.CDP {
			c := fmt.Sprintf(".%d.%d", 10100+p.Port, k+1)
			o[cdp+"4"+c], o[cdp+"5"+c], o[cdp+"6"+c] = Raw(net.ParseIP(p.Address).To4()...), Text("Version 7.24.5 (stable)"), Text(p.Name+".example.com")
			o[cdp+"7"+c], o[cdp+"8"+c] = Text(p.Remote), Text("MikroTik")
		}
	}

	d := &Device{base: o, live: func(up time.Duration, out objects) {
		sec := uint64(up / time.Second)
		for i := 1; i <= 26; i++ {
			n := strconv.Itoa(10100 + i)
			rx, tx := busy[i]*125_000*sec, busy[i]*31_000*sec
			out["1.3.6.1.2.1.2.2.1.10."+n], out["1.3.6.1.2.1.2.2.1.16."+n] = Count32(rx), Count32(tx)
			out["1.3.6.1.2.1.31.1.1.1.6."+n], out["1.3.6.1.2.1.31.1.1.1.10."+n] = Count64(rx), Count64(tx)
		}
		out["1.3.6.1.4.1.9.9.109.1.1.1.1.7.1"] = Gauge(18 + sec/7%9)
	}}
	d.Boot(41 * 24 * time.Hour)
	return d
}

// Host is a Linux server with net-snmp.
func Host(name, address string) *Device {
	o := named(system("Linux "+name+" 6.12.31-amd64 #1 SMP PREEMPT_DYNAMIC Debian 6.12.31-1 (2025-05-28) x86_64", "1.3.6.1.4.1.8072.3.2.10", name, "Unknown"))
	o.port(1, 24, "lo", "lo", "", "", 10, true)
	o.port(2, 6, "Intel Corporation I350", "eno1", "", "ac:1f:6b:00:10:20", 1000, true)
	o["1.3.6.1.2.1.4.20.1.2.127.0.0.1"], o["1.3.6.1.2.1.4.20.1.3.127.0.0.1"] = Int(1), IP("255.0.0.0")
	o["1.3.6.1.2.1.4.20.1.2."+address], o["1.3.6.1.2.1.4.20.1.3."+address] = Int(2), IP("255.255.255.0")
	v6 := dotted(net.ParseIP("2001:db8::20"))
	o["1.3.6.1.2.1.4.34.1.3.2.16."+v6] = Int(2)
	o["1.3.6.1.2.1.4.34.1.5.2.16."+v6] = OID("1.3.6.1.2.1.4.32.1.5.2.2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.0.64")
	gw := address[:strings.LastIndex(address, ".")] + ".1"
	o["1.3.6.1.2.1.4.24.7.1.7.1.4.0.0.0.0.0.2.0.0.1.4."+gw] = Int(2)
	o["1.3.6.1.2.1.4.22.1.2.2."+gw], o["1.3.6.1.2.1.4.22.1.4.2."+gw] = Raw(hw("48:a9:8a:00:00:01")...), Int(3)
	const st = "1.3.6.1.2.1.25.2.3.1."
	for i, c := range map[int][]string{1: {"2", "Physical memory"}, 6: {"1", "Memory buffers"}, 7: {"1", "Cached memory"}, 31: {"4", "/"}} {
		n := strconv.Itoa(i)
		o[st+"2."+n], o[st+"3."+n], o[st+"4."+n] = OID("1.3.6.1.2.1.25.2.1."+c[0]), Text(c[1]), Int(1024)
	}
	o[st+"5.1"], o[st+"5.6"], o[st+"5.7"], o[st+"5.31"] = Int(16<<20), Int(16<<20), Int(8<<20), Int(400<<20)
	o[st+"6.1"], o[st+"6.6"], o[st+"6.7"], o[st+"6.31"] = Int(14<<20), Int(1<<20), Int(8<<20), Int(100<<20)
	o["1.3.6.1.4.1.2021.4.5.0"], o["1.3.6.1.4.1.2021.4.6.0"], o["1.3.6.1.4.1.2021.4.14.0"], o["1.3.6.1.4.1.2021.4.15.0"] = Int(16<<20), Int(2<<20), Int(1<<20), Int(8<<20)
	d := &Device{base: o, live: func(up time.Duration, out objects) {
		sec := uint64(up / time.Second)
		out["1.3.6.1.2.1.25.1.1.0"] = Ticks(up + 100*24*time.Hour) // the daemon was restarted later
		for i := range 4 {
			out[fmt.Sprintf("1.3.6.1.2.1.25.3.3.1.2.%d", 196608+i)] = Int(int(sec/5)%20 + 5*i)
		}
		for i, l := range []string{"0.42", "0.38", "0.31"} {
			out[fmt.Sprintf("1.3.6.1.4.1.2021.10.1.3.%d", i+1)] = Text(l)
		}
		out["1.3.6.1.4.1.2021.11.11.0"] = Int(91)
		out["1.3.6.1.2.1.31.1.1.1.6.2"], out["1.3.6.1.2.1.31.1.1.1.10.2"] = Count64(2_400_000*sec), Count64(700_000*sec)
		out["1.3.6.1.2.1.31.1.1.1.6.1"], out["1.3.6.1.2.1.31.1.1.1.10.1"] = Count64(1000*sec), Count64(1000*sec)
	}}
	d.Boot(3 * time.Hour)
	return d
}

// Printer is an old one: v1, 32-bit counters, hardly any tables.
func Printer(name string) *Device {
	o := named(system("Brother NC-8300h, Firmware Ver.1.12  (13.10.21),MID 84U-F75", "1.3.6.1.4.1.2435.2.3.9.1", name, ""))
	o.port(1, 6, "Brother NC-8300h Network\x00", "", "", "00:80:77:31:01:07", 100, true)
	d := &Device{base: o, live: func(up time.Duration, out objects) {
		sec := uint64(up / time.Second)
		out["1.3.6.1.2.1.2.2.1.10.1"], out["1.3.6.1.2.1.2.2.1.16.1"] = Count32(4_000_000_000+900*sec), Count32(120*sec)
	}}
	d.Boot(26 * time.Hour)
	return d
}
