package airos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/airos/airostest"
	"nettoolbox/internal/model"
)

var bg = context.Background()

func open(t *testing.T, h http.Handler, password string) *session {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	s, err := Driver{}.Open(driver.Target{Host: strings.TrimPrefix(srv.URL, "https://"), Config: map[string]any{"username": "ubnt"}, Secrets: map[string]string{"password": password}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s.(*session)
}

func radio(t *testing.T, s *airostest.Server) *session {
	s.User, s.Password = "ubnt", "pw"
	return open(t, s, "pw")
}

func TestLogin(t *testing.T) {
	for _, old := range []bool{false, true} {
		srv := &airostest.Server{Old: old}
		s := radio(t, srv)
		if _, err := s.Health(bg); err != nil || s.c.isOld() != old {
			t.Fatalf("old %v: %v", old, err)
		}
		srv.SignOut() // the radio forgot us
		s.now.Drop()
		if _, err := s.Health(bg); err != nil {
			t.Errorf("old %v: %v", old, err)
		}
		if n, _ := srv.Count(); n != 2 {
			t.Errorf("old %v: %d logins", old, n)
		}

		srv = &airostest.Server{Old: old, User: "ubnt", Password: "pw"}
		s = open(t, srv, "wrong")
		for range 3 {
			s.now.Drop()
			if _, err := s.Health(bg); !errors.Is(err, driver.ErrAuth) {
				t.Errorf("old %v: %v", old, err)
			}
		}
		if n, _ := srv.Count(); n != 1 {
			t.Errorf("old %v: a refused login was tried %d times", old, n)
		}
	}
}

func TestNotARadio(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"another page": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) },
		"nothing":      http.NotFound,
	} {
		if _, err := open(t, h, "pw").Health(bg); err == nil || !strings.Contains(err.Error(), "not an airOS radio") {
			t.Errorf("%s: %v", name, err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://10.0.0.1"+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	s, _ := Driver{}.Open(driver.Target{Host: srv.URL, Config: map[string]any{"username": "ubnt"}, Secrets: map[string]string{"password": "pw"}})
	if _, err := s.Health(bg); err == nil || !strings.Contains(err.Error(), "wants HTTPS") {
		t.Error(err)
	}
}

func TestAccessPoint(t *testing.T) {
	srv := &airostest.Server{}
	s := radio(t, srv)
	h, err := s.Health(bg)
	if err != nil || h.UptimeSec < 3600 || *h.CPUPct != 10.10101 || int(*h.MemPct) != 73 || h.TempC != nil {
		t.Errorf("%+v, %v", h, err)
	}
	f, _ := s.Facts(bg)
	if f.Model != "NanoStation 5AC loco" || f.Firmware != "8.7.17" || f.MAC != "80:2a:a8:64:a7:12" || f.Extra["Mode"] != "Access point, point to multipoint" ||
		f.Extra["Location"] != "50.45011, 30.52341" {
		t.Errorf("%+v", f)
	}
	i, _ := s.Interfaces(bg)
	if len(i) != 3 || !i[0].Up || i[0].SpeedMbps != 1000 || i[0].RxBytes == 0 || i[0].Addrs != nil || !i[1].Up || i[2].Addrs[0] != "10.20.30.5" {
		t.Errorf("%+v", i)
	}
	r, _ := s.Radios(bg)
	if len(r) != 1 || r[0].Band != "5 GHz" || *r[0].DownMbps != 647.4 || r[0].Rates || r[0].SignalDBm != nil || r[0].Clients != 3 || *r[0].TxPowerDBm != -3 {
		t.Errorf("%+v", r)
	}
	c, _ := s.Clients(bg)
	if len(c) != 3 || c[0].Name != "home-01" || c[0].IP != "10.20.30.101" || *c[1].Signal != -62 || c[0].MAC != "24:5a:4c:00:01:01" {
		t.Errorf("%+v", c)
	}
	if l := s.Lacks(bg); len(l) != 1 || l[0] != "neighbors" {
		t.Error(l)
	}
	if _, asked := srv.Count(); asked != 1 {
		t.Errorf("asked %d times for one poll", asked)
	}
}

func TestLink(t *testing.T) {
	s := radio(t, &airostest.Server{Mode: "sta-ptp"})
	r, _ := s.Radios(bg)
	if *r[0].SignalDBm != -59 || *r[0].DistanceM != 1200 || r[0].Clients != 0 {
		t.Errorf("%+v", r)
	}
	n, _ := s.Neighbors(bg)
	if len(n) != 1 || n[0].Identity != "far-end" || n[0].Version != "8.7.17" || *n[0].UptimeSec != 265320 {
		t.Errorf("%+v", n)
	}
	if l := s.Lacks(bg); len(l) != 1 || l[0] != "clients" {
		t.Error(l)
	}
	if _, err := s.ClientCount(bg); !errors.Is(err, driver.ErrUnsupported) {
		t.Error(err)
	}
}

func TestOld(t *testing.T) {
	s := radio(t, &airostest.Server{Old: true})
	c, err := s.Clients(bg)
	if err != nil || len(c) != 3 || c[0].Name != "home-01" || c[0].Vendor != "NanoStation M5" {
		t.Errorf("%+v, %v", c, err)
	}
	i, _ := s.Interfaces(bg)
	if len(i) != 2 || i[0].Uncounted || i[0].RxBytes < 9e9 || i[0].SpeedMbps != 100 {
		t.Errorf("%+v", i)
	}
	if f, _ := s.Facts(bg); f.Model != "NanoStation M5" || f.Extra["Board"] != "XW" || f.Extra["Mode"] != "Access point" {
		t.Errorf("%+v", f)
	}

	s = radio(t, &airostest.Server{Old: true, Bare: true, Mode: "sta"}) // without the other pages
	for range 2 {
		s.now.Drop()
		r, err := s.Radios(bg)
		if err != nil || *r[0].SignalDBm != -64 || *r[0].QualityPct != 99.1 || !r[0].Rates || *r[0].DownMbps != 216 || *r[0].UpMbps != 270 {
			t.Errorf("%+v, %v", r, err)
		}
	}
	if i, _ := s.Interfaces(bg); !i[0].Uncounted {
		t.Errorf("%+v", i)
	}
	if n, _ := s.Neighbors(bg); len(n) != 1 || n[0].MAC != "80:2a:a8:64:a7:12" {
		t.Errorf("%+v", n)
	}
}

func TestReboot(t *testing.T) {
	for _, old := range []bool{false, true} {
		srv := &airostest.Server{Old: old, Away: 200 * time.Millisecond}
		s := radio(t, srv)
		if err := s.Reboot(bg); err != nil || srv.Restarts != 1 {
			t.Fatalf("old %v: %v", old, err)
		}
		if _, err := s.Health(bg); driver.Classify(err) != model.StateOffline {
			t.Errorf("old %v: %v", old, err)
		}
		time.Sleep(250 * time.Millisecond)
		s.now.Drop()
		if h, err := s.Health(bg); err != nil || h.UptimeSec > 5 {
			t.Errorf("old %v: %+v, %v", old, h, err)
		}
	}
}

func TestShort(t *testing.T) {
	for in, want := range map[string]string{"WA.ar934x.v8.7.17.48152.250620.2132": "8.7.17", "v6.3.16": "6.3.16", "": ""} {
		if got := short(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
