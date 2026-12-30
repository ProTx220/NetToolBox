package alerts

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
)

type fake struct{}

func (fake) Info() driver.Info                          { return driver.Info{ID: "fake", Vendor: "Test", Name: "Fake"} }
func (fake) Open(driver.Target) (driver.Session, error) { return nil, context.Canceled }

func init() { driver.Register(fake{}) }

var t0 = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

type rig struct {
	*Service
	t   *testing.T
	dir string
	now time.Time
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), now: t0}
	r.open()
	return r
}

func (r *rig) open() {
	r.t.Helper()
	box, err := secrets.Open(r.dir, false)
	if err != nil {
		r.t.Fatal(err)
	}
	store, err := inventory.Open(r.dir, box)
	if err != nil {
		r.t.Fatal(err)
	}
	if r.Service, err = New(r.dir, box, store, monitor.New(store)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) device(name, site string, tags ...string) inventory.Device {
	r.t.Helper()
	d, err := r.store.Create(inventory.Input{Driver: "fake", Host: name + ".lan", Name: name, Site: site, Tags: tags})
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

// poll: a poll at a moment (seconds from the start). Issues are kinds with the second they began: "offline@30".
func (r *rig) poll(d inventory.Device, sec int, uptime int64, issues ...string) {
	r.now = t0.Add(time.Duration(sec) * time.Second)
	s := model.Snapshot{DeviceID: d.ID, State: model.StateOnline, CheckedAt: r.now, Health: &model.Health{UptimeSec: uptime}}
	for _, i := range issues {
		var since int
		kind, at, _ := strings.Cut(i, "@")
		fmt.Sscan(at, &since)
		is := model.Issue{Kind: kind, Level: model.LevelWarn, Text: "Text of " + kind, Since: t0.Add(time.Duration(since) * time.Second)}
		if kind == "offline" {
			s.State, s.Health, is.Level, is.Text = model.StateOffline, nil, model.LevelFault, "Not answering"
		}
		s.Issues = append(s.Issues, is)
	}
	r.see(d, s, r.now)
}

// told gives the messages waiting for a channel, as they would be sent now.
func (r *rig) told(ch string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var batch []*delivery
	for _, d := range r.outbox {
		if d.Channel == ch {
			batch = append(batch, d)
		}
	}
	if len(batch) == 0 {
		return ""
	}
	return compose(r.lines(batch), r.now).body
}

func (r *rig) hook(c Channel) string {
	r.t.Helper()
	c.Type, c.On, c.Recovery = "webhook", true, true
	if c.Config == nil {
		c.Config = map[string]string{"url": "http://127.0.0.1:1/x"}
	}
	v, err := r.SaveChannel(c)
	if err != nil {
		r.t.Fatal(err)
	}
	return v.ID
}

func TestOffline(t *testing.T) {
	r := newRig(t)
	ch := r.hook(Channel{})
	d := r.device("Shop", "Lviv")
	r.poll(d, 0, 1000)
	r.poll(d, 60, 0, "offline@50")
	r.poll(d, 90, 1090) // back within two minutes: no alert
	r.poll(d, 130, 0, "offline@120")
	r.poll(d, 239, 0, "offline@120")
	if got := r.List(10); len(got) != 0 {
		t.Fatalf("too early: %+v", got)
	}
	r.poll(d, 240, 0, "offline@120")
	r.poll(d, 270, 0, "offline@120")
	l := r.List(10)
	if len(l) != 1 || l[0].Kind != "offline" || l[0].Start != t0.Add(120*time.Second) || !l[0].End.IsZero() || !l[0].Told || l[0].Site != "Lviv" {
		t.Fatalf("%+v", l)
	}
	if got := r.told(ch); got != "Shop (Lviv): not answering since "+l[0].Start.Local().Format("15:04") {
		t.Errorf("message %q", got)
	}
	// It flaps: still the same alert, and it ends when it was first back for good.
	r.poll(d, 300, 1300)
	r.poll(d, 330, 0, "offline@320")
	r.poll(d, 720, 1720)
	r.poll(d, 750, 1750)
	if l = r.List(10); len(l) != 1 || !l[0].End.IsZero() {
		t.Fatalf("over too early: %+v", l)
	}
	r.poll(d, 780, 1780)
	if l = r.List(10); len(l) != 1 || l[0].End != t0.Add(720*time.Second) {
		t.Fatalf("not over: %+v", l)
	}
	if got := r.told(ch); !strings.HasPrefix(got, "Shop (Lviv): not answering from ") || !strings.HasSuffix(got, ", over by now") {
		t.Errorf("both ends in one message: %q", got)
	}
}

// Devices that went away together are reported together, whenever each is polled next.
func TestTogether(t *testing.T) {
	r := newRig(t)
	a, b := r.device("A", ""), r.device("B", "")
	r.poll(a, 110, 0, "offline@0")
	r.poll(b, 119, 0, "offline@1")
	r.tick(t0.Add(119 * time.Second))
	if l := r.List(10); len(l) != 0 {
		t.Fatalf("too early: %+v", l)
	}
	r.tick(t0.Add(121 * time.Second))
	if l := r.List(10); len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	r.poll(a, 140, 5)
	r.poll(b, 141, 5)
	r.see(b, model.Snapshot{DeviceID: b.ID, State: model.StateOnline, Misses: 1}, t0.Add(171*time.Second))
	r.tick(t0.Add(202 * time.Second))
	if r.openAlert(a.ID, "offline") != nil || r.openAlert(b.ID, "offline") == nil {
		t.Error("over by the clock, but not while a device misses polls")
	}
	if len(r.active) != 1 {
		t.Errorf("active: %v", r.active)
	}
}

func TestReported(t *testing.T) {
	r := newRig(t)
	ch := r.hook(Channel{})
	d := r.device("Shop", "")
	r.poll(d, 0, 1000)
	r.Trouble(d.ID, KindBackup, "Backup failed: disk full", t0)
	r.tick(t0.Add(179 * time.Minute))
	if l := r.List(5); len(l) != 0 {
		t.Fatalf("too early: %+v", l)
	}
	r.tick(t0.Add(180 * time.Minute))
	r.poll(d, 181*60, 0, "offline@10800") // a device that is away does not end it
	if l := r.List(5); len(l) != 1 || l[0].Kind != KindBackup || !l[0].End.IsZero() {
		t.Fatalf("%+v", l)
	}
	if got := r.told(ch); !strings.HasPrefix(got, "Shop: backup failed: disk full since ") {
		t.Errorf("%q", got)
	}
	r.Trouble(d.ID, KindBackup, "", time.Time{})
	r.tick(t0.Add(182 * time.Minute))
	r.tick(t0.Add(184 * time.Minute))
	if r.openAlert(d.ID, KindBackup) != nil {
		t.Error("still open")
	}
	// Told again when there is more to it.
	r.outbox = nil
	r.Trouble(d.ID, KindVulnerable, "Firmware 7.16 has a serious vulnerability: CVE-1", t0)
	r.tick(t0.Add(185 * time.Minute))
	if got := r.told(ch); !strings.HasPrefix(got, "Shop: firmware 7.16 has a serious vulnerability: CVE-1, noticed at ") {
		t.Errorf("%q", got)
	}
	r.outbox = nil
	r.Trouble(d.ID, KindVulnerable, "Firmware 7.16 has 2 serious vulnerabilities: CVE-1, CVE-2", t0)
	r.tick(t0.Add(186 * time.Minute))
	if len(r.outbox) != 0 {
		t.Error("told without need")
	}
	r.Renew(d.ID, KindVulnerable)
	r.tick(t0.Add(187 * time.Minute))
	if got := r.told(ch); !strings.Contains(got, "CVE-2") {
		t.Errorf("%q", got)
	}
	again := 0
	for _, a := range r.List(20) {
		if a.Kind == KindVulnerable {
			again++
		}
	}
	if again != 1 {
		t.Errorf("%d alerts for one trouble: %+v", again, r.List(20))
	}
	r.Trouble(d.ID, KindVulnerable, "", time.Time{})
	r.outbox = nil
	r.Event(d.ID, KindChange, "Configuration changed: 3 added")
	r.now = time.Now()
	if got := r.told(ch); !strings.HasPrefix(got, "Shop: configuration changed: 3 added, noticed at ") {
		t.Errorf("%q", got)
	}
}

func TestRestart(t *testing.T) {
	r := newRig(t)
	d := r.device("Shop", "")
	r.poll(d, 0, 90000)
	r.poll(d, 10, 0) // it did not say for how long
	if l := r.List(10); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
	r.poll(d, 30, 5)
	l := r.List(10)
	if len(l) != 1 || l[0].Kind != "restart" || l[0].Start != t0.Add(25*time.Second) || l[0].End.IsZero() {
		t.Fatalf("%+v", l)
	}
	// Asked from here: neither the absence nor the restart is an alert.
	r.ExpectRestart(d.ID)
	r.expected[d.ID] = t0.Add(expectFor)
	r.poll(d, 60, 35)
	r.poll(d, 90, 0, "offline@70")
	r.poll(d, 400, 0, "offline@70")
	r.poll(d, 420, 10)
	if l = r.List(10); len(l) != 1 {
		t.Fatalf("an expected restart: %+v", l)
	}
	// The next one is not expected any more; and one that never comes back is.
	r.poll(d, 700, 290)
	r.poll(d, 730, 3)
	r.expected[d.ID] = t0.Add(1000 * time.Second)
	r.poll(d, 999, 0, "offline@800")
	if l = r.List(10); len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	r.poll(d, 1001, 0, "offline@800")
	if l = r.List(10); len(l) != 3 || l[0].Kind != "offline" {
		t.Fatalf("%+v", l)
	}
}

func TestMuteRulesAndWho(t *testing.T) {
	r := newRig(t)
	all := r.hook(Channel{Name: "all"})
	lviv := r.hook(Channel{Name: "lviv", Sites: []string{"Lviv"}})
	faults := r.hook(Channel{Name: "faults", Faults: true})
	core := r.hook(Channel{Name: "core", Tags: []string{"CORE"}})
	a, b := r.device("A", "Lviv", "core"), r.device("B", "Odesa")

	r.mutes = []Mute{{ID: "m", Scope: "site", Site: "Lviv", Until: t0.Add(10 * time.Minute)}}
	r.poll(a, 300, 0, "offline@0")
	r.poll(b, 300, 1, "signal@0", "memory@0") // the memory rule is off
	if l := r.List(10); len(l) != 2 || l[1].Told || !l[0].Told {
		t.Fatalf("%+v", l)
	}
	if got := r.told(all); got != "B (Odesa): text of signal since "+t0.Local().Format("15:04") {
		t.Errorf("all: %q", got)
	}
	if r.told(lviv)+r.told(faults)+r.told(core) != "" {
		t.Error("a muted site or a channel that wants other things was told")
	}
	r.poll(a, 601, 0, "offline@0") // the mute is over, the outage is not
	for name, ch := range map[string]string{"lviv": lviv, "faults": faults, "core": core} {
		if got := r.told(ch); !strings.Contains(got, "A (Lviv): not answering") {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A value that cannot be measured now is not "fine again".
	r.poll(b, 700, 0, "offline@650")
	r.poll(b, 790, 0, "offline@650")
	if x := r.openAlert(b.ID, "signal"); x == nil {
		t.Error("the weak signal ended because the device went away")
	}
	rules := r.Rules()
	for i := range rules {
		rules[i].On = rules[i].Kind == "memory"
	}
	*rules[slices.IndexFunc(rules, func(r Rule) bool { return r.Kind == "cpu" })].Limit = 10
	if err := r.SetRules(rules); err == nil {
		t.Error("a CPU limit of 10% was taken")
	}
	if err := r.SetRules([]Rule{{Kind: "signal", After: 1, Limit: model.F(-100)}}); err != nil {
		t.Fatal(err)
	}
	r.poll(b, 820, 5, "signal@0")
	r.poll(b, 850, 5)
	if x := r.openAlert(b.ID, "signal"); x != nil {
		t.Error("a rule that is off leaves its alerts open")
	}

	// All of it is still there after a restart of the app.
	r.Flush()
	n, out := len(r.List(100)), len(r.outbox)
	r.open()
	if len(r.List(100)) != n || len(r.outbox) != out || len(r.Channels()) != 4 || *r.rule("signal").Limit != -100 || r.rule("signal").On {
		t.Error("something was lost between two runs")
	}
	if x := r.openAlert(a.ID, "offline"); x == nil {
		t.Error("the open alert was lost")
	}
	r.forget(a.ID, r.now)
	if x := r.openAlert(a.ID, "offline"); x != nil {
		t.Error("a removed device keeps an open alert")
	}
}

func TestQuietWindow(t *testing.T) {
	r := newRig(t)
	all := r.hook(Channel{Name: "all"})
	a := r.device("A", "Lviv")
	r.Quiet = func(site string, now time.Time) bool { return site == "Lviv" && now.Before(t0.Add(10*time.Minute)) }
	r.poll(a, 300, 0, "offline@0")
	if l := r.List(10); len(l) != 1 || l[0].Told || r.told(all) != "" {
		t.Fatalf("%+v", l)
	}
	r.poll(a, 601, 0, "offline@0") // the window is over, and it did not come back
	if got := r.told(all); !strings.Contains(got, "A (Lviv): not answering") {
		t.Error(got)
	}
}

// A device that is not in the list has no site: it is for the channels of everything.
func TestFound(t *testing.T) {
	r := newRig(t)
	all, lviv := r.hook(Channel{}), r.hook(Channel{Sites: []string{"Lviv"}})
	r.Found("gate", "10.0.0.9", "Found on the network: MikroTik hAP at 10.0.0.9")
	if got := r.told(all); !strings.Contains(got, "gate") || !strings.Contains(got, "found on the network: MikroTik hAP at 10.0.0.9") {
		t.Errorf("%q", got)
	}
	if got := r.told(lviv); got != "" {
		t.Errorf("told to a channel of one site: %q", got)
	}
	if l := r.List(10); len(l) != 1 || l[0].Kind != KindFound || l[0].DeviceID != "" || l[0].open() {
		t.Errorf("%+v", l)
	}
	r.Found("a", "10.0.0.10", "Found on the network: one")
	r.Found("b", "10.0.0.11", "Found on the network: two")
	if got := r.told(all); !strings.Contains(got, "Found on the network (3): a, b, gate") {
		t.Errorf("%q", got)
	}
	rules := r.Rules()
	for i := range rules {
		rules[i].On = rules[i].Kind != KindFound
	}
	if err := r.SetRules(rules); err != nil {
		t.Fatal(err)
	}
	r.Found("c", "10.0.0.12", "Found on the network: three")
	if n := len(r.List(10)); n != 3 {
		t.Errorf("%d alerts with the rule off", n)
	}
}

func TestMuteLimits(t *testing.T) {
	r := newRig(t)
	now := time.Now()
	for _, m := range []Mute{{Scope: "all", Until: now.Add(-time.Hour)}, {Scope: "all", Until: now.AddDate(1, 0, 0)}, {Scope: "device", DeviceID: "x", Until: now.Add(time.Hour)}, {Until: now.Add(time.Hour)}} {
		if _, err := r.AddMute(m); err == nil {
			t.Errorf("taken: %+v", m)
		}
	}
	m, err := r.AddMute(Mute{Scope: "site", Site: "Lviv", Until: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if m, err = r.AddMute(Mute{Scope: "site", Site: "Lviv", Until: now.Add(2 * time.Hour)}); err != nil || len(r.Mutes()) != 1 {
		t.Errorf("the second mute of a site replaces the first: %v %+v", err, r.Mutes())
	}
	if r.RemoveMute(m.ID); len(r.Mutes()) != 0 {
		t.Error("not removed")
	}
}

// A site loses its power: one message, not twenty. And it waits while the channel does not answer.
func TestStormAndRetry(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	broken := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		mu.Lock()
		defer mu.Unlock()
		if broken {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		mac := hmac.New(sha256.New, []byte("sesame"))
		mac.Write([]byte(q.Header.Get("X-NetToolBox-Timestamp") + "." + string(b)))
		if q.Header.Get("X-NetToolBox-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Error("bad signature")
		}
		bodies = append(bodies, string(b))
	}))
	defer srv.Close()
	r := newRig(t)
	ch := r.hook(Channel{Config: map[string]string{"url": srv.URL}, Secrets: map[string]string{"key": "sesame"}})
	for i := range 40 {
		r.poll(r.device(fmt.Sprintf("S%d", i+1), ""), 120+i/2, 0, "offline@0")
	}
	idle := func() {
		for range 200 {
			r.mu.Lock()
			n := len(r.busy)
			r.mu.Unlock()
			if n == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("still sending")
	}
	ctx := context.Background()
	r.deliver(ctx, r.now.Add(settle-time.Second))
	if len(r.busy) != 0 {
		t.Fatal("sent before things settled")
	}
	r.deliver(ctx, r.now.Add(settle))
	idle()
	h := r.Channels()[0].Health
	if !strings.Contains(h.Error, "502") || h.Waiting != 40 {
		t.Fatalf("%+v", h)
	}
	for _, d := range r.outbox { // the rig's clock is not the real one
		d.Born = time.Now().Add(-time.Minute)
	}
	r.deliver(ctx, time.Now().UTC().Add(5*time.Second)) // not yet
	if len(r.busy) != 0 {
		t.Fatal("no pause after a failure")
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	r.deliver(ctx, time.Now().UTC().Add(time.Minute))
	idle()
	if h = r.Channels()[0].Health; h.Error != "" || h.Waiting != 0 || h.SentAt.IsZero() {
		t.Fatalf("%+v", h)
	}
	if len(bodies) != 1 {
		t.Fatalf("%d messages", len(bodies))
	}
	var got struct {
		Text   string
		Alerts []struct{ Device, Status, Kind string }
	}
	if err := json.Unmarshal([]byte(bodies[0]), &got); err != nil || len(got.Alerts) != 40 || got.Alerts[0].Status != "open" {
		t.Fatal(err, bodies[0])
	}
	if !strings.HasPrefix(got.Text, "Not answering (40): S1, S2,") || !strings.HasSuffix(got.Text, " and 10 more") {
		t.Errorf("text %q", got.Text)
	}
	// A message nobody took for a day is dropped, and so are those of a removed channel.
	r.outbox = []*delivery{{Channel: ch, Alert: 1, Born: time.Now().Add(-25 * time.Hour)}, {Channel: "gone", Alert: 1, Born: time.Now()}}
	r.deliver(ctx, time.Now())
	if len(r.outbox) != 0 {
		t.Errorf("%d left", len(r.outbox))
	}
}

func TestTelegramAndNtfy(t *testing.T) {
	var path, body, auth string
	answer, status := `{"ok":true}`, 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		path, body, auth = q.URL.Path, string(b), q.Header.Get("Authorization")
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	r := newRig(t)
	ctx := context.Background()
	tg := Channel{Type: "telegram", On: true, Config: map[string]string{"server": srv.URL}, Secrets: map[string]string{"token": "123:SECRET"}}
	if _, err := r.SaveChannel(tg); err == nil || !strings.Contains(err.Error(), "chat") {
		t.Errorf("no chat: %v", err)
	}
	answer = `{"ok":true,"result":[{"update_id":1,"message":{"chat":{"id":77,"first_name":"Олена"}}},{"update_id":2,"my_chat_member":{"chat":{"id":-100,"title":"NOC"}}}]}`
	if err := r.Test(ctx, tg); err == nil || !strings.Contains(err.Error(), "77 (Олена)") || !strings.Contains(err.Error(), "-100 (NOC)") {
		t.Errorf("chats: %v", err)
	}
	tg.Config["chat"], tg.Config["thread"] = "77", "5"
	if err := r.Test(ctx, tg); err != nil || path != "/bot123:SECRET/sendMessage" || !strings.Contains(body, `"message_thread_id":5`) || !strings.Contains(body, `"chat_id":"77"`) {
		t.Errorf("%v %s %s", err, path, body)
	}
	answer, status = `{"ok":false,"description":"Too Many Requests: 123:SECRET","parameters":{"retry_after":35}}`, 429
	err := r.Test(ctx, tg)
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "Too Many") || retryAfter(err) != 35*time.Second {
		t.Errorf("%v, wait %v", err, retryAfter(err))
	}
	srv2 := httptest.NewServer(nil)
	srv2.Close()
	tg.Config["server"] = srv2.URL
	if err := r.Test(ctx, tg); err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "refused") {
		t.Errorf("unreachable: %v", err)
	}

	// The saved token stays on the disk sealed, is not shown, and is used when the form leaves it out.
	v, err := r.SaveChannel(tg)
	if err != nil {
		t.Fatal(err)
	}
	shown, _ := json.Marshal(r.Channels())
	disk, _ := os.ReadFile(filepath.Join(r.dir, "alerts.json"))
	if strings.Contains(string(shown)+string(disk), "SECRET") || !strings.Contains(string(shown), `"secretsSet":["token"]`) || strings.Contains(string(shown), `"secrets":`) {
		t.Errorf("%s\n%s", shown, disk)
	}
	answer, status = `{"ok":true}`, 200
	tg.ID, tg.Secrets, tg.Config["server"] = v.ID, nil, srv.URL
	if err := r.Test(ctx, tg); err != nil || path != "/bot123:SECRET/sendMessage" {
		t.Errorf("saved token: %v %s", err, path)
	}

	// A document, with its caption.
	f := File{Subject: "Weekly", Text: "All is well.", Name: "звіт.html", Type: "text/html", Data: []byte("<html>")}
	if _, err := r.SaveChannel(tg); err != nil {
		t.Fatal(err)
	}
	if err := r.SendFile(ctx, v.ID, f); err != nil || path != "/bot123:SECRET/sendDocument" || !strings.Contains(body, "Weekly\n\nAll is well.") || !strings.Contains(body, "<html>") || !strings.Contains(body, "звіт.html") {
		t.Errorf("%v %s %s", err, path, body)
	}
	tg.On = false
	r.SaveChannel(tg)
	if err := r.SendFile(ctx, v.ID, f); err == nil {
		t.Error("sent through a channel that is off")
	}
	if err := r.SendFile(ctx, r.hook(Channel{}), f); err == nil {
		t.Error("a webhook took a file")
	}

	nt := Channel{Type: "ntfy", Config: map[string]string{"server": srv.URL, "topic": "noc"}, Secrets: map[string]string{"token": "tk_1234"}}
	if err := r.Test(ctx, nt); err != nil || path != "/" || auth != "Bearer tk_1234" || !strings.Contains(body, `"topic":"noc"`) {
		t.Errorf("%v %s %s %s", err, path, auth, body)
	}
	nt.Config["server"] = "ntfy.sh"
	if err := r.Test(ctx, nt); err == nil {
		t.Error("an address without https:// was taken")
	}
}

// A mail server that takes one message.
func mailServer(t *testing.T, auth string) (addr string, got chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var all strings.Builder
		say := func(s string) { fmt.Fprintf(c, "%s\r\n", s) }
		say("220 mail")
		in := bufio.NewScanner(c)
		data := false
		for in.Scan() {
			l := in.Text()
			all.WriteString(l + "\n")
			switch {
			case data && l == ".":
				data = false
				say("250 ok")
				got <- all.String()
			case data:
			case strings.HasPrefix(l, "EHLO"):
				say("250-mail")
				say("250 AUTH " + auth)
			case l == "AUTH LOGIN":
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
			case l == base64.StdEncoding.EncodeToString([]byte("bob")):
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
			case strings.HasPrefix(l, "AUTH") || l == base64.StdEncoding.EncodeToString([]byte("pa55")):
				say("235 welcome")
			case l == "DATA":
				data = true
				say("354 go on")
			case l == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestEmail(t *testing.T) {
	r := newRig(t)
	for _, auth := range []string{"PLAIN LOGIN", "LOGIN"} {
		addr, got := mailServer(t, auth)
		c := conf{"host": addr, "security": "None", "username": "bob", "password": "pa55", "from": "NetToolBox <ntb@example.com>", "to": "a@example.com, Б <b@example.com>"}
		err := sendEmail(context.Background(), c, message{subject: "Магазин: not answering", body: "Перший рядок\nsecond line " + strings.Repeat("довгий ", 40)})
		if err != nil {
			t.Fatal(auth, err)
		}
		raw := <-got
		head, body, _ := strings.Cut(raw[strings.Index(raw, "DATA\n")+5:], "\n\n")
		text, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSuffix(strings.TrimSpace(body), "."), "\n", ""))
		if err != nil || !strings.HasPrefix(string(text), "Перший рядок\r\nsecond line") {
			t.Errorf("%s: body %q %v", auth, text, err)
		}
		_, subj, _ := strings.Cut(head, "Subject: ")
		subj, _, _ = strings.Cut(subj, "\nDate:")
		if s, err := new(mime.WordDecoder).DecodeHeader(strings.ReplaceAll(subj, "\n", "")); err != nil || s != "NetToolBox: Магазин: not answering" {
			t.Errorf("%s: subject %q %v", auth, s, err)
		}
		for _, want := range []string{"RCPT TO:<a@example.com>", "RCPT TO:<b@example.com>", "MAIL FROM:<ntb@example.com>"} {
			if !strings.Contains(raw, want) {
				t.Errorf("%s: no %s", auth, want)
			}
		}
	}
	to, got := mailServer(t, "PLAIN")
	page := strings.Repeat("<p>Звіт</p>", 50)
	if err := sendEmail(context.Background(), conf{"host": to, "security": "None", "from": "ntb@example.com", "to": "a@example.com"},
		message{subject: "Weekly", body: "All is well.", file: &File{Name: "звіт.html", Type: "text/html; charset=utf-8", Data: []byte(page)}}); err != nil {
		t.Fatal(err)
	}
	raw := <-got
	m, err := mail.ReadMessage(strings.NewReader(raw[strings.Index(raw, "DATA\n")+5:]))
	if err != nil {
		t.Fatal(err)
	}
	_, params, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	parts := multipart.NewReader(m.Body, params["boundary"])
	for i, want := range []string{"All is well.\r\n", page} {
		p, err := parts.NextPart()
		if err != nil {
			t.Fatal(i, err)
		}
		b, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
		if err != nil || string(b) != want || i == 1 && p.FileName() != "звіт.html" {
			t.Errorf("part %d: %v %q %q", i, err, p.FileName(), b)
		}
	}
	addr, _ := mailServer(t, "PLAIN")
	c := Channel{Type: "email", Config: map[string]string{"host": addr, "from": "ntb@example.com", "to": "a@example.com"}}
	if err := r.Test(context.Background(), c); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("a server without encryption: %v", err)
	}
	for _, bad := range []string{"nobody", "a@example.com\r\nBcc: x@example.com"} {
		c.Config["to"] = bad
		if _, err := r.SaveChannel(c); err == nil {
			t.Errorf("taken: %q", bad)
		}
	}
}

func TestCompose(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 21, 12, m, 0, 0, time.Local) }
	mk := func(dev, kind string, over bool) line {
		l := line{Alert: Alert{Device: dev, Kind: kind, Text: "Memory 95% used", Start: at(0)}, begun: !over, over: over}
		if over {
			l.End = at(14)
		}
		return l
	}
	at3 := func(dev string) line {
		l := mk(dev, "offline", false)
		l.Site = "Lviv"
		return l
	}
	for want, lines := range map[string][]line{
		"A: answers again after 14 min":                 {mk("A", "offline", true)},
		"A: memory 95% used since 12:00":                {mk("A", "memory", false)},
		"A: restarted at 12:00":                         {mk("A", "restart", false)},
		"Not answering (2): A, B\nAnswers again (1): C": {mk("A", "offline", false), mk("B", "offline", false), mk("C", "offline", true)},
		"Not answering in Lviv (3): A2, A10, B":         {at3("A10"), at3("B"), at3("A2")},
		"Restarted (1): A\nAnswers again (1): A":        {mk("A", "restart", false), mk("A", "offline", true)},
	} {
		if got := compose(lines, at(30)).body; got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if s := clip("Привіт", 8); s != "Пр…" {
		t.Errorf("clip %q", s)
	}
}

func TestDesktop(t *testing.T) {
	r := newRig(t)
	has := func() bool {
		return slices.ContainsFunc(r.ChannelTypes(), func(c ChannelType) bool { return c.ID == TypeDesktop })
	}
	if has() {
		t.Error("a server offers notifications of the system")
	}
	if err := r.Test(context.Background(), Channel{Type: TypeDesktop}); err == nil {
		t.Error("a server sent one")
	}
	var got []string
	fail := false
	show := func(title, text, path string) error {
		if fail {
			return fmt.Errorf("no")
		}
		got = append(got, title+"|"+text+"|"+path)
		return nil
	}
	if err := r.OnDesktop(show); err != nil {
		t.Fatal(err)
	}
	list := r.Channels()
	if !has() || len(list) != 1 || list[0].Type != TypeDesktop || !list[0].On || !list[0].Recovery || list[0].Name != "This computer" {
		t.Fatalf("%+v", list)
	}
	ch := list[0].ID
	if err := r.Test(context.Background(), Channel{Type: TypeDesktop}); err != nil || strings.Join(got, "") != "NetToolBox|Test message. Alerts will arrive here.|/alerts" {
		t.Error(err, got)
	}

	// A message as it is sent.
	send := func() string {
		t.Helper()
		got = nil
		r.mu.Lock()
		c := r.channels[0]
		m := compose(r.lines(r.outbox), r.now)
		r.outbox = nil
		r.mu.Unlock()
		if err := r.send(context.Background(), c, m); err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, "")
	}
	a, b := r.device("A", "Lviv"), r.device("B", "")
	r.now = t0
	clock := t0.Local().Format("15:04")
	r.poll(a, 200, 0, "offline@0")
	if s := send(); s != "A (Lviv)|Not answering since "+clock+"|/devices/"+a.ID {
		t.Error(s)
	}
	r.poll(b, 200, 0, "offline@0")
	r.poll(r.device("C", ""), 200, 0, "offline@0")
	if s := send(); s != "Not answering: 2 devices|Not answering (2): B, C|/alerts" {
		t.Error(s)
	}
	for kind, page := range map[string]string{KindLog: "/logs/messages/" + a.ID, KindChange: "/devices/" + a.ID} {
		r.Event(a.ID, kind, "Text")
		if s := send(); !strings.HasSuffix(s, "|"+page) {
			t.Error(kind, s)
		}
	}
	r.Found("X", "10.0.0.7", "New device")
	if s := send(); !strings.HasSuffix(s, "|/found") {
		t.Error(s)
	}
	if page(Alert{Kind: KindExposed, DeviceID: "d"}) != "/updates/services/d" || page(Alert{Kind: KindVulnerable, DeviceID: "d"}) != "/updates/vulnerabilities/d" || page(Alert{Kind: "x"}) != "/alerts" {
		t.Error("pages")
	}
	fail = true
	if err := r.Test(context.Background(), Channel{Type: TypeDesktop}); err == nil || err.Error() != "no" {
		t.Error(err)
	}

	// Removed: it does not come back by itself.
	if err := r.DeleteChannel(ch); err != nil {
		t.Fatal(err)
	}
	r.open()
	if err := r.OnDesktop(show); err != nil || len(r.Channels()) != 0 {
		t.Error(err, r.Channels())
	}
	// The data of the app, opened by a server: the channel keeps its name and says what is wrong.
	if _, err := r.SaveChannel(Channel{Type: TypeDesktop, On: true}); err != nil {
		t.Fatal(err)
	}
	r.open()
	if !has() {
		t.Error("a channel without a type")
	}
}

func TestGroups(t *testing.T) {
	r := newRig(t)
	in := func(site, group string) inventory.Device {
		d := r.device(site+group, site)
		list, err := r.store.Label(inventory.Labels{IDs: []string{d.ID}, Group: &group})
		if err != nil {
			t.Fatal(err)
		}
		return list[0]
	}
	lviv, office, other, none := in("Lviv", "Roof"), in("Office", "Roof"), in("Office", "Cellar"), in("Lviv", "")
	id := r.hook(Channel{Name: "Roofs", Sites: []string{"Kyiv"}, Groups: []inventory.Group{{Site: "Office", Name: "Roof"}}})
	r.open() // the groups are kept
	for _, c := range r.channels {
		if c.ID != id {
			continue
		}
		for _, tc := range []struct {
			d    inventory.Device
			want bool
		}{{lviv, false}, {office, true}, {other, false}, {none, false}, {inventory.Device{Site: "Kyiv"}, true}} {
			if c.wants(&Alert{Level: model.LevelFault}, tc.d) != tc.want {
				t.Errorf("%s/%s", tc.d.Site, tc.d.Group)
			}
		}
		return
	}
	t.Error("no channel")
}
