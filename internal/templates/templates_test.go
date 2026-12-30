package templates

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros"
	"nettoolbox/internal/drivers/routeros/rostest"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
)

type bench struct {
	t     *testing.T
	s     *Service
	dir   string
	deps  Deps
	store *inventory.Store
	open  map[string]driver.Session
	off   map[string]bool
	said  map[string]string
	mocks []*rostest.Server
}

func (b *bench) Session(id string) (driver.Session, error) {
	if s := b.open[id]; s != nil {
		return s, nil
	}
	return nil, driver.ErrUnreachable
}

func (b *bench) Last(id string) model.Snapshot {
	if b.off[id] {
		return model.Snapshot{State: model.StateOffline}
	}
	return model.Snapshot{State: model.StateOnline}
}

func (b *bench) Trouble(id, kind, text string, _ time.Time) { b.said[id] = text }

func newBench(t *testing.T) *bench {
	b := &bench{t: t, dir: t.TempDir(), open: map[string]driver.Session{}, off: map[string]bool{}, said: map[string]string{}}
	box, err := secrets.Open(b.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if b.store, err = inventory.Open(b.dir, box); err != nil {
		t.Fatal(err)
	}
	b.deps = Deps{Box: box, Store: b.store, Monitor: b, Alerts: b}
	b.again()
	return b
}

// again: the app is started anew.
func (b *bench) again() {
	s, err := New(b.dir, b.deps)
	if err != nil {
		b.t.Fatal(err)
	}
	s.pause = time.Millisecond
	b.s = s
}

func (b *bench) router(name, site string, tags ...string) (inventory.Device, driver.Session) {
	b.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { ln.Close() })
	srv := &rostest.Server{User: "admin", Password: "pw"}
	b.mocks = append(b.mocks, srv)
	go srv.Serve(ln)
	d, err := b.store.Create(inventory.Input{Driver: "routeros", Host: ln.Addr().String(), Name: name, Site: site, Tags: tags})
	if err != nil {
		b.t.Fatal(err)
	}
	sess, err := routeros.Driver{}.Open(driver.Target{Host: ln.Addr().String(), Config: map[string]any{"username": "admin"}, Secrets: map[string]string{"password": "pw"}})
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(sess.Close)
	b.open[d.ID] = sess
	return d, sess
}

// settle ticks until nothing is left to check.
func (b *bench) settle() {
	b.t.Helper()
	for range 1000 {
		b.s.tick(context.Background())
		b.s.wg.Wait()
		b.s.mu.Lock()
		left := len(b.s.queue)
		b.s.mu.Unlock()
		if left == 0 {
			b.s.tick(context.Background())
			return
		}
	}
	b.t.Fatal("the checks do not end")
}

func (b *bench) save(t Template) *Template {
	b.t.Helper()
	out, err := b.s.Save(t, "Anna")
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

func (b *bench) row(tmpl, device string) Row {
	b.t.Helper()
	_, rows, err := b.s.Get(tmpl)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == device {
			return r
		}
	}
	b.t.Fatalf("the template is not for %s", device)
	return Row{}
}

func single(path string, menu []string, values map[string]any) Section {
	return Section{Wanted: snapshots.Wanted{Path: path, Menu: menu, Title: "Settings", Kind: config.Single, Values: values}}
}

func rules(entries ...map[string]any) Section {
	return Section{Wanted: snapshots.Wanted{Path: "/ip/firewall/filter", Menu: []string{"IP", "Firewall", "Filter rules"}, Title: "Filter rules",
		Kind: config.Collection, Entries: entries, Key: []string{"comment"}, Ordered: true}}
}

func apply(b *bench, t *Template, d inventory.Device) (string, string, bool, error) {
	ctx := context.Background()
	return b.s.Apply(ctx, ctx, t.ID, t.Rev, d, true, func() error { return nil }, func(string) {})
}

func read(t *testing.T, s driver.Session, path string) any {
	t.Helper()
	v, err := s.(driver.Configurable).ConfigRead(context.Background(), path, false)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDriftAndBack(t *testing.T) {
	b := newBench(t)
	shop, sess := b.router("Shop 1", "Lviv")
	b.router("Elsewhere", "Office")
	tm := b.save(Template{Name: " Base  ", Driver: "routeros", Scope: Scope{Sites: []string{"Lviv"}}, Watch: true, Sections: []Section{
		single("/system/ntp/client", []string{"System", "NTP client"}, map[string]any{"enabled": true, "servers": "10.0.0.1"}),
		single("/system/identity", []string{"System", "Identity"}, map[string]any{"name": "{{name}}"}),
		rules(
			map[string]any{"chain": "input", "action": "accept", "protocol": "icmp", "comment": "defconf: accept ICMP", "enabled": true},
			map[string]any{"chain": "input", "action": "accept", "src-address": "10.0.0.0/8", "comment": "office", "enabled": true},
			map[string]any{"chain": "input", "action": "drop", "comment": "drop all from WAN", "enabled": true},
		),
	}})
	if tm.Name != "Base" || tm.Rev != 1 || tm.By != "Anna" {
		t.Errorf("%+v", tm)
	}
	if o := b.s.Overview(); len(o.Templates) != 1 || len(o.Templates[0].Devices) != 1 || o.Templates[0].Devices[0].State != Unchecked {
		t.Errorf("%+v", o)
	}
	b.settle()
	r := b.row(tm.ID, shop.ID)
	if r.State != Drift || r.Count != 4 || r.Fixable != 4 || r.Since.IsZero() {
		f, _ := b.s.Found(tm.ID, shop.ID)
		t.Fatalf("%+v %+v", r, f)
	}
	if b.said[shop.ID] != "Differs from the template “Base” in 4 places" || len(b.said) != 1 {
		t.Errorf("%q", b.said)
	}

	// What was found outlives a restart, and is told again.
	clear(b.said)
	b.again()
	b.settle()
	if b.row(tm.ID, shop.ID).Count != 4 || b.said[shop.ID] == "" {
		t.Errorf("after a restart: %+v %q", b.row(tm.ID, shop.ID), b.said)
	}

	text, out, skip, err := apply(b, tm, shop)
	if err != nil || skip || text != "Changed in 4 places" {
		t.Fatalf("%q %q %v %v", text, out, skip, err)
	}
	for _, want := range []string{"Add IP / Firewall / Filter rules", "Move IP / Firewall / Filter rules", "Change System / NTP client"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	// New rules and their order are one change for the undo, and nothing of it is left.
	saves := 0
	for _, c := range b.mocks[0].Asked() {
		if c == "/system/backup/save" {
			saves++
		}
	}
	if left := b.mocks[0].Scheduled(); saves != 1 || len(left) > 0 || len(b.mocks[0].Files()) > 0 {
		t.Errorf("%d backups, left: %v %v", saves, left, b.mocks[0].Files())
	}
	var order []string
	for _, e := range read(t, sess, "/ip/firewall/filter").([]map[string]any) {
		order = append(order, e["comment"].(string))
	}
	if got := strings.Join(order, "; "); got != "defconf: accept established,related,untracked; defconf: drop invalid; defconf: accept ICMP; office; drop all from WAN" {
		t.Errorf("order %s", got)
	}
	if n := read(t, sess, "/system/identity").(map[string]any)["name"]; n != "Shop 1" {
		t.Errorf("name %v", n)
	}
	b.settle()
	if r := b.row(tm.ID, shop.ID); r.State != Match || b.said[shop.ID] != "" {
		t.Errorf("%+v %q", r, b.said)
	}
	if text, _, skip, err := apply(b, tm, shop); err != nil || !skip || text != "Matches already" {
		t.Errorf("%q %v %v", text, skip, err)
	}

	// Changed on the device: found by the next check of the schedule, not before.
	if _, err := sess.(driver.Configurable).ConfigWrite(context.Background(), "PUT", "/system/ntp/client", map[string]any{"servers": "8.8.8.8"}); err != nil {
		t.Fatal(err)
	}
	b.settle()
	if r := b.row(tm.ID, shop.ID); r.State != Match {
		t.Errorf("looked too early: %+v", r)
	}
	b.s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	b.off[shop.ID] = true
	b.settle()
	if r := b.row(tm.ID, shop.ID); r.State != Match {
		t.Errorf("a device that is off: %+v", r)
	}
	b.off[shop.ID] = false
	b.settle()
	f, err := b.s.Found(tm.ID, shop.ID)
	if err != nil || len(f.Changes) != 1 || f.Changes[0].Before != "10.0.0.1" || f.Changes[0].After != "8.8.8.8" {
		t.Errorf("%+v %v", f, err)
	}

	// A job made before the template was changed does nothing.
	next := *tm
	next.Watch = false
	next.Sections = next.Sections[1:2]
	if b.save(next); b.s.list[0].Rev != 2 {
		t.Error(b.s.list[0].Rev)
	}
	if _, err := b.s.Save(next, ""); err == nil {
		t.Error("an old copy was saved over a newer one")
	}
	if _, _, _, err := apply(b, tm, shop); !errors.Is(err, ErrChanged) {
		t.Error(err)
	}
	b.settle()
	if b.said[shop.ID] != "" {
		t.Errorf("a template nobody watches: %q", b.said)
	}
	if _, err := b.s.Remove(tm.ID); err != nil {
		t.Fatal(err)
	}
	b.settle()
	if len(b.s.st.Results) != 0 {
		t.Error("results of a removed template are kept")
	}
}

func TestOnlyTheseEntries(t *testing.T) {
	b := newBench(t)
	d, sess := b.router("R", "")
	users := Section{Wanted: snapshots.Wanted{Path: "/user", Menu: []string{"System", "Users"}, Title: "Users", Kind: config.Collection,
		Key: []string{"name"}, Only: true, Entries: []map[string]any{{"name": "noc", "group": "read", "password": "s3cret-pw"}}}}
	static := Section{Wanted: snapshots.Wanted{Path: "/ip/dns/static", Menu: []string{"IP", "DNS"}, Title: "Static entries", Kind: config.Collection, Only: true}}
	tm := b.save(Template{Name: "Strict", Driver: "routeros", Scope: Scope{Devices: []string{d.ID}}, Watch: true, Sections: []Section{users, static}})
	b.settle()
	f, _ := b.s.Found(tm.ID, d.ID)
	if len(f.Changes) != 3 {
		t.Fatalf("%+v", f)
	}
	for _, c := range f.Changes {
		if strings.Contains(c.Before+c.After, "s3cret") {
			t.Errorf("a password is told: %+v", c)
		}
		if (c.Item == "admin") != (c.Blocked != "") {
			t.Errorf("%+v", c)
		}
	}
	text, _, _, err := apply(b, tm, d)
	if err != nil || text != "Changed in 2 places; 1 can only be changed on the device" {
		t.Fatalf("%q %v", text, err)
	}
	if l := read(t, sess, "/user").([]map[string]any); len(l) != 2 || l[0]["name"] != "admin" || l[1]["name"] != "noc" {
		t.Errorf("users %v", l)
	}
	if l := read(t, sess, "/ip/dns/static").([]map[string]any); len(l) != 0 {
		t.Errorf("static %v", l)
	}

	// Nothing of it is written in the clear.
	filepath.WalkDir(b.dir, func(p string, e os.DirEntry, _ error) error {
		if !e.IsDir() {
			if x, _ := os.ReadFile(p); strings.Contains(string(x), "s3cret") {
				t.Errorf("%s tells the password", p)
			}
		}
		return nil
	})
}

func TestWhatCannotBeDone(t *testing.T) {
	b := newBench(t)
	d, sess := b.router("R", "", "Core")
	tm := b.save(Template{Name: "A", Driver: "routeros", Scope: Scope{Tags: []string{"core"}}, Watch: true, Sections: []Section{
		single("/system/ntp/client", []string{"System", "NTP client"}, map[string]any{"mode": "never"}),
		single("/ip/cloud", []string{"IP", "Cloud"}, map[string]any{"ddns-enabled": true}),
	}})
	b.settle()
	if r := b.row(tm.ID, d.ID); r.State != Drift || r.Skipped != 1 {
		t.Errorf("%+v", r)
	}
	_, out, _, err := apply(b, tm, d)
	if err == nil || !strings.Contains(out, "does not match") {
		t.Errorf("%v\n%s", err, out)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, _, _, err := b.s.Apply(context.Background(), ctx, tm.ID, tm.Rev, d, true, func() error { return nil }, func(string) {}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	refused := errors.New("no room")
	ctx = context.Background()
	if _, _, _, err := b.s.Apply(ctx, ctx, tm.ID, tm.Rev, d, true, func() error { return refused }, func(string) {}); !errors.Is(err, refused) {
		t.Error(err)
	}

	// {{site}} without a site is no difference: it cannot be told.
	tm.Sections = []Section{single("/system/identity", []string{"System", "Identity"}, map[string]any{"name": "{{site}}"})}
	tm = b.save(*tm)
	b.settle()
	if r := b.row(tm.ID, d.ID); r.State != Failed || r.Count != 0 || !strings.Contains(r.Error, "no site") {
		t.Errorf("%+v", r)
	}
	sess.Close()
	delete(b.open, d.ID)
	if n, err := b.s.Check(tm.ID, []string{d.ID}); n != 1 || err != nil {
		t.Error(n, err)
	}
	b.settle()
	b.off[d.ID] = true
	if _, err := b.s.Check(tm.ID, []string{d.ID}); err == nil {
		t.Error("a check of a device that is off")
	}
	other, _ := b.router("Other", "")
	if _, _, err := b.s.Fits(tm.ID, []inventory.Device{other}); err == nil {
		t.Error("it is not for a device without the tag")
	}
}

func TestSaveRefuses(t *testing.T) {
	b := newBench(t)
	ok := func() Template {
		return Template{Name: "X", Driver: "routeros", Scope: Scope{All: true, Sites: []string{"dropped"}}, Sections: []Section{
			single("/ip/dns", []string{"IP", "DNS"}, map[string]any{"servers": "1.1.1.1"})}}
	}
	for what, change := range map[string]func(*Template){
		"no name":      func(t *Template) { t.Name = " " },
		"no driver":    func(t *Template) { t.Driver = "x" },
		"nothing":      func(t *Template) { t.Sections = nil },
		"for nobody":   func(t *Template) { t.Scope = Scope{} },
		"empty":        func(t *Template) { t.Sections[0].Values = nil },
		"field":        func(t *Template) { t.Sections[0].Values["servers"] = "{{nam}}" },
		"path":         func(t *Template) { t.Sections[0].Path = "/a/../b" },
		"twice":        func(t *Template) { t.Sections = append(t.Sections, t.Sections[0]) },
		"unknown kind": func(t *Template) { t.Sections[0].Kind = config.Action },
		"no key":       func(t *Template) { t.Sections = append(t.Sections, rules(map[string]any{"chain": "input"})) },
		"one key": func(t *Template) {
			t.Sections = append(t.Sections, rules(map[string]any{"comment": "a"}, map[string]any{"comment": "a", "chain": "input"}))
		},
		"no entries": func(t *Template) { t.Sections = append(t.Sections, rules()) },
		"unknown id": func(t *Template) { t.ID = "0123456789ab" },
	} {
		x := ok()
		change(&x)
		if _, err := b.s.Save(x, ""); err == nil {
			t.Errorf("%s was saved", what)
		}
	}
	out := b.save(ok())
	if out.Sites != nil {
		t.Errorf("%+v", out.Scope)
	}
	x := ok()
	x.Name = "x"
	if _, err := b.s.Save(x, ""); err == nil {
		t.Error("two templates with one name")
	}
	if err := b.s.SetEvery(6); err != nil {
		t.Error(err)
	}
	b.again()
	if o := b.s.Overview(); o.Every != 6 || len(o.Templates) != 1 {
		t.Errorf("%+v", o)
	}
}

func TestGroupsAndFields(t *testing.T) {
	b := newBench(t)
	in, sess := b.router("In", "Lviv")
	out, _ := b.router("Out", "Lviv")
	f, err := b.store.SaveField(inventory.Field{Name: "Sign", Type: "text"})
	if err != nil {
		t.Fatal(err)
	}
	roof := "Roof"
	if _, err := b.store.Label(inventory.Labels{IDs: []string{in.ID}, Group: &roof, Fields: map[string]string{f.ID: "lv-7"}}); err != nil {
		t.Fatal(err)
	}
	identity := func(name string) []Section {
		return []Section{single("/system/identity", []string{"System", "Identity"}, map[string]any{"name": name})}
	}
	tm := Template{Name: "Signs", Driver: "routeros", Scope: Scope{Groups: []inventory.Group{{Site: "Lviv", Name: "Roof"}}}, Watch: true, Sections: identity("{{group}} {{sign}}")}
	saved := b.save(tm)
	b.settle()
	if n := len(b.s.Overview().Templates[0].Devices); n != 1 {
		t.Errorf("%d devices, and %s is not in the group", n, out.Name)
	}
	in, _ = b.store.Get(in.ID)
	if _, log, _, err := apply(b, saved, in); err != nil {
		t.Fatal(err, log)
	}
	if got := fmt.Sprint(read(t, sess, "/system/identity")); !strings.Contains(got, "Roof lv-7") {
		t.Error(got)
	}
	tm.Name, tm.Sections = "Wrong", identity("{{signs}}")
	if _, err := b.s.Save(tm, ""); err == nil || !strings.Contains(err.Error(), "there is no field {{signs}}") {
		t.Error(err)
	}
	// The field is removed: the device is not set to the bare text.
	if _, err := b.store.DeleteField(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := apply(b, saved, in); err == nil || !strings.Contains(err.Error(), "there is no field {{sign}}") {
		t.Error(err)
	}
	if got := fmt.Sprint(read(t, sess, "/system/identity")); !strings.Contains(got, "Roof lv-7") {
		t.Error(got)
	}
}
