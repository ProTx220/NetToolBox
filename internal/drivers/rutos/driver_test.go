package rutos

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"nettoolbox/internal/driver"
)

// Fixtures in testdata/ are the "data" member of rutos-mock answers (shaped like RutOS 7.20 / API 1.12).
func load(t *testing.T, name string) any {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseFacts(t *testing.T) {
	f := parseFacts(load(t, "device_status"))
	if f.Model != "RUTX11" || f.Firmware != "RUTX_R_00.07.20" || f.Serial != "1100123456" || f.CPUCount != 4 {
		t.Fatalf("facts = %+v", f)
	}
	if f.Extra["Platform"] != "IPQ40xx" {
		t.Fatalf("extra = %v", f.Extra)
	}
}

func TestProductModelPrefersDeviceName(t *testing.T) {
	// RUT260 on RutOS 7.24: static.model is the board name.
	d := map[string]any{"static": map[string]any{"model": "Teltonika RUT2M", "device_name": "RUT260"}}
	if m := productModel(d); m != "RUT260" {
		t.Fatalf("model = %q", m)
	}
	d = map[string]any{"static": map[string]any{"model": "Teltonika RUT2M", "device_name": "my router"}}
	if m := productModel(d); m != "RUT2M" {
		t.Fatalf("model = %q", m)
	}
}

func TestParseHealth(t *testing.T) {
	h := parseHealth(load(t, "usage_status"))
	if h.UptimeSec < 1000 || h.Load1 == nil || h.MemPct == nil || *h.MemPct < 1 || *h.MemPct > 100 {
		t.Fatalf("health = %+v", h)
	}
}

func TestParseInterfaces(t *testing.T) {
	ifs := parseInterfaces(load(t, "interfaces_status"))
	if len(ifs) != 3 {
		t.Fatalf("got %d interfaces", len(ifs))
	}
	lan := ifs[0]
	if lan.ID != "lan" || lan.Name != "br-lan" || !lan.Up || lan.RxBytes != 98765432 || len(lan.Addrs) != 1 {
		t.Fatalf("lan = %+v", lan)
	}
	if ifs[1].Up {
		t.Fatal("wan should be down")
	}
}

func TestParseModems(t *testing.T) {
	ms := parseModems(load(t, "modems_status"))
	if len(ms) != 1 {
		t.Fatalf("got %d modems", len(ms))
	}
	m := ms[0]
	// The mock's signal and temperature drift, so check ranges.
	if !m.Connected() || m.Operator != "Kyivstar" || m.Network != "LTE" || m.RSRP == nil || *m.RSRP > -40 || *m.RSRP < -140 {
		t.Fatalf("modem = %+v", m)
	}
	if m.TempC == nil || *m.TempC < 10 || *m.TempC > 90 {
		t.Fatalf("temperature = %v, want degrees (tenths converted)", m.TempC)
	}
	if one := parseModems([]any{map[string]any{"temperature": 415.0}}); *one[0].TempC != 41.5 {
		t.Fatalf("415 tenths = %v", *one[0].TempC)
	}
}

// A tiny RutOS: token login, one expired token, 122 for a missing package.
func fakeRouter(t *testing.T) (*httptest.Server, *atomic.Int32) {
	logins := &atomic.Int32{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		json.NewDecoder(r.Body).Decode(&b)
		if b["password"] != "admin01" {
			w.WriteHeader(401)
			w.Write([]byte(`{"success":false,"errors":[{"code":120,"error":"Unauthorized access"}]}`))
			return
		}
		n := logins.Add(1)
		tok := "tok" + string(rune('0'+n))
		w.Write([]byte(`{"success":true,"data":{"token":"` + tok + `","expires":299}}`))
	})
	mux.HandleFunc("GET /api/system/device/status", func(w http.ResponseWriter, r *http.Request) {
		// The first token "expires" right away: the client must log in again once.
		if r.Header.Get("Authorization") == "Bearer tok1" {
			w.WriteHeader(401)
			w.Write([]byte(`{"success":false,"errors":[{"code":121,"error":"Missing bearer token"}]}`))
			return
		}
		b, _ := os.ReadFile("testdata/device_status.json")
		w.Write([]byte(`{"success":true,"data":` + string(b) + `}`))
	})
	mux.HandleFunc("GET /api/modems/status", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		w.Write([]byte(`{"success":false,"errors":[{"code":122,"error":"Endpoint not implemented","source":"Request"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, logins
}

func open(t *testing.T, host, password string) *session {
	t.Helper()
	s, err := Driver{}.Open(driver.Target{
		Host:    host,
		Config:  map[string]any{"username": "admin", "https": false},
		Secrets: map[string]string{"password": password},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.(*session)
}

func TestSessionRelogin(t *testing.T) {
	srv, logins := fakeRouter(t)
	s := open(t, strings.TrimPrefix(srv.URL, "http://"), "admin01")
	f, err := s.Facts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.Model != "RUTX11" || logins.Load() != 2 {
		t.Fatalf("model %q after %d logins", f.Model, logins.Load())
	}
}

func TestSessionErrors(t *testing.T) {
	srv, _ := fakeRouter(t)
	host := strings.TrimPrefix(srv.URL, "http://")

	if _, err := open(t, host, "wrong").Facts(context.Background()); !errors.Is(err, driver.ErrAuth) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := open(t, host, "admin01").Modems(context.Background()); !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("no modem package: %v", err)
	}
	_, err := open(t, "127.0.0.1:1", "admin01").Facts(context.Background())
	if !errors.Is(err, driver.ErrUnreachable) || !strings.HasSuffix(err.Error(), "connection refused") {
		t.Fatalf("closed port: %v", err)
	}
	if driver.Classify(driver.ErrAuth) != "auth_failed" {
		t.Fatal("classify")
	}
}

func TestParseFirmware(t *testing.T) {
	info := driver.FirmwareInfo{Installed: "RUTX_R_00.07.20"}
	applyUpdates(&info, map[string]any{"device": map[string]any{"version": "RUTX_R_00.07.21", "size": "23068672", "stable_version": "RUTX_R_00.07.20"}})
	if !info.UpdateAvailable || info.LatestSize != 23068672 || info.Stable != "RUTX_R_00.07.20" {
		t.Fatalf("update: %+v", info)
	}
	info = driver.FirmwareInfo{Installed: "RUTX_R_00.07.21"}
	applyUpdates(&info, map[string]any{"device": map[string]any{"version": "newest"}})
	if info.UpdateAvailable || info.Latest != info.Installed {
		t.Fatalf("newest: %+v", info)
	}
	for process, want := range map[string]string{"idle": "idle", "downloading": "running", "done": "done", "cancelled": "failed"} {
		if got := parseProgress(map[string]any{"percents": "40", "process": process}); got.State != want {
			t.Errorf("%s -> %s, want %s", process, got.State, want)
		}
	}
	img := parseImage(map[string]any{"valid": "1", "hw_support": "0", "authorized": "1"})
	if img.Installable() {
		t.Fatal("an image for other hardware must not be installable")
	}
}

// An image the device rejects is never flashed, whatever the caller asks for.
func TestUpgradeRefusesBadImage(t *testing.T) {
	var flashed atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"data":{"token":"t","expires":299}}`))
	})
	mux.HandleFunc("POST /api/firmware/actions/verify", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"data":{"valid":"0","hw_support":"1"}}`))
	})
	mux.HandleFunc("POST /api/firmware/actions/upgrade", func(w http.ResponseWriter, r *http.Request) {
		flashed.Store(true)
		w.Write([]byte(`{"success":true,"data":{}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := open(t, strings.TrimPrefix(srv.URL, "http://"), "x")
	if err := s.FirmwareUpgrade(context.Background(), true); err == nil || flashed.Load() {
		t.Fatalf("err = %v, flashed = %v", err, flashed.Load())
	}
}

// A certificate goes to its entry as multipart "option" + "file", and the token is renewed for uploads too.
func TestEntryFileUpload(t *testing.T) {
	var option, name, content string
	var logins atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		logins.Add(1)
		w.Write([]byte(`{"success":true,"data":{"token":"t` + string(rune('0'+logins.Load())) + `","expires":299}}`))
	})
	mux.HandleFunc("POST /api/openvpn/config/inst1", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer t1" {
			w.WriteHeader(401)
			return
		}
		option = r.FormValue("option")
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		b := make([]byte, h.Size)
		f.Read(b)
		name, content = h.Filename, string(b)
		w.Write([]byte(`{"success":true,"data":{"path":"/etc/vuci-uploads/ca"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := open(t, strings.TrimPrefix(srv.URL, "http://"), "x")
	_, err := s.ConfigUpload(context.Background(), "/openvpn/config/inst1", map[string]string{"option": "ca"},
		map[string]driver.File{"file": {Name: "ca.crt", Data: []byte("CERT")}})
	if err != nil || option != "ca" || name != "ca.crt" || content != "CERT" || logins.Load() != 2 {
		t.Fatalf("err %v, option %q, file %q = %q, logins %d", err, option, name, content, logins.Load())
	}
}

func TestMergeClients(t *testing.T) {
	row := func(kv ...string) map[string]any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	leases := []any{
		map[string]any{"hostname": "laptop", "ipaddr": "192.168.1.150", "macaddr": "A4-C3-F0-11-22-33", "expires": 41000.0},
		row("hostname", "*", "ipaddr", "192.168.1.9", "macaddr", "00:0E:8C:77:88:99"),
		row("hostname", "moved", "ipaddr", "192.168.1.20", "macaddr", "00:00:00:00:00:01"),
	}
	arp := []any{
		row("dest", "192.168.1.150", "mac", "a4:c3:f0:11:22:33", "reachable", "1", "dev", "br-lan"),
		row("dest", "192.168.1.9", "mac", "00:0e:8c:77:88:99", "failed", "1", "reachable", "0"),
		row("dest", "192.168.1.170", "mac", "3c:2a:f4:10:20:30", "stale", "1"),
		row("dest", "192.168.1.20", "mac", "00:00:00:00:00:02", "reachable", "1"), // another device took the address
		row("dest", "192.168.1.77", "mac", "00:00:00:00:00:00", "incomplete", "1"),
	}
	scan := []any{
		row("ip", "192.168.1.170", "mac", "3C:2A:F4:10:20:30", "vendor", "Brother"),
		row("ip", "192.168.1.9", "mac", "00:0E:8C:77:88:99", "vendor", "Siemens"),
		row("ip", "192.168.1.200", "mac", "00:11:32:aa:bb:cc", "hostname", "nas"),
	}
	got := mergeClients(leases, arp, scan)
	want := []struct{ ip, name, state, sources string }{
		{"192.168.1.9", "", "offline", "dhcp arp scan"}, // ARP says "no answer" after the scan
		{"192.168.1.20", "moved", "unknown", "dhcp"},
		{"192.168.1.20", "", "online", "arp"},
		{"192.168.1.150", "laptop", "online", "dhcp arp"},
		{"192.168.1.170", "", "online", "arp scan"},
		{"192.168.1.200", "nas", "online", "scan"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d clients: %+v", len(got), got)
	}
	for i, w := range want {
		g := got[i]
		if g.IP != w.ip || g.Name != w.name || string(g.State) != w.state || strings.Join(g.Sources, " ") != w.sources {
			t.Errorf("client %d = %+v, want %+v", i, g, w)
		}
	}
	if got[3].LeaseSec == nil || *got[3].LeaseSec != 41000 || got[3].MAC != "a4:c3:f0:11:22:33" || got[4].Vendor != "Brother" {
		t.Errorf("details: %+v %+v", got[3], got[4])
	}
}

// A failed read is an error, not an empty network; a missing package is not.
func TestClientsErrors(t *testing.T) {
	arpStatus := 500
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"data":{"token":"t","expires":299}}`))
	})
	mux.HandleFunc("GET "+epLeases, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"data":[{"ipaddr":"10.0.0.2","macaddr":"a4:c3:f0:11:22:33"}]}`))
	})
	mux.HandleFunc("GET "+epNeighbors, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(arpStatus) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := open(t, strings.TrimPrefix(srv.URL, "http://"), "x")
	if _, err := s.Clients(context.Background()); err == nil {
		t.Fatal("a broken ARP table must be reported")
	}
	arpStatus = 404
	if c, err := s.Clients(context.Background()); err != nil || len(c) != 1 {
		t.Fatalf("without the ARP endpoint: %v, %v", c, err)
	}
}

func TestLogLevelAndMessages(t *testing.T) {
	for _, c := range [][3]string{
		{"info", "Router started", "info"}, {"info", "Login failed for admin", "error"}, {"warning", "x", "warning"},
		{"info", "WAN went down", "warning"}, {"info", "Downloaded 3 files", "info"}, {"error", "x", "error"},
	} {
		if got := logLevel(c[0], c[1]); got != c[2] {
			t.Errorf("%s / %s -> %s, want %s", c[0], c[1], got, c[2])
		}
	}
	box := parseMessages([]any{
		map[string]any{"id": "0", "modem_id": "1-1", "date": "2026-11-29 17:18:25", "status": "read"},
		map[string]any{"id": "3", "modem_id": "1-1", "date": "2026-12-02 15:48:25", "status": "unread", "message": "Пакет"},
	})
	if box.Unread() != 1 || box.Messages[0].ID != "3" || box.Messages[0].Text != "Пакет" {
		t.Fatalf("%+v", box)
	}
}
