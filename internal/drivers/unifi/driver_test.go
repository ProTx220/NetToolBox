package unifi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/unifi/unifitest"
	"nettoolbox/internal/model"
)

func open(t *testing.T, s *unifitest.Server, secrets map[string]string, user string) driver.ControllerSession {
	t.Helper()
	srv := httptest.NewTLSServer(s)
	t.Cleanup(srv.Close)
	sess, err := Driver{}.Open(driver.Target{Host: strings.TrimPrefix(srv.URL, "https://"), Config: map[string]any{"username": user}, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	return sess.(driver.ControllerSession)
}

func console(t *testing.T, s *unifitest.Server) driver.ControllerSession {
	s.User, s.Password = "admin", "pw"
	return open(t, s, map[string]string{"password": "pw"}, "admin")
}

var bg = context.Background()

func one(t *testing.T, c driver.ControllerSession, ref string) driver.Session {
	t.Helper()
	s, err := c.OpenManaged(ref)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWaysIn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		srv     *unifitest.Server
		user    string
		secrets map[string]string
		want    string // in the error; empty: gets in
		auth    bool
	}{
		{name: "console", srv: &unifitest.Server{User: "a", Password: "b"}, user: "a", secrets: map[string]string{"password": "b"}},
		{name: "network server", srv: &unifitest.Server{Classic: true, User: "a", Password: "b"}, user: "a", secrets: map[string]string{"password": "b"}},
		{name: "key", srv: &unifitest.Server{Key: "k"}, secrets: map[string]string{"apiKey": "k"}},
		{name: "wrong password", srv: &unifitest.Server{User: "a", Password: "b"}, user: "a", secrets: map[string]string{"password": "x"}, want: "wrong username or password", auth: true},
		{name: "wrong password, server", srv: &unifitest.Server{Classic: true, User: "a", Password: "b"}, user: "a", secrets: map[string]string{"password": "x"}, want: "wrong username or password", auth: true},
		{name: "wrong key", srv: &unifitest.Server{Key: "k"}, secrets: map[string]string{"apiKey": "x"}, want: "API key is not accepted", auth: true},
		{name: "second factor", srv: &unifitest.Server{User: "a", Password: "b", SecondFactor: true}, user: "a", secrets: map[string]string{"password": "b"}, want: "second factor", auth: true},
		{name: "second factor, server", srv: &unifitest.Server{Classic: true, User: "a", Password: "b", SecondFactor: true}, user: "a", secrets: map[string]string{"password": "b"}, want: "second factor", auth: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := open(t, tc.srv, tc.secrets, tc.user)
			f, err := c.Facts(bg)
			if tc.want == "" {
				if err != nil || f.Firmware != "9.4.19" {
					t.Fatalf("%+v, %v", f, err)
				}
				if model := map[bool]string{true: "UniFi Network Server", false: "UDM-Pro"}[tc.srv.Classic]; f.Model != model {
					t.Errorf("model %q", f.Model)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, driver.ErrAuth) != tc.auth {
				t.Fatalf("%v", err)
			}
			// A refused login is not repeated with every poll: UniFi would lock the account.
			before, _ := tc.srv.Count()
			c.Health(bg)
			if after, _ := tc.srv.Count(); after != before {
				t.Errorf("logged in %d times more", after-before)
			}
		})
	}
	if _, err := (Driver{}).Open(driver.Target{Host: "x", Config: map[string]any{"username": "a"}}); err == nil {
		t.Error("opened without a password or a key")
	}
}

func TestManaged(t *testing.T) {
	c := console(t, &unifitest.Server{})
	l, err := c.Managed(bg)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]driver.ManagedDevice{}
	for _, d := range l {
		by[d.Name] = d
	}
	if len(l) != 9 { // 6 at the office and 3 in the warehouse; the one not adopted is left out
		t.Errorf("%d devices", len(l))
	}
	if d := by["Hall AP"]; d.Ref != "default/"+unifitest.HallAP || d.Site != "Office" || d.Kind != "Access point" || d.Model != "U6-Pro" || d.State != model.StateOnline {
		t.Errorf("%+v", d)
	}
	if d := by["Ramp AP"]; d.Site != "Warehouse" || d.Model != "UNEW99" { // a model the list does not know
		t.Errorf("%+v", d)
	}
}

func TestAccessPoint(t *testing.T) {
	srv := &unifitest.Server{}
	s := one(t, console(t, srv), "default/"+unifitest.HallAP)
	h, err := s.Health(bg)
	if err != nil || h.UptimeSec < 3600 || h.CPUPct == nil || h.MemPct == nil || *h.MemPct != 41.3 {
		t.Errorf("%+v, %v", h, err)
	}
	f, _ := s.Facts(bg)
	if f.Address != "10.10.0.20" || f.Extra["Uplink"] != "Core switch, port 1" {
		t.Errorf("%+v", f)
	}
	r, _ := s.(driver.RadioLister).Radios(bg)
	if len(r) != 2 || r[0].Band != "2.4 GHz" || r[0].Channel != 1 || *r[0].TxPowerDBm != 17 || r[1].WidthMHz != 80 || r[1].Clients != 2 {
		t.Errorf("%+v", r)
	}
	i, _ := s.(driver.InterfaceLister).Interfaces(bg)
	if len(i) != 3 || i[0].ID != "eth0" || !i[0].Uplink || *i[0].RxBps != 90000.5*8 || i[1].ID != "Office, 2.4 GHz" || i[1].RxBps != nil || i[1].CountedAt.IsZero() {
		t.Errorf("%+v", i)
	}
	cl, _ := s.(driver.ClientLister).Clients(bg)
	if len(cl) != 3 || cl[0].Name != "Anna's phone" || cl[0].Interface != "Office, 2.4 GHz" || *cl[0].Signal != -48 {
		t.Errorf("%+v", cl)
	}
	n, _ := s.(driver.NeighborLister).Neighbors(bg)
	if len(n) != 1 || n[0].Identity != "Core switch" || n[0].RemotePort != "Port 1" || len(n[0].Protocols) != 2 {
		t.Errorf("%+v", n)
	}
}

func TestSwitchAndGateway(t *testing.T) {
	c := console(t, &unifitest.Server{})
	s := one(t, c, "default/"+unifitest.Core)
	i, err := s.(driver.InterfaceLister).Interfaces(bg)
	if err != nil || len(i) != 25 {
		t.Fatalf("%d ports, %v", len(i), err)
	}
	if p := i[6]; p.ID != "Port 7" || p.Name != "Camera yard" || *p.PoEWatts != 3.87 || p.SpeedMbps != 1000 {
		t.Errorf("%+v", p)
	}
	if p := i[24]; !p.Uplink || p.SpeedMbps != 10000 {
		t.Errorf("%+v", p)
	}
	cl, _ := s.(driver.ClientLister).Clients(bg)
	if len(cl) != 3 || cl[0].Interface != "Port 5" { // the phones are the access points' clients
		t.Errorf("%+v", cl)
	}
	n, _ := s.(driver.NeighborLister).Neighbors(bg)
	if len(n) != 3 || n[0].Identity != "Office gateway" || n[2].Identity != "printer-2" {
		t.Errorf("%+v", n)
	}
	g := one(t, c, "default/"+unifitest.Gateway)
	h, _ := g.Health(bg)
	if h.TempC == nil || *h.TempC != 58.2 {
		t.Errorf("%+v", h)
	}
	if f, _ := g.Facts(bg); f.Address != "10.10.0.1" {
		t.Errorf("a console is at %s", f.Address)
	}
	i, _ = g.(driver.InterfaceLister).Interfaces(bg)
	if len(i) != 4 || i[2].Name != "WAN" || len(i[2].Addrs) != 1 {
		t.Errorf("%+v", i)
	}
	if cl, _ := g.(driver.ClientLister).Clients(bg); len(cl) != 15 || !strings.Contains(cl[0].Interface, " · ") {
		t.Errorf("%d %+v", len(cl), cl[0])
	}
}

func TestStatesAndRestart(t *testing.T) {
	srv := &unifitest.Server{Report: time.Second, Away: 3 * time.Second}
	c := console(t, srv)
	hall := one(t, c, "default/"+unifitest.HallAP)
	core := one(t, c, "default/"+unifitest.Core)
	fresh := func() { c.(*controller).siteDevices("default").Drop() }

	srv.Lose(unifitest.Core, true)
	if _, err := core.Health(bg); driver.Classify(err) != model.StateOffline || !strings.Contains(err.Error(), "lost it") {
		t.Error(err)
	}
	srv.Remove(unifitest.Core)
	fresh()
	if _, err := core.Health(bg); driver.Classify(err) != model.StateError {
		t.Error(err)
	}
	if _, err := hall.Health(bg); err != nil {
		t.Error(err)
	}
	if err := hall.(driver.Rebooter).Reboot(bg); err != nil {
		t.Fatal(err)
	}
	if _, err := hall.Health(bg); driver.Classify(err) != model.StateOffline {
		t.Errorf("after a restart: %v", err)
	}
	if len(srv.Commands) != 1 || srv.Commands[0] != "restart "+unifitest.HallAP {
		t.Error(srv.Commands)
	}

	// The application stops: that says nothing about the devices.
	srv.Stop(true)
	fresh()
	if _, err := hall.Health(bg); driver.Classify(err) != model.StateNoController || !strings.Contains(err.Error(), "not running") {
		t.Error(err)
	}
}

// A session that ran out is renewed once, whoever notices it first; and one answer serves the whole site.
func TestSharedAnswer(t *testing.T) {
	srv := &unifitest.Server{APs: 60}
	c := console(t, srv)
	if _, err := c.Managed(bg); err != nil {
		t.Fatal(err)
	}
	l, _ := c.Managed(bg)
	srv.SignOut()
	for _, st := range []string{"default", "k3w9x1zz"} {
		c.(*controller).siteDevices(st).Drop()
	}
	loginsBefore, before := srv.Count()
	var wg sync.WaitGroup
	for _, d := range l {
		s := one(t, c, d.Ref)
		wg.Go(func() {
			if _, err := s.Health(bg); err != nil {
				t.Errorf("%s: %v", d.Name, err)
			}
			if _, err := s.(driver.InterfaceLister).Interfaces(bg); err != nil {
				t.Errorf("%s: %v", d.Name, err)
			}
		})
	}
	wg.Wait()
	logins, calls := srv.Count()
	if logins-loginsBefore != 1 || calls-before > 4 {
		t.Errorf("%d logins and %d requests for %d devices", logins-loginsBefore, calls-before, len(l))
	}
}

func TestOddJSON(t *testing.T) {
	var l list[*device]
	err := json.Unmarshal([]byte(`[{"mac":"AA:BB:CC:00:00:01","uptime":"77","state":"1","port_table":{},"lldp_table":null,"uplink":[],
		"system-stats":{"cpu":"","mem":7},"adopted":"true","num_sta":null}, 7, {"mac":5}]`), &l)
	if err != nil || len(l) != 2 {
		t.Fatalf("%d, %v", len(l), err)
	}
	d := l[0]
	if d.Uptime.V != 77 || !bool(d.Adopted) || d.Stats.V.CPU.OK || d.Stats.V.Mem.V != 7 || d.NumSta.OK || d.check(time.Now()) != nil {
		t.Errorf("%+v", d)
	}
}

func TestCountsEverybody(t *testing.T) {
	c := console(t, &unifitest.Server{})
	l, err := c.(driver.ClientLister).Clients(bg)
	n, _ := c.(driver.ClientCounter).ClientCount(bg)
	if err != nil || len(l) < 15 || n != len(l) {
		t.Errorf("%d of %d, %v", n, len(l), err)
	}
}
