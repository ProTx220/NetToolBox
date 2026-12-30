package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
)

// program calls with an API key and no cookie.
type program struct {
	*site
	key string
}

func (p program) call(method, path, body string, want int) string {
	p.t.Helper()
	req, _ := http.NewRequest(method, p.url+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+p.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.t.Fatalf("%s %s: %d, want %d: %s", method, path, res.StatusCode, want, b)
	}
	return string(b)
}

func TestAPIKeys(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	anna := s.client().login("Anna", pw)
	mine, _ := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "a.lan", Name: "Mine", Site: "Lviv"})
	other, _ := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "b.lan", Name: "Other", Site: "Office"})
	ids := map[string]string{}
	made := func(name, body string) program {
		t.Helper()
		var out struct {
			Key    struct{ ID string }
			Secret string
		}
		json.Unmarshal([]byte(anna.call("POST", "/api/v1/keys", `{"name":"`+name+`",`+body+`}`, 201)), &out)
		ids[name] = out.Key.ID
		return program{s, out.Secret}
	}
	anna.call("POST", "/api/v1/keys", `{"name":"x","role":"admin"}`, 400)
	gauge := made("Prometheus", `"role":"metrics"`)
	look := made("Dashboard", `"role":"viewer","limited":true,"sites":["Lviv"],"days":30`)
	work := made("Script", `"role":"operator"`)

	// Metrics and nothing else.
	gauge.call("GET", "/metrics", "", 200)
	for p := range rules {
		if method, path, _ := strings.Cut(p, " "); path != "/metrics" {
			gauge.call(method, hole.ReplaceAllString(path, "x"), "{}", 403)
		}
	}
	// A viewer, of its sites; an operator; nobody an administrator or with an account.
	if b := look.call("GET", "/metrics", "", 200); !strings.Contains(b, `device="Mine"`) || strings.Contains(b, "Other") || strings.Contains(b, "Office") {
		t.Error(b)
	}
	if b := look.call("GET", "/api/v1/devices", "", 200); !strings.Contains(b, mine.ID) || strings.Contains(b, other.ID) {
		t.Error(b)
	}
	look.call("GET", "/api/v1/devices/"+other.ID, "", 404)
	look.call("GET", "/api/v1/jobs", "", 403)
	if b := work.call("POST", "/api/v1/jobs", `{"kind":"reboot","devices":["`+mine.ID+`"]}`, 200); !strings.Contains(b, `"by":"Script (API key)"`) {
		t.Error(b)
	}
	for p, ru := range rules {
		if method, path, _ := strings.Cut(p, " "); ru.role == admin || strings.Contains(path, "/me/") {
			work.call(method, hole.ReplaceAllString(path, "x"), "{}", 403)
		}
	}
	(program{s, "ntb_0123"}).call("GET", "/metrics", "", 401)
	// A wrong key is not made good by a cookie, while the token of a proxy does no harm.
	for token, want := range map[string]int{"ntb_0123": 401, "eyJhbGciOi": 200} {
		req, _ := http.NewRequest("GET", s.url+"/api/v1/info", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := anna.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: %d", token, res.StatusCode)
		}
	}

	// Removed: what is open ends too.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, s.url+"/api/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + look.key}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	var e monitor.Event
	if err := wsjson.Read(ctx, ws, &e); err != nil {
		t.Fatal(err)
	}
	anna.call("DELETE", "/api/v1/keys/"+ids["Dashboard"], "", 204)
	for err == nil {
		err = wsjson.Read(ctx, ws, &e)
	}
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Error(err)
	}
	look.call("GET", "/metrics", "", 401)
	anna.call("DELETE", "/api/v1/keys/"+ids["Dashboard"], "", 404)

	list, journal := anna.call("GET", "/api/v1/keys", "", 200), anna.call("GET", "/api/v1/audit?limit=5000", "", 200)
	for _, p := range []program{gauge, look, work} {
		if strings.Contains(list+journal, p.key) || strings.Contains(list, "hash") {
			t.Error("a key is told")
		}
	}
	for _, want := range []string{"Prometheus: metrics", "Dashboard: viewer, only Lviv, until 20", "Removed an API key", `"user":"Script (API key)"`} {
		if !strings.Contains(journal, want) {
			t.Errorf("no %q in the journal", want)
		}
	}
}

var sample = regexp.MustCompile(`^[a-z_][a-z0-9_]*(\{([a-z_]+="(\\[\\"n]|[^\\"])*",?)+\})? -?[0-9.e+-]+$`)

func TestMetrics(t *testing.T) {
	g := &gauges{by: map[string]*bytes.Buffer{}}
	n := 4
	on := model.Snapshot{State: model.StateOnline, CheckedAt: time.Unix(1_800_000_000, 0), LatencyMs: 250, Clients: &n,
		Facts:  &model.Facts{Vendor: "Teltonika", Model: `RUT "9"`, Firmware: "7.24"},
		Health: &model.Health{UptimeSec: 60, CPUPct: model.F(12.5), MemPct: model.F(50), MemTotalMB: model.F(2)},
		Issues: []model.Issue{{Kind: "cpu", Level: "warn"}, {Kind: "cpu", Level: "warn"}},
		Interfaces: []model.Interface{
			{ID: "1", Name: "eth0", Up: true, RxBytes: 1 << 40, TxBytes: 7, SpeedMbps: 1000},
			{ID: "2", Name: "eth0"}, {ID: "2", Name: "eth0"}, {ID: "3", Uncounted: true}},
		Modems: []model.Modem{{ID: "m", State: "Connected", Operator: "Київстар", RSRP: model.F(-101)}},
		Radios: []model.Radio{{ID: "r", Band: "5 GHz", Clients: 3, DownMbps: model.F(1.5)}}}
	g.device(inventory.Device{ID: "a1", Name: "Back\\slash\nand line\xff", Site: "Lviv", Group: "Roof"}, on)
	off := on
	off.State = model.StateAuthFailed
	off.Issues = []model.Issue{{Kind: "login", Level: "fault"}}
	g.device(inventory.Device{ID: "b2", Name: "Off"}, off)
	g.device(inventory.Device{ID: "c3", Name: "New"}, model.Snapshot{State: model.StateUnknown})
	g.device(inventory.Device{ID: "d4", Name: "Behind"}, model.Snapshot{State: model.StateNoController, CheckedAt: time.Now()})

	text, seen := "", map[string]bool{}
	for _, name := range g.order {
		text += g.by[name].String()
	}
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.HasPrefix(line, "# ") {
			continue
		}
		if !sample.MatchString(line) {
			t.Errorf("not a sample: %q", line)
		}
		series := line[:strings.LastIndex(line, " ")]
		if seen[series] {
			t.Errorf("twice: %s", series)
		}
		seen[series] = true
	}
	of := func(id, dev, site string) string { return `{id="` + id + `",device="` + dev + `",site="` + site + `"` }
	a := of("a1", `Back\\slash\nand line`+"\uFFFD", "Lviv")
	for _, want := range []string{
		"# TYPE nettoolbox_interface_receive_bytes_total counter",
		"nettoolbox_device_up" + a + "} 1", "nettoolbox_device_up" + of("b2", "Off", "") + "} 0",
		"nettoolbox_device_info" + a + `,group="Roof",driver="",vendor="Teltonika",model="RUT \"9\"",firmware="7.24"} 1`,
		"nettoolbox_device_checked_timestamp_seconds" + a + "} 1.8e+09",
		"nettoolbox_device_response_seconds" + a + "} 0.25", "nettoolbox_device_cpu_usage_ratio" + a + "} 0.125",
		"nettoolbox_device_memory_total_bytes" + a + "} 2.097152e+06", "nettoolbox_device_clients" + a + "} 4",
		"nettoolbox_device_issue" + of("b2", "Off", "") + `,kind="login",level="fault"} 1`,
		"nettoolbox_interface_receive_bytes_total" + a + `,interface="eth0"} 1.099511627776e+12`,
		"nettoolbox_interface_up" + a + `,interface="eth0 (2)"} 0`, "nettoolbox_interface_up" + a + `,interface="eth0 (2) #2"} 0`,
		"nettoolbox_interface_speed_bits_per_second" + a + `,interface="eth0"} 1e+09`,
		"nettoolbox_modem_rsrp_dbm" + a + `,modem="m"} -101`,
		"nettoolbox_radio_downlink_bits_per_second" + a + `,radio="r",band="5 GHz"} 1.5e+06`,
	} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("no %s", want)
		}
	}
	for _, not := range []string{`receive_bytes_total` + a + `,interface="3"`, "temperature", "device_up" + of("c3", "New", ""), "device_up" + of("d4", "Behind", ""),
		"device_cpu_usage_ratio" + of("b2", "Off", ""), "interface_up" + of("b2", "Off", "")} {
		if strings.Contains(text, not) {
			t.Errorf("tells %s", not)
		}
	}
	for _, name := range g.order {
		if strings.Count(text, "# TYPE "+name+" ") != 1 {
			t.Errorf("%s is described more than once", name)
		}
	}
}
