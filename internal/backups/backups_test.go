package backups

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/configs"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
)

// fake is the driver, and every device of it has this one session.
type fake struct {
	mu        sync.Mutex
	config    string
	backupErr error
	exportErr error
	password  string
	backups   int
	exports   int
	hold      chan struct{} // a backup waits for it
	most, now int           // at the same time
}

var dev = &fake{}

func (*fake) Info() driver.Info                            { return driver.Info{ID: "bfake", Vendor: "Test", Name: "Fake"} }
func (f *fake) Open(driver.Target) (driver.Session, error) { return f, nil }
func (*fake) Facts(context.Context) (model.Facts, error)   { return model.Facts{}, nil }
func (*fake) Health(context.Context) (model.Health, error) {
	return model.Health{}, nil
}
func (*fake) Close() {}

func (f *fake) Backup(ctx context.Context, password string) (driver.File, error) {
	f.mu.Lock()
	f.backups++
	f.now++
	f.most = max(f.most, f.now)
	n, err, hold := f.backups, f.backupErr, f.hold
	f.password = password
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	f.mu.Lock()
	f.now--
	f.mu.Unlock()
	return driver.File{Name: "backup.bin", Data: []byte(fmt.Sprintf("backup\x00\xff\n%d", n))}, err
}

func (f *fake) ExportConfig(context.Context) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exports++
	return f.config, ".rsc", f.exportErr
}

func init() { driver.Register(dev) }

type told struct {
	mu      sync.Mutex
	trouble map[string]string
	events  []string
}

func (t *told) Trouble(id, _, text string, _ time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.trouble[id] = text
}
func (t *told) Event(_, _, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, text)
}

type rig struct {
	*Service
	t      *testing.T
	dir    string
	clock  time.Time
	states map[string]model.State
	told   *told
}

func at(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, time.Local) }

func newRig(t *testing.T) *rig {
	*dev = fake{config: "/ip address\nadd address=10.0.0.1/24 interface=ether1\n"}
	r := &rig{t: t, dir: t.TempDir(), clock: at(20, 12, 0), states: map[string]model.State{}, told: &told{trouble: map[string]string{}}}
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
	mon := monitor.New(store)
	r.Service, err = New(r.dir, Deps{Box: box, Store: store, Monitor: mon, Configs: configs.New(r.dir, box), Snaps: snapshots.New(r.dir, box, mon), Alerts: r.told})
	if err != nil {
		r.t.Fatal(err)
	}
	r.now = func() time.Time { return r.clock }
	r.answer = func(id string) model.State {
		if s, ok := r.states[id]; ok {
			return s
		}
		return model.StateOnline
	}
}

func (r *rig) device(name, site string) string {
	r.t.Helper()
	d, err := r.Store.Create(inventory.Input{Driver: "bfake", Host: strings.ReplaceAll(name, " ", "") + ".lan", Name: name, Site: site})
	if err != nil {
		r.t.Fatal(err)
	}
	// Devices are made "now"; the rig lives in its own time.
	return d.ID
}

func (r *rig) plan(p Plan) Plan {
	r.t.Helper()
	d := defaultPlan()
	p.On, p.Files, p.Versions, p.At = true, true, true, d.At
	if p.KeepFiles == 0 {
		p.KeepFiles, p.KeepVersions = 3, 3
	}
	p, err := r.SetPlan(p)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

// run lets the schedule work at a moment until nothing is left to do.
func (r *rig) run(when time.Time) {
	r.t.Helper()
	r.clock = when
	for range 100 {
		r.tick(context.Background())
		r.wg.Wait()
		r.mu.Lock()
		n := len(r.queue) + len(r.running)
		r.mu.Unlock()
		if n == 0 {
			return
		}
	}
	r.t.Fatal("it never ends")
}

func (r *rig) state(id string) DeviceState {
	for _, d := range r.Overview().Devices {
		if d.ID == id {
			return d
		}
	}
	r.t.Fatal("no such device")
	return DeviceState{}
}

func TestSlots(t *testing.T) {
	daily, sunday := Plan{At: "03:00"}, Plan{At: "03:00", Weekly: true, Weekday: 0} // 20 December 2026 is a Sunday
	for _, c := range []struct {
		p               Plan
		now, slot, next time.Time
	}{
		{daily, at(21, 2, 59), at(20, 3, 0), at(21, 3, 0)},
		{daily, at(21, 3, 0), at(21, 3, 0), at(22, 3, 0)},
		{sunday, at(20, 2, 0), at(13, 3, 0), at(20, 3, 0)},
		{sunday, at(26, 23, 0), at(20, 3, 0), at(27, 3, 0)},
	} {
		if s, n := c.p.slot(c.now), c.p.next(c.now); !s.Equal(c.slot) || !n.Equal(c.next) {
			t.Errorf("%v: %v and %v, want %v and %v", c.now, s, n, c.slot, c.next)
		}
	}
}

// The devices of the tests are created by the real clock, so the rig runs in the days after it.
func later(days, hour, min int) time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day()+days, hour, min, 0, 0, time.Local)
}

func TestNight(t *testing.T) {
	r := newRig(t)
	r.clock = later(0, 23, 59)
	id := r.device("Shop 1", "")
	r.plan(Plan{Scope: "all"})
	if r.run(later(1, 2, 59)); dev.backups != 0 {
		t.Fatal("too early")
	}
	r.run(later(1, 3, 0))
	r.run(later(1, 3, 1))
	r.run(later(1, 23, 0))
	if dev.backups != 1 || dev.exports != 1 || len(r.told.events) != 0 {
		t.Fatalf("%d backups, %d exports, %v", dev.backups, dev.exports, r.told.events)
	}
	if s := r.state(id); s.Status != "" || !s.LastOK.Equal(later(1, 3, 0)) || !s.Next.Equal(later(2, 3, 0)) || s.Files != 1 {
		t.Errorf("%+v", s)
	}

	// The same configuration makes no version; a new one makes one and is told.
	r.run(later(2, 9, 0)) // the computer was off at 3
	dev.config += "add address=10.0.1.1/24 interface=ether2\n"
	r.run(later(3, 3, 0))
	if v, _ := r.Configs.List(id); len(v) != 2 || !v[0].Auto || dev.backups != 3 {
		t.Errorf("versions %+v, %d backups", v, dev.backups)
	}
	if e := r.told.events; len(e) != 1 || e[0] != "Configuration changed: 1 added" {
		t.Errorf("events %q", e)
	}

	// Only three of each stay, and what a person saved is not among those that go.
	mine, _, err := r.Configs.Save(id, "/mine\n", ".rsc", "", "before the move", later(3, 4, 0))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		dev.config += fmt.Sprintf("add address=10.0.%d.1/24\n", i+10)
		r.run(later(4+i, 3, 0))
	}
	v, _ := r.Configs.List(id)
	if len(v) != 4 || v[3].ID != mine.ID || len(r.Files(id)) != 3 {
		t.Errorf("%d versions, %d files", len(v), len(r.Files(id)))
	}

	// All of it is there after a restart of the app, and nothing is done twice.
	n := dev.backups
	r.open()
	r.run(later(8, 12, 0))
	if len(r.Files(id)) != 3 || dev.backups != n {
		t.Errorf("after a restart: %d files, %d backups more", len(r.Files(id)), dev.backups-n)
	}
	m, data, password, err := r.File(id, r.Files(id)[0].ID)
	if err != nil || string(data) != fmt.Sprintf("backup\x00\xff\n%d", n) || password != "" || !strings.HasPrefix(m.Name, "Shop-1_") || !strings.HasSuffix(m.Name, "_0300.bin") {
		t.Errorf("%+v %q %v", m, data, err)
	}
	raw, _ := os.ReadFile(r.files.path(id, m.ID))
	if strings.Contains(string(raw), "backup\x00") {
		t.Error("the file is not sealed")
	}
}

func TestInheritance(t *testing.T) {
	r := newRig(t)
	r.clock = later(0, 23, 59)
	a, b, c := r.device("A", "Lviv"), r.device("B", "Lviv"), r.device("C", "")
	site := r.plan(Plan{Scope: "site", Site: "Lviv"})
	off, err := r.SetPlan(Plan{Scope: "device", DeviceID: b, At: "03:00", KeepFiles: 1, KeepVersions: 1})
	if err != nil {
		t.Fatal(err)
	}
	r.run(later(1, 3, 0))
	if len(r.Files(a)) != 1 || len(r.Files(b))+len(r.Files(c)) != 0 {
		t.Error("only the site has backups, and not the device that is out")
	}
	if r.state(a).Plan != site.ID || r.state(b).Plan != off.ID || r.state(c).Plan != "all" || !r.state(b).Next.IsZero() {
		t.Error("plans are not told right")
	}
	// Made at noon, a plan does not run for the night before.
	r.clock = later(1, 12, 0)
	r.plan(Plan{Scope: "all"})
	if err := r.RemovePlan(off.ID); err != nil {
		t.Fatal(err)
	}
	r.run(later(1, 12, 1))
	if len(r.Files(c)) != 0 {
		t.Error("a new plan reached back")
	}
	if len(r.Files(b)) != 1 {
		t.Error("a device back under the plan of its site missed one there")
	}
	if n, err := r.Start([]string{c}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if n, _ := r.Start([]string{c}); n != 0 {
		t.Error("queued twice")
	}
	r.run(later(1, 12, 2))
	if len(r.Files(c)) != 1 {
		t.Error("by hand")
	}
	if r.RemovePlan("all") == nil {
		t.Error("the plan for all was removed")
	}
	for _, p := range []Plan{{Scope: "all", At: "25:00", KeepFiles: 1, KeepVersions: 1}, {Scope: "all", On: true, At: "03:00", KeepFiles: 1, KeepVersions: 1},
		{Scope: "all", At: "03:00"}, {Scope: "site", At: "03:00", KeepFiles: 1, KeepVersions: 1}, {Scope: "device", DeviceID: "x", At: "03:00", KeepFiles: 1, KeepVersions: 1}} {
		if _, err := r.SetPlan(p); err == nil {
			t.Errorf("taken: %+v", p)
		}
	}
	if err := r.Forget(a); err != nil || len(r.Files(a)) != 0 {
		t.Error("not forgotten", err)
	}
}

func TestFailures(t *testing.T) {
	r := newRig(t)
	r.clock = later(0, 23, 59)
	id := r.device("Shop", "")
	r.plan(Plan{Scope: "all"})

	r.states[id] = model.StateOffline
	r.run(later(1, 3, 0))
	if s := r.state(id); s.Status != "waiting" || dev.backups != 0 || !strings.Contains(r.told.trouble[id], "waiting") {
		t.Fatalf("%+v %q", s, r.told.trouble[id])
	}
	// It answers, but the backup fails; the version is made all the same.
	r.states[id] = model.StateOnline
	dev.backupErr = errors.New("no space left on flash")
	r.run(later(1, 5, 0))
	if s := r.state(id); s.Status != "failed" || s.Error != "No space left on flash" || !s.Retry.Equal(later(1, 5, 10)) || dev.exports != 1 {
		t.Fatalf("%+v, %d exports", s, dev.exports)
	}
	if r.told.trouble[id] != "Backup failed: No space left on flash" {
		t.Errorf("%q", r.told.trouble[id])
	}
	r.run(later(1, 5, 9))
	r.run(later(1, 5, 10))
	r.run(later(1, 5, 39))
	if dev.backups != 2 {
		t.Errorf("%d tries", dev.backups)
	}
	// The app is started again, and tells the trouble again.
	r.told.trouble[id] = ""
	r.open()
	r.run(later(1, 5, 39))
	if r.told.trouble[id] == "" {
		t.Error("the trouble was forgotten")
	}
	dev.backupErr = nil
	r.run(later(1, 5, 40))
	if s := r.state(id); s.Status != "" || dev.exports != 1 || r.told.trouble[id] != "" || s.Files != 1 {
		t.Errorf("%+v, %d exports, %q", s, dev.exports, r.told.trouble[id])
	}
	// A device that cannot give files: its versions are enough.
	dev.backupErr = fmt.Errorf("%w: too old", driver.ErrUnsupported)
	r.run(later(2, 3, 0))
	if s := r.state(id); s.Status != "" {
		t.Errorf("%+v", s)
	}
}

func TestFolder(t *testing.T) {
	r := newRig(t)
	r.clock = later(0, 23, 59)
	id := r.device("Shop: 1/2", "")
	r.plan(Plan{Scope: "all", KeepFiles: 1, KeepVersions: 1})
	if r.SetSettings("backups", nil) == nil || r.SetSettings(filepath.Join(r.dir, "nowhere"), nil) == nil {
		t.Error("a folder that is not there was taken")
	}
	out, pass := filepath.Join(t.TempDir(), "out"), "pa55"
	os.Mkdir(out, 0o700)
	if err := r.SetSettings(out, &pass); err != nil {
		t.Fatal(err)
	}
	if err := r.SetSettings(out, nil); err != nil || !r.Overview().Settings.PasswordSet {
		t.Error("the password was lost", err)
	}
	if b, _ := os.ReadFile(r.path); strings.Contains(string(b), pass) {
		t.Error("the password is in clear on the disk")
	}
	copies := func() []string { l, _ := filepath.Glob(filepath.Join(out, "*", "*")); return l }
	r.run(later(1, 3, 0))
	if c := copies(); len(c) != 1 || filepath.Base(filepath.Dir(c[0])) != "Shop-1-2" || dev.password != pass {
		t.Fatalf("%v %q %+v", c, dev.password, r.state(id))
	}
	if m, _, p, err := r.File(id, r.Files(id)[0].ID); err != nil || p != pass || !m.Encrypted {
		t.Errorf("%+v %q %v", m, p, err)
	}
	// The folder is away: the backup is kept here, and only the copy is made up for.
	os.Rename(out, out+"2")
	r.run(later(2, 3, 0))
	if s := r.state(id); s.Status != "failed" || !strings.Contains(s.Error, "copy") || dev.backups != 2 || s.Files != 1 {
		t.Fatalf("%+v, %d backups", s, dev.backups)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the missing folder was made")
	}
	os.Rename(out+"2", out)
	r.run(later(2, 3, 10))
	if s := r.state(id); s.Status != "" || dev.backups != 2 || len(copies()) != 1 || s.Files != 1 {
		t.Errorf("%+v, %d backups, %v", s, dev.backups, copies())
	}
}

func TestAtOnce(t *testing.T) {
	r := newRig(t)
	r.clock = later(0, 23, 59)
	for i := range 12 {
		r.device(fmt.Sprintf("S%d", i), "")
	}
	r.plan(Plan{Scope: "all"})
	dev.hold = make(chan struct{})
	r.clock = later(1, 3, 0)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	count := func(status string) (n int) {
		for _, d := range r.Overview().Devices {
			if d.Status == status {
				n++
			}
		}
		return
	}
	under := func() int {
		dev.mu.Lock()
		defer dev.mu.Unlock()
		return dev.now
	}
	for i := 0; count("running") != atOnce || count("queued") != 12-atOnce || under() != atOnce; i++ {
		if i > 300 {
			t.Fatal(count("running"), count("queued"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.Stop()
	if count("queued") != 0 {
		t.Error("the queue is not empty")
	}
	// Closing the app cuts the work short; nothing is counted as failed.
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it does not end")
	}
	if dev.most != atOnce || count("failed") != 0 {
		t.Errorf("%d at once, %d failed", dev.most, count("failed"))
	}
}

// Make is what stands between a firmware update and a device without a backup.
func TestMake(t *testing.T) {
	r := newRig(t)
	id := r.device("One", "")
	r.plan(Plan{Scope: "all", On: true, At: "03:00", Versions: true, KeepVersions: 5, KeepFiles: 5})
	make := func(during func()) error {
		got := make(chan error, 1)
		go func() { got <- r.Make(t.Context(), id) }()
		for r.state(id).Status != "queued" {
			time.Sleep(time.Millisecond)
		}
		during()
		select {
		case err := <-got:
			r.wg.Wait()
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("it waits for ever")
			return nil
		}
	}
	if err := make(func() { r.tick(t.Context()) }); err != nil || dev.backups != 1 { // a file, though the plan keeps none
		t.Errorf("%v, %d files", err, dev.backups)
	}
	if err := make(r.Stop); err == nil {
		t.Error("stopped, and taken for made")
	}
	dev.backupErr = errors.New("disk full")
	if err := make(func() { r.tick(t.Context()) }); err == nil || err.Error() != "Disk full" {
		t.Error(err)
	}
	if err := r.Make(t.Context(), "gone"); err == nil {
		t.Error("of no device")
	}
}
