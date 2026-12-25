package uisp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/uisp/uisptest"
	"nettoolbox/internal/model"
)

var bg = context.Background()

func open(t *testing.T, s *uisptest.Server, user string, secrets map[string]string) *controller {
	t.Helper()
	srv := httptest.NewTLSServer(s)
	t.Cleanup(srv.Close)
	sess, err := Driver{}.Open(driver.Target{Host: strings.TrimPrefix(srv.URL, "https://"), Config: map[string]any{"username": user}, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	return sess.(*controller)
}

func server(t *testing.T, s *uisptest.Server) *controller {
	s.Token = "k"
	return open(t, s, "", map[string]string{"apiKey": "k"})
}

func one(t *testing.T, c *controller, ref string) *managed {
	t.Helper()
	s, err := c.OpenManaged(ref)
	if err != nil {
		t.Fatal(err)
	}
	return s.(*managed)
}

func TestWaysIn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		srv     *uisptest.Server
		user    string
		secrets map[string]string
		want    string // in the error; empty: gets in
	}{
		{name: "token", srv: &uisptest.Server{Token: "k"}, secrets: map[string]string{"apiKey": "k"}},
		{name: "account", srv: &uisptest.Server{User: "a", Password: "b"}, user: "a", secrets: map[string]string{"password": "b"}},
		{name: "wrong token", srv: &uisptest.Server{Token: "k"}, secrets: map[string]string{"apiKey": "x"}, want: "API token is not accepted"},
		{name: "wrong password", srv: &uisptest.Server{User: "a", Password: "b"}, user: "a", secrets: map[string]string{"password": "x"}, want: "wrong username or password"},
		{name: "second factor", srv: &uisptest.Server{User: "a", Password: "b", SecondFactor: true}, user: "a", secrets: map[string]string{"password": "b"}, want: "second factor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := open(t, tc.srv, tc.user, tc.secrets)
			f, err := c.Facts(bg)
			if tc.want == "" {
				if err != nil || f.Firmware != "2.4.206" || f.Model != "UISP" {
					t.Fatalf("%+v, %v", f, err)
				}
				return
			}
			if !errors.Is(err, driver.ErrAuth) || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
			// Not again with every poll, nor for every device: UISP would shut the door.
			logins, _ := tc.srv.Count()
			c.Managed(bg)
			if again, _ := tc.srv.Count(); again != logins {
				t.Errorf("logged in %d times more", again-logins)
			}
		})
	}
	if _, err := (Driver{}).Open(driver.Target{Host: "x", Config: map[string]any{"username": "a"}}); err == nil {
		t.Error("opened without a password or a token")
	}
}

func TestSessionRunsOut(t *testing.T) {
	srv := &uisptest.Server{User: "a", Password: "b"}
	c := open(t, srv, "a", map[string]string{"password": "b"})
	if _, err := c.Managed(bg); err != nil {
		t.Fatal(err)
	}
	srv.SignOut()
	c.all.Drop()
	if _, err := c.Managed(bg); err != nil {
		t.Fatal(err)
	}
	if n, _ := srv.Count(); n != 2 {
		t.Errorf("%d logins", n)
	}
}

func TestManaged(t *testing.T) {
	srv := &uisptest.Server{}
	c := server(t, srv)
	srv.Lose(uisptest.LinkSouth, true)
	l, err := c.Managed(bg)
	if err != nil || len(l) != 13 { // 8 of the provider and 5 customers; the one only seen is left out
		t.Fatalf("%d devices, %v", len(l), err)
	}
	by := map[string]driver.ManagedDevice{}
	for _, d := range l {
		by[d.Ref] = d
	}
	if d := by[uisptest.AP]; d.Name != "ap-north" || d.Site != "Tower North" || d.Kind != "Access point" || d.Model != "LiteAP 5AC" ||
		d.Address != "10.20.0.3" || d.MAC != "24:5a:4c:00:00:03" || d.State != model.StateOnline || d.Customer != "" {
		t.Errorf("%+v", d)
	}
	if d := by[uisptest.Home1]; d.Site != "Tower North" || d.Customer != "Customer 001" || d.Kind != "Station" {
		t.Errorf("%+v", d)
	}
	if d := by[uisptest.LinkSouth]; d.State != model.StateOffline || !strings.Contains(d.Note, "a moment ago") {
		t.Errorf("%+v", d)
	}
	if d := by[uisptest.Mail]; d.Kind != "Server" || d.State != model.StateOnline || d.MAC != "" {
		t.Errorf("%+v", d)
	}
}

func TestOddAnswers(t *testing.T) {
	if l, err := server(t, &uisptest.Server{Shape: "empty"}).Managed(bg); err != nil || l == nil || len(l) != 0 {
		t.Errorf("%v, %v", l, err)
	}
	c := server(t, &uisptest.Server{Shape: "odd"})
	if l, err := c.Managed(bg); err == nil {
		t.Errorf("took it for %d devices", len(l))
	}
	if _, err := c.Log(bg, driver.LogQuery{Limit: 10}); !errors.Is(err, errOddLog) {
		t.Error(err)
	}
	// One device with fields of other types must not cost the rest.
	var l list[*device]
	err := json.Unmarshal([]byte(`[{"identification":{"id":"a","name":7,"site":"x"},"overview":[],"interfaces":{}},5,null,{"identification":{"id":"b"},"overview":{"cpu":"12"}}]`), &l)
	if err != nil || len(l) != 3 || l[0].title() != "7" || l[2].Overview.V.CPU.V != 12 {
		t.Errorf("%+v, %v", l, err)
	}
}

func TestDevices(t *testing.T) {
	c := server(t, &uisptest.Server{})

	r := one(t, c, uisptest.Router)
	h, err := r.Health(bg)
	if err != nil || h.UptimeSec < 3600 || h.CPUPct == nil || h.TempC == nil || *h.TempC != 52 {
		t.Errorf("%+v, %v", h, err)
	}
	f, _ := r.Facts(bg)
	if f.Model != "UISP Router Pro" || f.Serial != "245A4C000001" || f.Extra["Firmware offered"] != "2.3.0" || f.Extra["UISP site"] != "Tower North" {
		t.Errorf("%+v", f)
	}
	i, err := r.Interfaces(bg)
	if err != nil || len(i) != 6 {
		t.Fatalf("%+v, %v", i, err)
	}
	if p := i[0]; p.Name != "Upstream" || !p.Uplink || !p.Up || p.SpeedMbps != 1000 || p.Addrs[0] != "198.51.100.2/30" || p.RxBps != nil || p.CountedAt.IsZero() {
		t.Errorf("%+v", p)
	}
	if p := i[5]; p.Up || p.SpeedMbps != 0 || p.Uplink {
		t.Errorf("%+v", p)
	}
	if x, err := r.Radios(bg); err != nil || len(x) != 0 {
		t.Errorf("%+v, %v", x, err)
	}
	if _, err := r.ClientCount(bg); !errors.Is(err, driver.ErrUnsupported) {
		t.Error(err)
	}

	sw := one(t, c, uisptest.Switch)
	if i, _ := sw.Interfaces(bg); i[0].PoEWatts != nil || *i[1].PoEWatts != 6.5 {
		t.Errorf("%+v", i[:2])
	}
	n, err := sw.Neighbors(bg)
	if err != nil || len(n) != 3 || n[0].Identity != "gw-north" || n[0].Interface != "eth0" || n[0].RemotePort != "eth1" || n[2].Identity != "link-north" || n[2].Interface != "eth2" {
		t.Errorf("%+v, %v", n, err)
	}

	ap := one(t, c, uisptest.AP)
	cl, err := ap.Clients(bg)
	if err != nil || len(cl) != 6 || cl[0].Name != "Home 001" || *cl[0].Signal != -58 || cl[0].IP != "10.20.1.10" || cl[5].Name != "old-nanostation" {
		t.Errorf("%+v, %v", cl, err)
	}
	if n, err := ap.ClientCount(bg); err != nil || n != 6 {
		t.Error(n, err)
	}

	ln := one(t, c, uisptest.LinkSouth)
	x, _ := ln.Radios(bg)
	if len(x) != 1 || x[0].Band != "60 GHz" || *x[0].SignalDBm != -53 || *x[0].DownMbps != 1950 || *x[0].DistanceM != 4210 {
		t.Errorf("%+v", x)
	}
	if f, _ := ln.Facts(bg); f.Extra["Access point"] != "link-north" || f.Extra["SSID"] != "bridge-60" {
		t.Errorf("%+v", f)
	}
	if f, _ := one(t, c, uisptest.Power).Facts(bg); f.Extra["Voltage"] != "54.3 V" || f.Extra["Battery"] != "96%" {
		t.Errorf("%+v", f)
	}

	mail := one(t, c, uisptest.Mail) // hardly anything is known
	for _, tc := range []struct {
		m    *managed
		want string
	}{{ap, ""}, {r, "clients"}, {ln, "clients"}, {one(t, c, uisptest.LinkNorth), ""}, {one(t, c, uisptest.Power), "interfaces clients"}, {mail, "reboot interfaces clients"}} {
		if got := strings.Join(tc.m.Lacks(bg), " "); got != tc.want {
			t.Errorf("%s lacks %q", tc.m.id, got)
		}
	}
	if h, err := mail.Health(bg); err != nil || h.UptimeSec != 0 || h.CPUPct != nil {
		t.Errorf("%+v, %v", h, err)
	}
	if i, err := mail.Interfaces(bg); err != nil || len(i) != 0 {
		t.Errorf("%+v, %v", i, err)
	}
}

// Rates come from the counters, so the time they are counted at has to be when they moved.
func TestCountedAt(t *testing.T) {
	c, now := &controller{moved: map[string]counts{}}, time.Now()
	poll := func(rx float64, after time.Duration) time.Time {
		p := iface{}
		p.Stats.V.Rx = num{V: rx, OK: true}
		d := &device{Interfaces: list[iface]{p}}
		c.count(&network{byID: map[string]*device{"a": d}}, now.Add(after))
		return d.counted.Round(0)
	}
	at := func(after time.Duration) time.Time { return now.Add(after).Round(0) }
	for i, s := range []struct {
		rx        float64
		at, moved time.Duration
	}{
		{100, 0, 0}, {100, 10 * time.Second, 0}, {200, 20 * time.Second, 20 * time.Second}, {200, 30 * time.Second, 20 * time.Second},
		{200, 150 * time.Second, 150 * time.Second}, // quiet for long: nothing passes
	} {
		if got := poll(s.rx, s.at); !got.Equal(at(s.moved)) {
			t.Errorf("%d: %v", i, got.Sub(now))
		}
	}
}

func TestLostRemovedAndStopped(t *testing.T) {
	srv := &uisptest.Server{}
	c := server(t, srv)
	m := one(t, c, uisptest.Home1)
	srv.Lose(uisptest.Home1, true)
	if _, err := m.Health(bg); driver.Classify(err) != model.StateOffline {
		t.Error(err)
	}
	if f, err := m.Facts(bg); err != nil || f.Model != "LiteBeam 5AC Gen2" { // known all the same
		t.Error(f, err)
	}
	srv.Remove(uisptest.Home1)
	c.all.Drop()
	if _, err := m.Health(bg); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Error(err)
	}
	other := one(t, c, uisptest.AP)
	for name, set := range map[string]func(bool){"stopped": srv.Stop, "busy": srv.Busy} {
		set(true)
		c.all.Drop()
		if _, err := other.Health(bg); !errors.Is(err, driver.ErrNoController) {
			t.Errorf("%s: %v", name, err)
		}
		set(false)
		c.all.Drop()
		if _, err := other.Health(bg); err != nil {
			t.Errorf("after %s: %v", name, err)
		}
	}
}

func TestOneAnswerForAll(t *testing.T) {
	srv := &uisptest.Server{Customers: 300}
	c := server(t, srv)
	var wg sync.WaitGroup
	for i := range 300 {
		wg.Go(func() {
			m := &managed{ctl: c, id: uisptest.ID(101 + i)}
			if _, err := m.Health(bg); err != nil {
				t.Error(err)
			}
			m.Interfaces(bg)
		})
	}
	wg.Wait()
	if _, n := srv.Count(); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

func TestReboot(t *testing.T) {
	srv := &uisptest.Server{}
	c := server(t, srv)
	if err := one(t, c, uisptest.AP).Reboot(bg); err != nil || !slices.Equal(srv.Restarted, []string{uisptest.AP}) {
		t.Fatal(srv.Restarted, err)
	}
	if _, err := one(t, c, uisptest.AP).Health(bg); driver.Classify(err) != model.StateOffline { // at once, not after the kept answer
		t.Error(err)
	}
	if err := one(t, c, uisptest.Mail).Reboot(bg); err == nil || !strings.Contains(err.Error(), "only watches") {
		t.Error(err)
	}
	if err := one(t, server(t, &uisptest.Server{ReadOnly: true}), uisptest.AP).Reboot(bg); err == nil || !strings.Contains(err.Error(), "no rights") {
		t.Error(err)
	}
}

func TestLog(t *testing.T) {
	c := server(t, &uisptest.Server{})
	l, err := c.Log(bg, driver.LogQuery{Limit: 300})
	if err != nil || len(l) != 300 || l[0].Time < l[299].Time || l[0].ID == l[200].ID {
		t.Fatalf("%d, %v", len(l), err)
	}
	if l, _ := c.Log(bg, driver.LogQuery{Limit: 5000}); len(l) != 450 {
		t.Errorf("%d in all", len(l))
	}
	l, _ = c.Log(bg, driver.LogQuery{Limit: 100, Group: "device-state", Search: "Disconnected"})
	if len(l) != 50 || l[0].Level != "warning" || l[0].Group != "device-state" || !strings.HasPrefix(l[0].Sender, "Home ") {
		t.Errorf("%d, %+v", len(l), l[0])
	}
	l, err = one(t, c, uisptest.Home1).Log(bg, driver.LogQuery{Limit: 1000})
	if err != nil || len(l) == 0 || slices.ContainsFunc(l, func(e model.LogEntry) bool { return e.Sender != "Home 001" }) {
		t.Errorf("%d, %v", len(l), err)
	}
}
