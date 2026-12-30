package server

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/discovery"
	_ "nettoolbox/internal/drivers/airos"
	_ "nettoolbox/internal/drivers/routeros"
	_ "nettoolbox/internal/drivers/snmp"
	"nettoolbox/internal/snmp/snmptest"
	"nettoolbox/internal/users"
)

func TestInbox(t *testing.T) {
	listen := func(env string) net.PacketConn {
		c, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		t.Setenv(env, c.LocalAddr().String())
		return c
	}
	go discovery.Respond(listen("NTB_MNDP_TARGETS"), func() discovery.Device {
		return discovery.Device{MAC: "48:A9:8A:10:00:02", Identity: "core", IPv4: "192.0.2.1", Version: "7.24.5 (stable) 2026-09-29 14:21:27"}
	})
	go discovery.RespondUbiquiti(listen("NTB_UBNT_TARGETS"), func() []discovery.Device {
		return []discovery.Device{
			{MAC: "80:2A:A8:64:A7:12", Identity: "roof", Image: "WA.v8.7.17", IPv4: "192.0.2.5"},
			{MAC: "74:AC:B9:00:02:01", Identity: "ap", Image: "BZ.mt7622.v6.6.77", IPv4: "192.0.2.6"},
			{MAC: "74:AC:B9:00:02:02", Identity: "udm", Platform: "UDMPRO", IPv4: "192.0.2.1"}, // the address of the MikroTik
		}
	})
	t.Setenv("NTB_SNMP_SCAN", "off") // not every address of the network this runs in
	sw := listen("NTB_SNMP_TARGETS")
	go (&snmptest.Agent{Community: "public", Objects: snmptest.Switch("rack", "192.0.2.9").Objects}).Serve(sw)
	s := newSite(t)
	admin, op := s.member(users.User{Name: "Anna", Role: admin}), s.member(users.User{Name: "Oleg", Role: operator})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.s.opt.Inbox.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	op.call("GET", "/api/v1/inbox", "", 403)
	op.call("POST", "/api/v1/inbox/search", "", 403)
	type item struct {
		ID, Name, Vendor, Family, Driver, Version, By string
		Ignored                                       bool
	}
	var o struct {
		Items    []item
		Busy     bool
		Every    int
		Known    int
		Networks []string
	}
	read := func() map[string]item {
		t.Helper()
		o.Items = nil
		if err := json.Unmarshal([]byte(admin.call("GET", "/api/v1/inbox", "", 200)), &o); err != nil {
			t.Fatal(err)
		}
		out := map[string]item{}
		for _, x := range o.Items { // the network this test runs in may have more of them
			out[x.Name] = x
		}
		return out
	}
	admin.call("POST", "/api/v1/inbox/search", "", 202)
	admin.call("POST", "/api/v1/inbox/search", "", 409)
	var list map[string]item
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if list = read(); !o.Busy {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the search does not end")
		}
	}
	for name, want := range map[string]string{"core": "MikroTik  routeros", "roof": "Ubiquiti airos airos", "ap": "Ubiquiti unifi ", "udm": "Ubiquiti console unifi", "rack": "Cisco  snmp"} {
		if d, ok := list[name]; !ok || d.Vendor+" "+d.Family+" "+d.Driver != want {
			t.Errorf("%s: %+v, want %q", name, d, want)
		}
	}
	if v := list["core"].Version; v != "7.24.5 (stable)" {
		t.Error(v)
	}

	// Who is added is not new any more.
	admin.call("POST", "/api/v1/devices", `{"driver":"airos","name":"Roof","host":"https://192.0.2.5:8443","config":{"username":"ubnt"},"secrets":{"password":"x"}}`, 201)
	admin.call("POST", "/api/v1/devices", `{"driver":"routeros","name":"Core","host":"192.0.2.1","config":{"username":"admin"},"secrets":{"password":"x"}}`, 201)
	admin.call("POST", "/api/v1/devices", `{"driver":"snmp","name":"Rack","host":"127.0.0.1","config":{"version":"v3","username":"u","auth":"SHA"},"secrets":{}}`, 400)
	admin.call("POST", "/api/v1/devices", `{"driver":"snmp","name":"Rack","host":"127.0.0.1","config":{"version":"v4"},"secrets":{"community":"x"}}`, 400)
	admin.call("POST", "/api/v1/devices", `{"driver":"snmp","name":"Rack","host":"`+sw.LocalAddr().String()+`","config":{},"secrets":{"community":"x"}}`, 201)
	list = read()
	for name, want := range map[string]bool{"core": false, "roof": false, "rack": false, "ap": true, "udm": true} {
		if _, ok := list[name]; ok != want {
			t.Errorf("%s is shown: %v", name, ok)
		}
	}

	ids := func(id string, on string) string { return `{"ids":["` + id + `"],"on":` + on + `}` }
	op.call("PUT", "/api/v1/inbox/ignored", ids(list["ap"].ID, "true"), 403)
	admin.call("PUT", "/api/v1/inbox/ignored", ids("nobody", "true"), 404)
	admin.call("PUT", "/api/v1/inbox/ignored", ids(list["ap"].ID, "true"), 204)
	if x := read()["ap"]; !x.Ignored || x.By != "Anna" {
		t.Errorf("%+v", x)
	}
	op.call("PUT", "/api/v1/inbox/settings", `{"every":6}`, 403)
	for _, bad := range []string{`{"every":-1}`, `{"every":169}`, `{"every":6,"networks":["10.0.0.0/8"]}`, `{"every":6,"networks":["here"]}`} {
		admin.call("PUT", "/api/v1/inbox/settings", bad, 400)
	}
	admin.call("PUT", "/api/v1/inbox/settings", `{"every":6,"networks":[" 192.0.2.0/30 ",""],"snmp":true}`, 204)
	if read(); o.Every != 6 || strings.Join(o.Networks, ",") != "192.0.2.0/30" {
		t.Errorf("%+v", o)
	}
	if log := admin.call("GET", "/api/v1/audit", "", 200); !strings.Contains(log, "Changed the search for devices") || !strings.Contains(log, "every 6 h") || !strings.Contains(log, "1 ignored") {
		t.Error(log)
	}
}
