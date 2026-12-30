package reports

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
)

func init() { driver.Register(plain{}) }

type plain struct{ driver.Driver }

func (plain) Info() driver.Info { return driver.Info{ID: "plain", Name: "Plain"} }

type rig struct {
	*Service
	t       *testing.T
	dir     string
	clock   time.Time
	last    map[string]model.Snapshot
	windows [][2]time.Time
	journal []alerts.Alert
	sentTo  []string
	files   []alerts.File
	fail    error
	hub     *monitor.Hub
}

func (r *rig) Last(id string) model.Snapshot { return r.last[id] }
func (r *rig) Hub() *monitor.Hub             { return r.hub }
func (r *rig) Journal() ([]alerts.Alert, time.Time) {
	return r.journal, time.Time{}
}
func (r *rig) Limit(string) float64 { return 9 }
func (r *rig) Channels() []alerts.ChannelView {
	return []alerts.ChannelView{{Channel: alerts.Channel{ID: "mail", Type: "email"}}, {Channel: alerts.Channel{ID: "hook", Type: "webhook"}}}
}
func (r *rig) SendFile(_ context.Context, ch string, f alerts.File) error {
	if r.fail == nil {
		r.sentTo, r.files = append(r.sentTo, ch), append(r.files, f)
	}
	return r.fail
}

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func newRig(t *testing.T, start string) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), clock: at(start), last: map[string]model.Snapshot{}}
	box, err := secrets.Open(r.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(r.dir, box)
	if err != nil {
		t.Fatal(err)
	}
	r.hub = monitor.New(store).Hub()
	r.open(store)
	return r
}

func (r *rig) open(store *inventory.Store) {
	s, err := New(r.dir, Deps{Store: store, Monitor: r, Alerts: r, Planned: func(_ string, t time.Time) bool {
		for _, w := range r.windows {
			if !t.Before(w[0]) && t.Before(w[1]) {
				return true
			}
		}
		return false
	}})
	if err != nil {
		r.t.Fatal(err)
	}
	s.now = func() time.Time { return r.clock }
	r.Service = s
}

func (r *rig) device(name, site string) inventory.Device {
	r.t.Helper()
	d, err := r.Store.Create(inventory.Input{Driver: "plain", Host: name + ".lan", Name: name, Site: site})
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

// poll moves the clock and says what was seen then.
func (r *rig) poll(d inventory.Device, after time.Duration, sn model.Snapshot) {
	r.clock = r.clock.Add(after)
	if sn.State == "" {
		sn.State = model.StateOnline
	}
	if sn.State == model.StateOffline && sn.Since.IsZero() {
		sn.Since = r.clock
	}
	r.see(d, sn, r.clock)
}

// watch polls a device every half a minute for a while.
func (r *rig) watch(d inventory.Device, long time.Duration, sn model.Snapshot) {
	if sn.State == model.StateOffline && sn.Since.IsZero() {
		sn.Since = r.clock
	}
	for ; long > 0; long -= 30 * time.Second {
		r.poll(d, 30*time.Second, sn)
	}
}

func (r *rig) report(from, to string, sites ...string) *Report {
	r.t.Helper()
	a, b, err := Days(from, to)
	if err != nil {
		r.t.Fatal(err)
	}
	x, err := r.Make(Query{From: a, To: b, Sites: sites})
	if err != nil {
		r.t.Fatal(err)
	}
	return x
}

var offline = model.Snapshot{State: model.StateOffline}

func TestAvailability(t *testing.T) {
	r := newRig(t, "2026-12-22 23:00:00")
	d := r.device("Shop", "Lviv")
	r.poll(d, 0, model.Snapshot{})
	r.watch(d, 30*time.Minute, model.Snapshot{})
	// Two lost polls are nothing; the third says it is away, since the first of them.
	missed := r.clock.Add(30 * time.Second)
	r.poll(d, 30*time.Second, model.Snapshot{Misses: 1})
	r.poll(d, 3*time.Second, model.Snapshot{Misses: 2})
	r.poll(d, 3*time.Second, model.Snapshot{State: model.StateOffline, Since: missed})
	r.poll(d, 24*time.Second, model.Snapshot{State: model.StateOffline, Since: missed})
	r.watch(d, 59*time.Minute, model.Snapshot{State: model.StateOffline, Since: missed}) // over midnight
	r.poll(d, 30*time.Second, model.Snapshot{})                                          // back at 00:31
	r.watch(d, 30*time.Minute, model.Snapshot{})
	one, two := r.report("2026-12-22", "2026-12-22"), r.report("2026-12-23", "2026-12-23")
	if a := one.Total; a.Up != 1830 || a.Down != 1770 || a.Outages != 1 || *a.Availability != 50.833 {
		t.Errorf("%+v %v", a, *a.Availability)
	}
	if a := two.Total; a.Up != 1800 || a.Down != 1830 || len(two.Outages) != 1 {
		t.Errorf("%+v %+v", a, two.Outages)
	}
	both := r.report("2026-12-22", "2026-12-23")
	if a := both.Total; a.Up != 3630 || a.Down != 3600 || a.Outages != 1 || a.Longest != 3600 || len(both.Days) != 2 || both.Days[0].Outages != 1 || both.Days[1].Outages != 0 {
		t.Errorf("%+v %+v", a, both.Days)
	}

	// Nobody watched for some hours: that counts neither way.
	r.poll(d, 3*time.Hour, model.Snapshot{})
	r.watch(d, 10*time.Minute, model.Snapshot{})
	if a := r.report("2026-12-23", "2026-12-23").Total; a.Up != 2400 || a.Down != 1830 {
		t.Errorf("%+v", a)
	}
	// Its controller is away: nobody knows.
	r.watch(d, 10*time.Minute, model.Snapshot{State: model.StateNoController})
	if a := r.report("2026-12-23", "2026-12-23").Total; a.Up != 2430 || a.Down != 1830 {
		t.Errorf("%+v", a)
	}
}

func TestPlanned(t *testing.T) {
	r := newRig(t, "2026-12-23 02:00:00")
	d := r.device("Shop", "")
	r.windows = [][2]time.Time{{at("2026-12-23 02:10:00"), at("2026-12-23 03:00:00")}}
	r.poll(d, 0, model.Snapshot{})
	r.watch(d, 20*time.Minute, model.Snapshot{})
	r.watch(d, 10*time.Minute, offline)
	r.watch(d, 10*time.Minute, model.Snapshot{})
	x := r.report("2026-12-23", "2026-12-23")
	if a := x.Total; a.Down != 0 || a.Planned != 630 || a.Outages != 0 || *a.Availability != 100 || len(x.Outages) != 1 || !x.Outages[0].Planned {
		t.Errorf("%+v %+v", a, x.Outages)
	}
}

func TestCutNotRounded(t *testing.T) {
	l := Line{Up: 30*24*3600*1000 - 1000, Down: 1000}
	l.finish()
	if percent(l.Availability) != "99.99%" {
		t.Error(percent(l.Availability))
	}
	l = Line{Up: 1000}
	l.finish()
	if percent(l.Availability) != "100%" || percent(nil) != "—" {
		t.Error(percent(l.Availability))
	}
}

func TestTrafficAndFirmware(t *testing.T) {
	r := newRig(t, "2026-12-23 10:00:00")
	d := r.device("Gateway", "")
	sn := func(uptime int64, rx, tx uint64, fw string) model.Snapshot {
		return model.Snapshot{Health: &model.Health{UptimeSec: uptime}, Facts: &model.Facts{Firmware: fw, Gateway: "10.0.0.1"},
			Interfaces: []model.Interface{{ID: "1", Name: "lan", Addrs: []string{"192.168.1.1/24"}, RxBytes: 1 << 40}, {ID: "2", Name: "wan", Addrs: []string{"10.0.0.7/24"}, RxBytes: rx, TxBytes: tx}}}
	}
	r.poll(d, 0, sn(1000, 5000, 100, "7.16")) // what was before is not ours
	r.poll(d, 30*time.Second, sn(1030, 6000, 150, "7.16"))
	r.poll(d, 30*time.Second, sn(1060, 5500, 160, "7.16")) // a counter that went back without a restart
	r.poll(d, 30*time.Second, sn(20, 300, 30, "7.23"))     // restarted
	x := r.report("2026-12-23", "2026-12-23")
	a := x.Devices[0]
	if *a.Rx != 1300 || *a.Tx != 90 || a.Restarts != 1 {
		t.Errorf("%d %d %+v", *a.Rx, *a.Tx, a)
	}
	if len(x.Firmware) != 1 || x.Firmware[0].From != "7.16" || x.Firmware[0].To != "7.23" {
		t.Errorf("%+v", x.Firmware)
	}
	r.poll(d, 30*time.Second, model.Snapshot{Interfaces: []model.Interface{{ID: "9", Name: "up", Uplink: true, Uncounted: true}}})
	if got := wayOut(model.Snapshot{Facts: &model.Facts{Gateway: "ppp1"}, Interfaces: []model.Interface{{Name: "ppp1"}}}); len(got) != 1 {
		t.Error("PPPoE")
	}
}

func TestRestartOfTheApp(t *testing.T) {
	r := newRig(t, "2026-12-23 10:00:00")
	a, b, c := r.device("A", "Lviv"), r.device("B", "Kyiv"), r.device("C", "Kyiv")
	for _, d := range []inventory.Device{a, b, c} {
		r.poll(d, 0, model.Snapshot{Facts: &model.Facts{Firmware: "1"}})
		r.poll(d, 0, offline)
	}
	r.poll(a, time.Minute, offline)
	r.poll(b, 0, offline)
	r.poll(c, 0, offline)
	seen := r.clock.UTC()
	r.save()
	r.Store.Delete(c.ID)
	r.clock = r.clock.Add(2 * time.Hour)
	r.open(r.Store)
	r.begin()
	r.poll(a, 0, offline)
	r.poll(b, 0, model.Snapshot{Facts: &model.Facts{Firmware: "2"}})
	x := r.report("2026-12-23", "2026-12-23")
	if len(x.Outages) != 3 || x.Total.Outages != 3 || x.Total.Down != 180 {
		t.Fatalf("%+v %+v", x.Total, x.Outages)
	}
	for _, o := range x.Outages {
		if lasts := o.End.IsZero(); lasts != (o.Name == "A") || !lasts && !o.End.Equal(seen) {
			t.Errorf("%+v, seen %v", o, seen)
		}
	}
	if len(x.Firmware) != 1 || x.Firmware[0].Name != "B" {
		t.Errorf("%+v", x.Firmware)
	}
	// Sites, a removed device and who may see what.
	if x = r.report("2026-12-23", "2026-12-23", "Kyiv"); len(x.Devices) != 2 || x.Total.Devices != 2 || len(x.BySite) != 1 {
		t.Errorf("%+v", x.Devices)
	}
	gone := 0
	for _, l := range x.Devices {
		if l.Gone {
			gone++
		}
	}
	if gone != 1 {
		t.Error("the removed one is missing")
	}
	x, _ = r.Make(Query{From: midnight(r.clock), To: midnight(r.clock).AddDate(0, 0, 1), Sees: func(s string) bool { return s == "Lviv" }})
	if len(x.Devices) != 1 || len(x.Outages) != 1 || len(x.Firmware) != 0 {
		t.Errorf("%+v", x)
	}
}

func TestOldGoes(t *testing.T) {
	r := newRig(t, "2025-01-10 10:00:00")
	d := r.device("A", "")
	r.poll(d, 0, model.Snapshot{})
	r.poll(d, time.Minute, offline)
	r.poll(d, time.Minute, model.Snapshot{})
	r.save()
	old := filepath.Join(r.dir, "reports", "days", "2025-01-10.json")
	if _, err := os.Stat(old); err != nil {
		t.Fatal(err)
	}
	r.clock = r.clock.AddDate(0, 0, keepDays+1)
	r.poll(d, 0, offline)
	r.save()
	if _, err := os.Stat(old); err == nil || len(r.ev.Outages) != 1 || len(r.days) > 1 {
		t.Errorf("%v %+v", err, r.ev.Outages)
	}
}

func TestDays(t *testing.T) {
	for _, bad := range [][2]string{{"", ""}, {"2026-12-02", "2026-12-01"}, {"2026-1-1", "2026-12-01"}, {"2020-01-01", "2026-01-01"}} {
		if _, _, err := Days(bad[0], bad[1]); err == nil {
			t.Errorf("taken: %v", bad)
		}
	}
	for in, want := range map[[2]string]string{
		{"2026-12-01", "2026-12-31"}: "December 2026",
		{"2026-12-24", "2026-12-24"}: "24 December 2026",
		{"2026-12-14", "2026-12-20"}: "14–20 December 2026",
		{"2026-11-30", "2026-12-06"}: "30 November – 6 December 2026",
		{"2026-12-28", "2027-01-03"}: "28 December 2026 – 3 January 2027",
	} {
		if got := (&Report{From: in[0], To: in[1]}).Period(); got != want {
			t.Errorf("%v: %s", in, got)
		}
	}
}

type openOn struct {
	id   string
	list []exposure.Finding
}

func (o openOn) Overview(func(inventory.Device) bool) exposure.Overview {
	return exposure.Overview{Devices: []exposure.Row{{ID: "gone", Services: o.list}, {ID: o.id, Services: o.list}}}
}

func TestOpenServices(t *testing.T) {
	r := newRig(t, "2026-12-01 00:00:00")
	d := r.device("Shop", "")
	r.poll(d, 0, model.Snapshot{})
	f := func(name, level string, aside *exposure.Accepted) exposure.Finding {
		return exposure.Finding{Service: model.Service{Name: name}, Level: level, Aside: aside}
	}
	r.Exposure = openOn{d.ID, []exposure.Finding{f("Telnet", exposure.Danger, nil), f("FTP", exposure.Danger, nil), f("DNS server", exposure.Danger, &exposure.Accepted{}),
		f("SSH", exposure.Warning, nil), f("WebFig", exposure.Fine, nil)}}
	x := r.report("2026-12-01", "2026-12-31")
	if len(x.Work) != 1 || strings.Join(x.Work[0].What, "; ") != "Open to the internet: Telnet, FTP; Open services to look at: SSH" {
		t.Errorf("%+v", x.Work)
	}
}

func TestPage(t *testing.T) {
	r := newRig(t, "2026-12-01 00:00:00")
	d := r.device("<b>Shop</b>", "Lviv & co")
	e := r.device("Other", "")
	for i := range 8 {
		r.poll(d, 0, model.Snapshot{})
		r.poll(e, 0, model.Snapshot{})
		r.watch(d, 10*time.Minute, model.Snapshot{})
		r.watch(d, time.Duration(i)*time.Minute, offline)
		r.poll(d, time.Second, model.Snapshot{})
		r.clock = midnight(r.clock).AddDate(0, 0, 1)
	}
	r.last[d.ID] = model.Snapshot{Issues: []model.Issue{{Kind: "cpu", Text: "CPU 99% busy"}}}
	r.journal = []alerts.Alert{{Kind: "offline", DeviceID: d.ID, Start: at("2026-12-03 01:00:00")}, {Kind: "offline", DeviceID: d.ID, Start: at("2026-11-03 01:00:00")}, {Kind: "restart", DeviceID: "x", Start: at("2026-12-03 01:00:00")}}
	x := r.report("2026-12-01", "2026-12-31")
	if len(x.Days) != 9 || len(x.Alerts) != 1 || x.Alerts[0].Count != 1 || len(x.Work) != 1 || x.Work[0].What[0] != "CPU 99% busy" {
		t.Errorf("%+v %+v %+v", x.Days, x.Alerts, x.Work)
	}
	b, err := x.HTML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"December 2026", "&lt;b&gt;Shop&lt;/b&gt;", "Lviv &amp; co", "Time away by day", "<rect", "To do", "CPU 99% busy", "were watched", "</html>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(string(b), "<b>Shop") || strings.Contains(string(b), "ZgotmplZ") {
		t.Error("not escaped, or refused")
	}
	if s := x.Text(); !strings.Contains(s, "7 outages") || !strings.Contains(s, "Least available: <b>Shop</b>") || !strings.Contains(s, "on 1 device") {
		t.Error(s)
	}
	if out := os.Getenv("NTB_REPORT"); out != "" {
		os.WriteFile(out, b, 0o600)
	}
	empty := r.report("2026-10-01", "2026-10-31")
	if b, err := empty.HTML(); err != nil || !strings.Contains(string(b), "Nothing was watched") {
		t.Error(err)
	}
}

func TestPlans(t *testing.T) {
	r := newRig(t, "2026-12-23 12:00:00") // a Wednesday
	for _, bad := range []Plan{{}, {Name: "x", Every: "year", Channel: "mail"}, {Name: "x", Every: "day", Channel: "hook"}, {Name: "x", Every: "day", Hour: 24, Channel: "mail"}, {ID: "no", Name: "x", Every: "day", Channel: "mail"}} {
		if _, err := r.SavePlan(bad); err == nil {
			t.Errorf("taken: %+v", bad)
		}
	}
	due := func() {
		t.Helper()
		r.sendDue(context.Background())
		r.wg.Wait()
	}
	week, err := r.SavePlan(Plan{Name: "Weekly", Every: "week", Hour: 8, Channel: "mail"})
	if err != nil {
		t.Fatal(err)
	}
	r.SavePlan(Plan{Name: "Monthly", Every: "month", Hour: 9, Channel: "mail"})
	due()
	if len(r.files) != 0 {
		t.Error("sent what was over before the plan")
	}
	if p := r.Plans(); !p[1].Next.Equal(at("2026-12-28 08:00:00")) || !p[0].Next.Equal(at("2027-01-01 09:00:00")) {
		t.Errorf("%+v", p)
	}
	r.clock = at("2026-12-28 07:59:00")
	due()
	r.clock = at("2026-12-28 08:00:00")
	r.fail = errors.New("no way")
	due()
	if p := r.Plans()[1]; p.Error != "no way" || !p.Next.Equal(at("2026-12-28 08:05:00")) || len(r.files) != 0 {
		t.Errorf("%+v", p)
	}
	r.fail = nil
	r.open(r.Store) // the app was started anew
	due()
	r.clock = r.clock.Add(5 * time.Minute)
	due()
	due()
	if len(r.files) != 1 || r.files[0].Subject != "Weekly, 21–27 December 2026" || r.files[0].Name != "NetToolBox-report-2026-12-21_2026-12-27.html" {
		t.Fatalf("%d", len(r.files))
	}
	if p := r.Plans()[1]; p.Error != "" || !p.Next.Equal(at("2027-01-04 08:00:00")) || p.Sent.IsZero() {
		t.Errorf("%+v", p)
	}
	// After a long absence only the last period of each.
	r.clock = at("2027-03-10 10:00:00")
	due()
	due()
	if len(r.files) != 3 || !strings.Contains(r.files[1].Subject+r.files[2].Subject, "February 2027") {
		t.Errorf("%d", len(r.files))
	}
	if _, err := r.SendNow(context.Background(), week.ID); err != nil || !strings.HasSuffix(r.files[3].Subject, "8–10 March 2027") {
		t.Errorf("%v %s", err, r.files[3].Subject)
	}
	if _, err := r.RemovePlan(week.ID); err != nil || len(r.Plans()) != 1 {
		t.Error(err)
	}
	if _, err := r.RemovePlan(week.ID); err != ErrNotFound {
		t.Error(err)
	}
}

// An outage is on the disk soon after it is noticed, not only at the next regular saving.
func TestWrittenSoon(t *testing.T) {
	r := newRig(t, "2026-12-23 10:00:00")
	d := r.device("A", "")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	defer func() { stop(); <-done }()
	path := filepath.Join(r.dir, "reports", "events.json")
	for until := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		sn := offline
		r.hub.Publish(monitor.Event{Type: "device", DeviceID: d.ID, Snapshot: &sn}) // it may not listen yet
		if b, _ := os.ReadFile(path); strings.Contains(string(b), d.ID) {
			return
		}
		if time.Now().After(until) {
			t.Fatal("not written")
		}
	}
}

// What the history of one device shows: what touches the span, and nothing of the others.
func TestEvents(t *testing.T) {
	r := newRig(t, "2026-12-10 00:00:00")
	at := func(hour int) time.Time { return time.Date(2026, 12, 9, hour, 0, 0, 0, time.UTC) }
	out := func(id string, from, to int) *Outage {
		o := &Outage{Device: id, Start: at(from)}
		if to > 0 {
			o.End = at(to)
		}
		return o
	}
	r.ev.Outages = []*Outage{out("a", 1, 2), out("a", 4, 6), out("b", 5, 7), out("a", 7, 8), out("a", 9, 10), out("a", 11, 0)}
	r.ev.Changes = []Change{{Device: "a", Time: at(4)}, {Device: "a", Time: at(5)}, {Device: "b", Time: at(6)}, {Device: "a", Time: at(9)}}
	o, c := r.Events("a", at(5), at(9))
	if len(o) != 2 || !o[0].Start.Equal(at(4)) || !o[1].Start.Equal(at(7)) || len(c) != 1 || !c[0].Time.Equal(at(5)) {
		t.Errorf("%+v %+v", o, c)
	}
	if o, _ = r.Events("a", at(12), at(13)); len(o) != 1 || !o[0].End.IsZero() {
		t.Errorf("it lasts: %+v", o)
	}
}
