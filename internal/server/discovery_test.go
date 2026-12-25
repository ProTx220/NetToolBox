package server

import (
	"encoding/json"
	"net"
	"testing"

	"nettoolbox/internal/discovery"
	_ "nettoolbox/internal/drivers/airos"
	_ "nettoolbox/internal/drivers/routeros"
	_ "nettoolbox/internal/drivers/snmp"
	"nettoolbox/internal/snmp/snmptest"
	"nettoolbox/internal/users"
)

func TestDiscovery(t *testing.T) {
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
		return discovery.Device{MAC: "48:A9:8A:10:00:02", Identity: "core", IPv4: "192.0.2.1"}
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
	admin.call("POST", "/api/v1/devices", `{"driver":"airos","name":"Roof","host":"https://192.0.2.5:8443","config":{"username":"ubnt"},"secrets":{"password":"x"}}`, 201)
	admin.call("POST", "/api/v1/devices", `{"driver":"routeros","name":"Core","host":"192.0.2.1","config":{"username":"admin"},"secrets":{"password":"x"}}`, 201)
	op.call("GET", "/api/v1/discovery?wait=1", "", 403)
	admin.call("POST", "/api/v1/devices", `{"driver":"snmp","name":"Rack","host":"127.0.0.1","config":{"version":"v3","username":"u","auth":"SHA"},"secrets":{}}`, 400)
	admin.call("POST", "/api/v1/devices", `{"driver":"snmp","name":"Rack","host":"127.0.0.1","config":{"version":"v4"},"secrets":{"community":"x"}}`, 400)
	admin.call("POST", "/api/v1/devices", `{"driver":"snmp","name":"Rack","host":"`+sw.LocalAddr().String()+`","config":{},"secrets":{"community":"x"}}`, 201)

	var a struct {
		Devices []struct{ Identity, Vendor, Family, Driver, Known string }
	}
	b := admin.call("GET", "/api/v1/discovery?wait=1", "", 200)
	if err := json.Unmarshal([]byte(b), &a); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{} // the network this test runs in may have more of them
	for _, d := range a.Devices {
		is := ""
		if d.Known != "" {
			is = " known"
		}
		seen[d.Identity] = d.Vendor + " " + d.Family + " " + d.Driver + is
	}
	for name, want := range map[string]string{"core": "MikroTik  routeros known", "roof": "Ubiquiti airos airos known", "ap": "Ubiquiti unifi ", "udm": "Ubiquiti console unifi", "rack": "Cisco  snmp known"} {
		if seen[name] != want {
			t.Errorf("%s: %q, want %q", name, seen[name], want)
		}
	}
}
