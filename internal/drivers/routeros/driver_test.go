package routeros

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/rostest"
)

func start(t *testing.T, srv *rostest.Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go srv.Serve(ln)
	return ln.Addr().String()
}

func open(t *testing.T, addr, pass string) *session {
	t.Helper()
	s, err := Driver{}.Open(driver.Target{
		Host:    addr,
		Config:  map[string]any{"username": "admin"},
		Secrets: map[string]string{"password": pass},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s.(*session)
}

func TestOverview(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6}
		s := open(t, start(t, srv), "pw")
		ctx := context.Background()

		f, err := s.Facts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if f.Vendor != "MikroTik" || f.Model != "RB5009UG+S+" || f.Firmware != "7.16.1" || f.Serial != "HD4087A8J9K" ||
			f.Hostname != "MikroTik" || f.MAC != "48:A9:8A:10:00:01" || f.CPUCount != 4 {
			t.Errorf("v6=%v facts %+v", v6, f)
		}
		if f.Extra["Channel"] != "stable" || f.Extra["RouterBOOT"] != "7.15.3 (7.16.1 ready to install)" ||
			f.Extra["Voltage"] != "24.1 V" || !strings.HasSuffix(f.Extra["Storage"], "MB used") {
			t.Errorf("v6=%v extra %v", v6, f.Extra)
		}

		h, err := s.Health(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if h.CPUPct == nil || h.MemTotalMB == nil || *h.MemTotalMB != 1024 || h.MemPct == nil || h.TempC == nil || h.Load1 != nil {
			t.Errorf("v6=%v health %+v", v6, h)
		}

		ifs, err := s.Interfaces(ctx)
		if err != nil {
			t.Fatal(err)
		}
		by := map[string]int{}
		for i, it := range ifs {
			by[it.ID] = i
		}
		e1, e5, wg := ifs[by["ether1"]], ifs[by["ether5"]], ifs[by["wg0"]]
		if !e1.Up || e1.Name != "WAN" || e1.Type != "Ethernet" || len(e1.Addrs) != 1 || e1.Addrs[0] != "203.0.113.10/24" {
			t.Errorf("v6=%v ether1 %+v", v6, e1)
		}
		if e5.Up || e5.Proto != "disabled" {
			t.Errorf("v6=%v ether5 %+v", v6, e5)
		}
		if wg.Type != "WireGuard" || len(wg.Addrs) != 0 { // its address is disabled
			t.Errorf("v6=%v wg0 %+v", v6, wg)
		}
	}
}

// What the order of updates is made of: where a router leads, and whom it feeds.
func TestPowerAndWayOut(t *testing.T) {
	office := rostest.Office("admin", "pw", time.Hour)
	ctx := context.Background()
	for i, want := range []string{"203.0.113.1 []", "10.0.0.1 [ether2 ether3]", "10.0.0.1 []"} {
		s := open(t, start(t, office[i]), "pw")
		f, err := s.Facts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		feeds := []string{}
		for range 2 { // the ports are remembered after the first time
			ifs, err := s.Interfaces(ctx)
			if err != nil {
				t.Fatal(err)
			}
			feeds = feeds[:0]
			for _, p := range ifs {
				if p.Feeds && *p.PoEWatts == 6.1 {
					feeds = append(feeds, p.ID)
				}
			}
		}
		if got := fmt.Sprint(f.Gateway, " ", feeds); got != want {
			t.Errorf("%s: %s, want %s", f.Hostname, got, want)
		}
	}
	for want, r := range map[string][]map[string]string{
		"":           {{"gateway": "10.0.0.1", "active": "false"}},
		"10.0.0.2":   {{"gateway": "10.0.0.1"}, {"gateway": "10.0.0.2%ether1,10.0.0.3", "active": "yes"}},
		"pppoe-out1": {{"gateway": "pppoe-out1", "active": "true"}},
	} {
		if got := gatewayOf(r); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestSeconds(t *testing.T) {
	for in, want := range map[string]int64{
		"1w2d3h4m5s": 604800 + 2*86400 + 3*3600 + 4*60 + 5,
		"45s":        45,
		"3d04:05:06": 3*86400 + 4*3600 + 5*60 + 6,
		"00:01:02":   62,
		"":           0,
	} {
		if got := Seconds(in); got != want {
			t.Errorf("Seconds(%q) = %d, want %d", in, got, want)
		}
	}
	if got := rostest.Duration(9*24*time.Hour + 61*time.Second); got != "1w2d1m1s" {
		t.Errorf("Duration = %q", got)
	}
}

func TestStates(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw", RebootFor: 300 * time.Millisecond}
	addr := start(t, srv)
	ctx := context.Background()

	if _, err := open(t, addr, "wrong").Health(ctx); !errors.Is(err, driver.ErrAuth) {
		t.Errorf("wrong password: %v", err)
	}
	if got := driver.Classify(open(t, "127.0.0.1:1", "pw").healthErr(ctx)); got != "offline" {
		t.Errorf("closed port is %s", got)
	}

	s := open(t, addr, "pw")
	if _, err := s.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Reboot(ctx); err != nil {
		t.Fatalf("reboot: %v", err)
	}
	// While it restarts the router is offline; after that the session logs in again by itself.
	if _, err := s.Health(ctx); !errors.Is(err, driver.ErrUnreachable) {
		t.Errorf("during the restart: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	h, err := s.Health(ctx)
	if err != nil || h.UptimeSec > 2 {
		t.Errorf("after the restart: %+v %v", h, err)
	}

	caps := strings.Join(driver.Caps(s), ",")
	if caps != "overview,interfaces,clients,scan,wake,neighbors,access,log,diagnostics,settings,export,backup,firmware,packages,terminal,reboot,undo" {
		t.Errorf("caps %s", caps)
	}
	if st := s.ShellTarget(); st.Host != "127.0.0.1" || st.Port != 22 || st.User != "admin" || st.Password != "pw" {
		t.Errorf("shell target %+v", st)
	}
}

func TestTimeoutCancelsOnRouter(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw"}
	s := open(t, start(t, srv), "pw")
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	// monitor-traffic never ends by itself; an ended context must stop it on the router too.
	_, err := s.run(ctx, "/interface/monitor-traffic", "=interface=ether1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("monitor: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if !strings.Contains(strings.Join(srv.Asked(), " "), "/cancel") {
		t.Errorf("no /cancel sent: %v", srv.Asked())
	}
	if _, err := s.Health(context.Background()); err != nil {
		t.Errorf("after the cancel: %v", err)
	}
}

func (s *session) healthErr(ctx context.Context) error {
	_, err := s.Health(ctx)
	return err
}

func TestShellError(t *testing.T) {
	s := &session{}
	for out, want := range map[string]string{
		"bad command name foo (line 1 column 2)\r\n":           "bad command name foo (line 1 column 2)",
		"  name: Office\nfailure: already have such address\n": "failure: already have such address",
		"syntax error (line 3 column 5)":                       "syntax error (line 3 column 5)",
		"  name: failure: test\n":                              "",
		"":                                                     "",
		"0  12:00 system,error login failure for user admin\n": "",
	} {
		if got := s.ShellError(out); got != want {
			t.Errorf("%q: %q", out, got)
		}
	}
}
