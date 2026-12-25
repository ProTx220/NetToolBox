package snmp

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
	proto "nettoolbox/internal/snmp"
	"nettoolbox/internal/snmp/snmptest"
)

var bg = context.Background()

func open(t *testing.T, a *snmptest.Agent, version string) *session {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go a.Serve(pc)
	x, err := Driver{}.Open(driver.Target{Host: pc.LocalAddr().String(),
		Config:  map[string]any{"version": version, "username": "u", "auth": "SHA-256", "priv": "AES"},
		Secrets: map[string]string{"community": "c", "authPassword": "password 1", "privPassword": "password 2"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	return x.(*session)
}

func find(l []model.Interface, id string) model.Interface {
	if i := slices.IndexFunc(l, func(x model.Interface) bool { return x.ID == id }); i >= 0 {
		return l[i]
	}
	return model.Interface{}
}

func near(p *float64, want float64) bool { return p != nil && *p > want-0.6 && *p < want+0.6 }

func TestSwitch(t *testing.T) {
	d := snmptest.Switch("sw", "10.0.0.2",
		snmptest.Peer{Port: 1, Name: "gw", MAC: "48:A9:8A:00:00:01", Remote: "ether2", Address: "10.0.0.1", About: "RouterOS", Caps: 0x28, CDP: true},
		snmptest.Peer{Port: 25, Name: "core", MAC: "00:11:22:33:44:55", Remote: "Te1/1", Caps: 0x20})
	for _, version := range []string{"v2c", "v3", "v1"} {
		a := &snmptest.Agent{Community: "c", Objects: d.Objects, Users: []proto.Security{{User: "u", Auth: "SHA-256", AuthPassword: "password 1", Priv: "AES", PrivPassword: "password 2"}}}
		s := open(t, a, version)
		f, err := s.Facts(bg)
		if err != nil {
			t.Fatal(version, err)
		}
		if f.Vendor != "Cisco" || f.Model != "WS-C2960X-24TS-L" || f.Serial != "FOC2041X0AB" || f.Firmware != "15.2(7)E10" || f.Hostname != "sw" ||
			f.MAC != "00:1b:54:aa:02:00" || f.Gateway != "10.0.0.1" || f.Extra["Location"] != "Server room, rack 2" {
			t.Errorf("%s: %+v", version, f)
		}
		h, err := s.Health(bg)
		if err != nil || h.UptimeSec < 41*86400 || h.CPUPct == nil || *h.CPUPct < 18 || !near(h.MemPct, 37.5) || !near(h.MemTotalMB, 256) || !near(h.TempC, 41.5) {
			t.Errorf("%s: %v %+v", version, err, h)
		}
		l, err := s.Interfaces(bg)
		if err != nil || len(l) != 27 {
			t.Fatal(version, err, len(l))
		}
		one, ten, off := find(l, "Gi1/0/1"), find(l, "Te1/0/1"), find(l, "Gi1/0/3")
		if !one.Up || one.Name != "Router" || one.Type != "ether" || one.SpeedMbps != 1000 || off.Up || off.SpeedMbps != 0 || off.Name != "Gi1/0/3" || ten.SpeedMbps != 10000 && version != "v1" {
			t.Errorf("%s: %+v %+v %+v", version, one, ten, off)
		}
		// Without 64-bit counters a fast port cannot be counted.
		if old := version == "v1"; one.RxBytes == 0 || old != (one.RxBytes < 1<<32) || ten.Uncounted != old {
			t.Errorf("%s: %+v %+v", version, one, ten)
		}
		if vl := find(l, "Vl1"); !slices.Equal(vl.Addrs, []string{"10.0.0.2/24"}) {
			t.Errorf("%s: %+v", version, vl)
		}

		n, err := s.Neighbors(bg)
		if err != nil || len(n) != 2 {
			t.Fatal(version, err, n)
		}
		if g := n[0]; g.Interface != "Gi1/0/1" || g.RemotePort != "ether2" || g.MAC != "48:A9:8A:00:00:01" || g.Address != "10.0.0.1" || g.Identity != "gw" ||
			g.Caps != "bridge,router" || g.Platform != "MikroTik" || g.Version != "7.24.5" || !slices.Equal(g.Protocols, []string{"lldp", "cdp"}) {
			t.Errorf("%s: %+v", version, g)
		}
		if n[1].Interface != "Te1/0/1" || n[1].Caps != "bridge" {
			t.Errorf("%s: %+v", version, n[1])
		}
		c, err := s.Clients(bg)
		if err != nil || len(c) != 3 {
			t.Fatal(version, err, c)
		}
		if g := c[0]; g.MAC != "48:a9:8a:00:00:01" || g.IP != "10.0.0.1" || g.Interface != "Gi1/0/1" || g.State != model.ClientOnline || len(g.Sources) != 2 {
			t.Errorf("%s: %+v", version, g)
		}
		if got := s.Lacks(bg); len(got) != 0 {
			t.Errorf("%s: lacks %v", version, got)
		}
	}
}

func TestHost(t *testing.T) {
	d := snmptest.Host("backup", "10.0.0.30")
	s := open(t, &snmptest.Agent{Community: "c", Objects: d.Objects}, "v2c")
	f, err := s.Facts(bg)
	if err != nil || f.Vendor != "Linux" || f.Model != "x86_64" || f.Kernel != "6.12.31-amd64" || f.CPUCount != 4 || f.Gateway != "10.0.0.1" || f.MAC != "ac:1f:6b:00:10:20" || f.Extra["Location"] != "" {
		t.Errorf("%v %+v", err, f)
	}
	h, err := s.Health(bg)
	if err != nil || h.UptimeSec < 100*86400 || !near(h.Load1, 0.42) || h.CPUPct == nil || !near(h.MemTotalMB, 16384) || !near(h.MemUsedMB, 5120) {
		t.Errorf("%v %+v", err, h)
	}
	l, err := s.Interfaces(bg)
	if e := find(l, "eno1"); err != nil || !slices.Equal(e.Addrs, []string{"10.0.0.30/24", "2001:db8::20/64"}) || find(l, "lo").Type != "loopback" {
		t.Errorf("%v %+v", err, l)
	}
	if got := s.Lacks(bg); !slices.Equal(got, []string{"neighbors"}) {
		t.Error(got)
	}

	// Without the tables of net-snmp the common ones say the same.
	plain := &snmptest.Agent{Community: "c", Objects: func() map[string]proto.Value {
		o := d.Objects()
		for k := range o {
			if strings.HasPrefix(k, "1.3.6.1.4.1.2021.") {
				delete(o, k)
			}
		}
		return o
	}}
	if h, err = open(t, plain, "v2c").Health(bg); err != nil || h.Load1 != nil || h.CPUPct == nil || !near(h.MemTotalMB, 16384) || !near(h.MemUsedMB, 5120) {
		t.Errorf("%v %+v", err, h)
	}
}

func TestPrinter(t *testing.T) {
	s := open(t, &snmptest.Agent{Community: "c", NoBulk: true, Objects: snmptest.Printer("BRN").Objects}, "v1")
	f, err := s.Facts(bg)
	if err != nil || f.Vendor != "Brother" || f.Model != "NC-8300h" || f.Firmware != "1.12" || f.MAC != "00:80:77:31:01:07" {
		t.Errorf("%v %+v", err, f)
	}
	l, err := s.Interfaces(bg)
	if err != nil || len(l) != 1 || l[0].ID != "Brother NC-8300h Network" || l[0].Uncounted || l[0].SpeedMbps != 100 {
		t.Errorf("%v %+v", err, l)
	}
	if h, err := s.Health(bg); err != nil || h.CPUPct != nil || h.MemPct != nil || h.TempC != nil {
		t.Errorf("%v %+v", err, h)
	}
	if got := s.Lacks(bg); len(got) != 2 {
		t.Error(got)
	}
}

func TestRestartAndRefusal(t *testing.T) {
	d := snmptest.Host("h", "10.0.0.3")
	a := &snmptest.Agent{Community: "c", Objects: d.Objects, Users: []proto.Security{{User: "other"}}}
	s := open(t, a, "v3")
	if _, err := s.Facts(bg); !errors.Is(err, driver.ErrAuth) {
		t.Error(err)
	}
	s = open(t, a, "v1")
	s.c.Close()
	a.Community = "changed"
	ctx, cancel := context.WithTimeout(bg, 300*time.Millisecond)
	defer cancel()
	if _, err := s.Health(ctx); err == nil {
		t.Error("answers to a wrong community")
	}
	nothing := &snmptest.Agent{Community: "c", Objects: func() map[string]proto.Value { return nil }}
	if _, err := open(t, nothing, "v2c").Health(bg); err == nil || errors.Is(err, driver.ErrUnreachable) {
		t.Error(err)
	}
}

func TestUptime(t *testing.T) {
	const day = 86400
	for _, x := range []struct{ sys, host, engine, want int64 }{
		{5 * day, 0, 0, 5 * day}, {day, 90 * day, day, 90 * day}, {5 * day, 0, 5 * day, 5 * day},
		{600*day - 1<<32/100, 0, 600 * day, 600 * day}, // the short counter began anew
		{day, 0, 900 * day, day},                       // the long one counts something else
	} {
		v := map[string]proto.Value{sysUpTime: {Type: proto.TimeTicks, Uint: uint64(x.sys * 100)}}
		if x.host > 0 {
			v[hrUptime] = proto.Value{Type: proto.TimeTicks, Uint: uint64(x.host * 100)}
		}
		if x.engine > 0 {
			v[engineTime] = proto.Value{Type: proto.Integer, Int: x.engine}
		}
		if got := uptime(v); got != x.want {
			t.Errorf("%+v: %d", x, got)
		}
	}
}

func TestWindows(t *testing.T) {
	a := proto.Describe("Hardware: Intel64 Family 6 Model 85 - Software: Windows Version 6.3 (Build 20348 Multiprocessor Free)", 311)
	if a.Vendor != "Microsoft" || a.Model != "Windows" || a.Version != "6.3 build 20348" {
		t.Errorf("%+v", a)
	}
}

func TestDescriptions(t *testing.T) {
	for _, x := range []struct{ descr, vendor, model, version string }{
		{"RouterOS CRS326-24G-2S+", "MikroTik", "CRS326-24G-2S+", ""},
		{"HP J9775A 2530-48G Switch, revision YA.16.02.0012, ROM YA.15.10 (/ws/swbuild)", "HP", "J9775A 2530-48G Switch", "YA.16.02.0012"},
		{"Cisco IOS Software, C2960 Software (C2960-LANBASEK9-M), Version 12.2(55)SE12, RELEASE SOFTWARE (fc2)", "Cisco", "C2960", "12.2(55)SE12"},
		{"Huawei Versatile Routing Platform Software VRP (R) software, Version 5.170 (S5720 V200R011C10SPC600)", "Huawei", "Versatile Routing Platform Software VRP (R) sof…", "5.170"},
		{"Juniper Networks, Inc. ex2300-24t Ethernet Switch, kernel JUNOS 20.4R3.8", "Juniper", "ex2300-24t", "20.4R3.8"},
		{"JetStream 24-Port Gigabit L2 Managed Switch with 4 SFP Slots", "TP-Link", "JetStream 24-Port Gigabit L2 Managed Switch wit…", ""},
	} {
		if m, v := proto.ModelIn(x.descr, x.vendor), proto.VersionIn(x.descr); m != x.model || v != x.version {
			t.Errorf("%q: %q %q", x.descr, m, v)
		}
	}
}
