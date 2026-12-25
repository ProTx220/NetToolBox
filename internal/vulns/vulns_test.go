package vulns

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	_ "nettoolbox/internal/drivers/routeros"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/updates"
)

// Records as NVD gave them on 2026-12-23, some of each kind.
func fixture(t *testing.T) map[string]*cve {
	t.Helper()
	b, err := os.ReadFile("testdata/nvd.json")
	if err != nil {
		t.Fatal(err)
	}
	var p page
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	out := map[string]*cve{}
	for i := range p.List {
		out[p.List[i].CVE.ID] = &p.List[i].CVE
	}
	return out
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{"7.16.1": "[7 16 1] 4 0", "7.4beta4": "[7 4] 2 4", "7.23rc1": "[7 23] 3 1", "RUTX_R_00.07.06.1": "[7 6 1] 4 0",
		"RUTOS 7.07.1": "[7 7 1] 4 0", "v8.7.11": "[8 7 11] 4 0", "0": "[0] 4 0", "2.0.9-hotfix.7": "[2 0 9] 5 7", "r_31.04.89": "[31 4 89] 4 0", "6.7.31.15618": "[6 7 31 15618] 4 0"} {
		if v, ok := parse(in); !ok || fmt.Sprint(v.n, v.pre, v.preN) != want {
			t.Errorf("%s: %+v %v", in, v, ok)
		}
	}
	for _, in := range []string{"", "2021-01-04", "All versions", "n/a", "*", "-", "newest"} {
		if v, ok := parse(in); ok {
			t.Errorf("%q: %+v", in, v)
		}
	}
	order := []string{"7.4alpha1", "7.4beta4", "7.4beta11", "7.4rc1", "7.4", "7.4-hotfix.2", "7.4.1", "7.10"}
	for i := range order[1:] {
		a, _ := parse(order[i])
		b, _ := parse(order[i+1])
		if a.compare(b) >= 0 || b.compare(a) <= 0 {
			t.Errorf("%s, %s", order[i], order[i+1])
		}
	}
}

func facts(modelName, firmware, channel, kind string) model.Facts {
	return model.Facts{Model: modelName, Firmware: firmware, Extra: map[string]string{"Channel": channel, "Kind": kind}}
}

func TestJudge(t *testing.T) {
	all := fixture(t)
	for _, c := range []struct {
		driver string
		f      model.Facts
		id     string
		want   verdict
		fixed  string // "after 7.24.2" for one that is only known to come later
	}{
		// Every branch has its own end.
		{"routeros", facts("RB5009UG+S+", "7.16.1", "stable", ""), "CVE-2026-86060", yes, "7.23.4"},
		{"routeros", facts("RB5009UG+S+", "7.23.4", "long-term", ""), "CVE-2026-86060", no, ""},
		{"routeros", facts("RB5009UG+S+", "7.24.1", "stable", ""), "CVE-2026-86060", yes, "7.24.2"},
		{"routeros", facts("RB5009UG+S+", "6.49.20", "long-term", ""), "CVE-2026-86060", yes, "6.49.21"},
		{"routeros", facts("RB5009UG+S+", "6.49.21", "long-term", ""), "CVE-2026-86060", no, ""},
		// The long-term branch, told on its own.
		{"routeros", facts("CHR", "6.48.8", "long-term", ""), "CVE-2023-30799", no, ""},
		{"routeros", facts("CHR", "6.48.6", "long-term", ""), "CVE-2023-30799", yes, "after 6.48.7"},
		{"routeros", facts("CHR", "6.49.6", "stable", ""), "CVE-2023-30799", yes, "6.49.7"},
		{"routeros", facts("CHR", "7.17", "stable", ""), "CVE-2024-54772", yes, "7.18"},
		{"routeros", facts("CHR", "6.44.6", "long-term", ""), "CVE-2020-20218", yes, ""},
		{"routeros", facts("CHR", "6.44.5", "long-term", ""), "CVE-2020-20218", no, ""},
		// Up to and with 6.42: 6.42.1 is the fix.
		{"routeros", facts("CHR", "6.42", "stable", ""), "CVE-2018-14847", yes, "after 6.42"},
		{"routeros", facts("CHR", "6.42.1", "stable", ""), "CVE-2018-14847", no, ""},
		// Only one test version.
		{"routeros", facts("CHR", "7.4beta4", "testing", ""), "CVE-2022-34960", yes, ""},
		{"routeros", facts("CHR", "7.4", "stable", ""), "CVE-2022-34960", no, ""},
		// No version at all, or a date in its place: not every router in the world.
		{"routeros", facts("CHR", "7.24.5", "stable", ""), "CVE-2018-5951", vague, ""},
		{"routeros", facts("CHR", "7.24.5", "stable", ""), "CVE-2026-16347", vague, ""},
		{"routeros", facts("CHR", "7.24.5", "stable", ""), "CVE-2021-3014", no, ""},
		// What NVD has not gone through.
		{"routeros", facts("CHR", "7.16.1", "stable", ""), "CVE-2025-10948", yes, "7.20.1"},
		{"routeros", facts("CHR", "7.20.4", "stable", ""), "CVE-2025-10948", no, ""},
		{"routeros", facts("CHR", "7.24.5", "stable", ""), "CVE-2025-10948", no, ""},
		{"routeros", facts("CHR", "6.49.21", "long-term", ""), "CVE-2025-10948", no, ""},
		{"routeros", facts("CHR", "7.24.2", "stable", ""), "CVE-2026-93345", yes, "7.25beta4"},
		{"routeros", facts("CHR", "7.16.1", "stable", ""), "CVE-2024-38861", no, ""}, // a plugin of Checkmk

		{"rutos", facts("RUT955", "RUT9_R_00.07.03.2", "", ""), "CVE-2023-32349", yes, "after 00.07.03.4"},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.03.2", "", ""), "CVE-2024-22727", no, ""}, // TRB1 only
		{"rutos", facts("TRB140", "TRB1_R_00.07.04.5", "", ""), "CVE-2024-22727", yes, "00.07.05.2"},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.07.3", "", ""), "CVE-2024-8256", yes, "7.8"},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.08", "", ""), "CVE-2024-8256", no, ""},
		// "7.22 before 7.24.6 and 7.25 before 7.25.2"
		{"rutos", facts("RUTX11", "RUTX_R_00.07.23.1", "", ""), "CVE-2026-75826", yes, "7.24.6"},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.24.6", "", ""), "CVE-2026-75826", no, ""},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.25.1", "", ""), "CVE-2026-75826", yes, "7.25.2"},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.25.2", "", ""), "CVE-2026-75826", no, ""},
		{"rutos", facts("RUTX11", "RUTX_R_00.07.21", "", ""), "CVE-2026-75826", no, ""},
		{"rutos", facts("RUT955", "RUT9_R_00.07.25", "", ""), "CVE-2026-75826", no, ""},

		// The last number of UniFi is that of a build.
		{"unifi", facts("U6-Pro", "6.5.50.14119", "", "Access point"), "CVE-2023-35085", yes, "after 6.5.50"},
		{"unifi", facts("U6-Pro", "6.5.54.14781", "", "Access point"), "CVE-2023-35085", no, ""},
		{"unifi", facts("USW-24-PoE", "6.5.50.14119", "", "Switch"), "CVE-2023-35085", no, ""},
		{"unifi", facts("U6-Pro", "6.6.50.15000", "", "Access point"), "CVE-2024-22054", yes, "6.6.55"},
		{"unifi", facts("U6-Pro", "6.6.55.15189", "", "Access point"), "CVE-2024-22054", no, ""},
		{"unifi", facts("U6+", "6.6.70.1", "", "Access point"), "CVE-2024-37380", yes, "6.6.74"},
		{"unifi", facts("U6-Pro", "6.6.70.1", "", "Access point"), "CVE-2024-37380", no, ""},
		{"unifi", facts("UDM-Pro", "4.3.6.18342", "", "Gateway"), "CVE-2026-34908", yes, "5.1.12"},
		{"unifi", facts("UDM-Pro", "5.1.12.40000", "", "Gateway"), "CVE-2026-34908", no, ""},
		{"unifi", facts("UDM-Pro", "5.1.12.40000", "", "Gateway"), "CVE-2026-77558", yes, "5.1.31"},
		{"unifi", facts("UniFi Network Server", "9.0.114", "", ""), "CVE-2026-54405", yes, "10.4.57"},
		{"unifi", facts("UDM-Pro", "9.0.114", "", ""), "CVE-2026-54405", yes, "10.4.57"}, // the application of a console
		{"unifi", facts("UDM-Pro", "4.3.6", "", ""), "CVE-2026-34908", no, ""},
		{"airos", facts("NanoStation 5AC loco", "8.7.17", "", ""), "CVE-2026-21639", yes, "8.7.21"},
		{"airos", facts("NanoStation M5", "6.3.16", "", ""), "CVE-2026-21639", yes, "6.3.24"},
		{"uisp", facts("LiteBeam 5AC Gen2", "8.7.21", "", "airMAX radio"), "CVE-2026-21639", no, ""},
		{"uisp", facts("airFiber 60 LR", "2.6.2", "", "airFiber link"), "CVE-2026-21639", yes, "2.6.8"},
		{"airos", facts("NanoStation M5", "6.3.16", "", ""), "CVE-2017-0938", no, ""}, // 8.3.2 is of the other radios
		{"airos", facts("NanoStation M5", "6.0.6", "", ""), "CVE-2017-0938", yes, "6.0.7"},
		{"airos", facts("NanoBeam 5AC", "8.3.1", "", ""), "CVE-2017-0938", yes, "8.3.2"},
		{"uisp", facts("EdgeRouter X", "2.0.9-hotfix.4", "", "Router"), "CVE-2023-2374", yes, "after 2.0.9-hotfix6"},
		{"uisp", facts("EdgeRouter X", "2.0.9-hotfix.7", "", "Router"), "CVE-2023-2374", no, ""},
		{"uisp", facts("EdgeRouter X", "2.0.8", "", "Router"), "CVE-2023-2374", yes, "after 2.0.9-hotfix6"},
		{"uisp", facts("UISP Router Pro", "2.2.1", "", "Router"), "CVE-2026-21639", no, ""},
	} {
		tg, ok := targetOf(c.driver, c.f)
		if !ok {
			t.Errorf("%s %s: nothing to compare", c.f.Model, c.f.Firmware)
			continue
		}
		h, v := sources[tg.Vendor].reduce(all[c.id]).judge(tg)
		got := h.Fixed
		if h.After != "" {
			got = "after " + h.After
		}
		if v != c.want || got != c.fixed {
			t.Errorf("%s %s, %s: %v %q, not %v %q", c.f.Model, c.f.Firmware, c.id, v, got, c.want, c.fixed)
		}
	}
	if _, ok := targetOf("routeros", facts("CHR", "", "", "")); ok {
		t.Error("no version, and compared")
	}
}

func TestReduce(t *testing.T) {
	all := fixture(t)
	r := sources["mikrotik"].reduce(all["CVE-2026-86060"])
	if r.Score != 9.8 || r.Exploited != "2026-09-10" || r.Claimed || r.Published != "2026-09-05" || len(r.Links) != 3 ||
		!strings.Contains(r.Links[0], "mikrotik.com/supportsec") || strings.Contains(r.Text, "\n") {
		t.Errorf("%+v", r)
	}
	if r := sources["mikrotik"].reduce(all["CVE-2026-93345"]); !r.Claimed || r.Score != 7.5 {
		t.Errorf("%+v", r)
	}
	// About RouterOS, but only its text says so.
	if r := sources["mikrotik"].reduce(all["CVE-2023-47310"]); r.Text == "" || len(r.In) != 0 {
		t.Errorf("%+v", r)
	}
	// Found by a word, and about something else.
	for id, v := range map[string]string{"CVE-2024-38861": "mikrotik", "CVE-2026-108108": "mikrotik", "CVE-2024-27665": "ubiquiti"} {
		if r := sources[v].reduce(all[id]); r.Text != "" || r.In != nil {
			t.Errorf("%s: %+v", id, r)
		}
	}
}

type rig struct {
	*Service
	t     *testing.T
	last  map[string]model.Snapshot
	rows  []updates.Row
	said  map[string]string
	again int
	limit float64
	clock time.Time
	asked []url.Values
	fail  bool
	serve []*cve
}

func (r *rig) Last(id string) model.Snapshot { return r.last[id] }
func (r *rig) Overview() updates.Overview    { return updates.Overview{Devices: r.rows} }
func (r *rig) Trouble(id, kind, text string, since time.Time) {
	r.said[id] = text
}
func (r *rig) Renew(id, kind string)     { r.again++ }
func (r *rig) Limit(kind string) float64 { return r.limit }

func newRig(t *testing.T) *rig {
	r := &rig{t: t, last: map[string]model.Snapshot{}, said: map[string]string{}, limit: 9, clock: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
	for _, c := range fixture(t) {
		r.serve = append(r.serve, c)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.asked = append(r.asked, q.URL.Query())
		if r.fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		b, _ := os.ReadFile("testdata/nvd.json")
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	r.open(t.TempDir())
	r.nvd.url = srv.URL
	return r
}

func (r *rig) open(dir string) {
	box, err := secrets.Open(dir, false)
	if err != nil {
		r.t.Fatal(err)
	}
	store, err := inventory.Open(dir, box)
	if err != nil {
		r.t.Fatal(err)
	}
	s, err := New(dir, Deps{Store: store, Monitor: r, Updates: r, Alerts: r})
	if err != nil {
		r.t.Fatal(err)
	}
	if r.Service != nil {
		s.nvd.url = r.nvd.url
	}
	s.nvd.pause, s.now = 0, func() time.Time { return r.clock }
	r.Service = s
}

func (r *rig) add(name, driver, modelName, firmware string) string {
	r.t.Helper()
	d, err := r.Store.Create(inventory.Input{Name: name, Driver: driver, Host: name + ".test", Config: map[string]any{"username": "u"}, Secrets: map[string]string{"password": "p"}})
	if err != nil {
		r.t.Fatal(err)
	}
	r.put(d.ID, modelName, firmware)
	return d.ID
}

func (r *rig) put(id, modelName, firmware string) {
	f := facts(modelName, firmware, "", "")
	r.last[id] = model.Snapshot{State: model.StateOnline, Facts: &f}
}

func (r *rig) tick() {
	r.warn()
	r.refresh(context.Background())
}

func (r *rig) see() Overview {
	return r.Service.Overview(func(inventory.Device) bool { return true })
}

func (r *rig) hits(id string) []string {
	o := r.see()
	i := slices.IndexFunc(o.Devices, func(x Row) bool { return x.ID == id })
	if o.Sets[o.Devices[i].Set] == nil {
		return nil
	}
	out := []string{}
	for _, h := range o.Sets[o.Devices[i].Set].Hits {
		out = append(out, h.ID)
	}
	return out
}

func TestService(t *testing.T) {
	r := newRig(t)
	r.tick()
	if len(r.asked) != 0 {
		t.Fatal("NVD was asked with no device in the list")
	}
	a, b := r.add("a", "routeros", "CHR", "7.16.1"), r.add("b", "routeros", "CHR", "7.16.1")
	if o := r.see(); o.Devices[0].Reason == "" || o.Sources[0].Name != "MikroTik" {
		t.Errorf("%+v", o)
	}
	r.tick()
	// Only the vendor leaves the house.
	if len(r.asked) != 2 || r.asked[0].Get("virtualMatchString") != "cpe:2.3:o:mikrotik:routeros" || r.asked[1].Get("keywordSearch") != "MikroTik" {
		t.Fatalf("%v", r.asked)
	}
	for _, q := range r.asked {
		if strings.Contains(q.Encode(), "7.16") || q.Has("lastModStartDate") {
			t.Error(q)
		}
	}
	got := r.hits(a)
	if len(got) != 4 || got[0] != "CVE-2026-86060" {
		t.Fatalf("%v", got)
	}
	r.rows = []updates.Row{{ID: a, State: updates.Available, Latest: "7.24.5"}}
	o := r.see()
	if len(o.Sets) != 2 || o.Devices[0].Set != o.Devices[1].Set || len(o.Sets[o.Devices[0].Next].Hits) != 0 || o.Devices[1].Next != "" {
		t.Errorf("%+v", o)
	}
	if len(o.Sets[o.Devices[0].Set].Vague) != 3 {
		t.Errorf("%v", o.Sets[o.Devices[0].Set].Vague)
	}
	if want := "Firmware 7.16.1 has a serious vulnerability that is used in attacks: CVE-2026-86060"; r.said[a] != want {
		t.Errorf("%q", r.said[a])
	}
	// A lower limit takes in more of them, and that is told again.
	r.limit = 7
	r.warn()
	if r.again != 2 || !strings.Contains(r.said[a], "3 serious vulnerabilities, 1 used in attacks: CVE-2026-86060, ") {
		t.Errorf("%d %q", r.again, r.said[a])
	}
	r.limit = 9

	// Somebody says it does not matter: on one device, then on all.
	if err := r.Accept(Accepted{ID: "CVE-2026-86060", Device: a, By: "Anna", Note: " SSH is off "}, true); err != nil {
		t.Fatal(err)
	}
	r.warn()
	if r.said[a] != "" || r.said[b] == "" || r.see().Accepted[0].Note != "SSH is off" {
		t.Errorf("%v", r.said)
	}
	if r.Accept(Accepted{ID: "CVE-2026-86060"}, true) != nil || r.Accept(Accepted{ID: "CVE-1999-0001"}, true) != ErrNotFound || r.Accept(Accepted{ID: "x"}, true) != ErrNotFound {
		t.Error("accept")
	}
	r.warn()
	if r.said[b] != "" {
		t.Error(r.said[b])
	}
	if r.Accept(Accepted{ID: "CVE-2026-86060"}, false) != nil || r.Accept(Accepted{ID: "CVE-2026-86060"}, false) != ErrNotFound {
		t.Error("take back")
	}

	// It is all there after a restart, also for a device that does not answer.
	r.open(strings.TrimSuffix(r.path, "vulns.json"))
	r.last = map[string]model.Snapshot{}
	r.asked = nil
	r.tick()
	if len(r.asked) != 0 || len(r.hits(b)) != 4 || r.said[b] == "" || r.said[a] != "" || r.again != 2 {
		t.Errorf("%v %v %v %d", r.asked, r.hits(b), r.said, r.again)
	}

	// The next day only the changes, and an error takes nothing away.
	r.fail, r.clock = true, r.clock.Add(25*time.Hour)
	r.tick()
	r.tick()
	if o := r.see(); len(r.asked) != 1 || !strings.Contains(o.Sources[0].Error, "503") || len(r.hits(b)) != 4 {
		t.Errorf("%d %+v", len(r.asked), o.Sources)
	}
	if s := r.asked[0].Get("lastModStartDate"); s != "2026-12-23T10:00:00.000Z" {
		t.Error(s)
	}
	if r.Refresh() == nil {
		t.Error("asked again at once")
	}
	r.fail, r.clock = false, r.clock.Add(time.Hour)
	r.tick()
	if o := r.see(); o.Sources[0].Error != "" || len(r.hits(b)) != 4 {
		t.Errorf("%+v", o.Sources)
	}
	// Switched off, it is asked only by hand.
	r.SetOn(false)
	r.asked, r.clock = nil, r.clock.Add(48*time.Hour)
	r.tick()
	if len(r.asked) != 0 {
		t.Error("asked while off")
	}
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	r.tick()
	if len(r.asked) != 2 {
		t.Error(len(r.asked))
	}
	// Updated.
	r.put(b, "CHR", "7.24.5")
	r.warn()
	if r.said[b] != "" || len(r.hits(b)) != 0 {
		t.Errorf("%q %v", r.said[b], r.hits(b))
	}
}
