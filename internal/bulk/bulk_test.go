package bulk

import (
	"context"
	"errors"
	"fmt"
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
	"nettoolbox/internal/topology"
)

type fake struct{ id string }

func (f fake) Info() driver.Info                          { return driver.Info{ID: f.id, Name: "Fake"} }
func (f fake) Open(driver.Target) (driver.Session, error) { return nil, context.Canceled }

func init() {
	driver.Register(fake{"jfake"})
	driver.Register(fake{"jother"})
}

type quiet struct {
	mu       sync.Mutex
	events   []string
	expected []string
}

func (q *quiet) ExpectRestart(id string) {
	q.mu.Lock()
	q.expected = append(q.expected, id)
	q.mu.Unlock()
}
func (q *quiet) Event(_, _, text string) {
	q.mu.Lock()
	q.events = append(q.events, text)
	q.mu.Unlock()
}

// hours of the day in which something may be done, by site.
type hours map[string][2]int

func (h hours) When(site string, t time.Time) (bool, time.Time, bool) {
	w, ok := h[site]
	next := time.Date(t.Year(), t.Month(), t.Day(), w[0], 0, 0, 0, t.Location())
	if t.Hour() >= w[0] {
		next = next.AddDate(0, 0, 1)
	}
	return h.Within(site, t), next, ok
}

func (h hours) Within(site string, t time.Time) bool {
	w, ok := h[site]
	return ok && t.Hour() >= w[0] && t.Hour() < w[1]
}

type rig struct {
	*Service
	t     *testing.T
	dir   string
	ids   []string
	clock time.Time
	told  *quiet
	ctx   context.Context
	tree  *topology.Tree
	hours hours

	rm     sync.Mutex
	begun  []string // names, in order
	answer map[string]result
	hold   map[string]chan struct{}
}

func newRig(t *testing.T, n int) *rig {
	r := &rig{t: t, dir: t.TempDir(), clock: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), told: &quiet{},
		ctx: context.Background(), answer: map[string]result{}, hold: map[string]chan struct{}{}, tree: topology.NewTree(), hours: hours{}}
	r.open()
	for i := range n {
		d, err := r.Store.Create(inventory.Input{Driver: "jfake", Host: fmt.Sprintf("d%d.lan", i+1), Name: fmt.Sprintf("D%d", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		r.ids = append(r.ids, d.ID)
	}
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
	if r.Service, err = New(r.dir, Deps{Box: box, Store: store, Monitor: monitor.New(store), Alerts: r.told, Windows: r.hours,
		Tree: func() *topology.Tree { return r.tree }}); err != nil {
		r.t.Fatal(err)
	}
	r.now = func() time.Time { return r.clock }
	r.act = func(ctx, stop context.Context, j *Job, d inventory.Device, say func(string)) result {
		r.rm.Lock()
		r.begun = append(r.begun, d.Name)
		a, ok := r.answer[d.Name]
		h := r.hold[d.Name]
		r.rm.Unlock()
		if h != nil {
			select {
			case <-h:
			case <-stop.Done():
				return result{state: Left, text: "stopped"}
			}
		}
		if !ok {
			a = result{state: Done, output: "out of " + d.Name}
		}
		return a
	}
}

func (r *rig) create(sp Spec) *Job {
	r.t.Helper()
	if sp.Kind == "" {
		sp.Kind = Reboot
	}
	if sp.Devices == nil {
		sp.Devices = r.ids
	}
	j, err := r.Create(sp, "Anna")
	if err != nil {
		r.t.Fatal(err)
	}
	return j
}

// run works until nothing moves.
func (r *rig) run() {
	for range 200 {
		r.tick(r.ctx)
		r.wg.Wait()
	}
}

func (r *rig) job(id string) *Job {
	r.t.Helper()
	j, err := r.Get(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return j
}

func (r *rig) expect(id, state, reason string, done int) *Job {
	r.t.Helper()
	j := r.job(id)
	if j.State != state || j.Reason != reason || j.count(Done) != done {
		r.t.Fatalf("%s %q, %d done; want %s %q, %d", j.State, j.Reason, j.count(Done), state, reason, done)
	}
	return j
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func TestWaves(t *testing.T) {
	for n, want := range map[int]string{1: "[1]", 2: "[1 2]", 3: "[1 2 3]", 80: "[1 9 80]", 300: "[1 31 300]"} {
		if got := fmt.Sprint(waves(n, true)); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
	r := newRig(t, 20)
	r.answer["D1"] = result{state: Skipped, text: "Not answering"} // so D2 is the one to try first
	j := r.create(Spec{Careful: true, Ask: true})
	r.run()
	r.expect(j.ID, Held, "1 device done; look if all is well", 1)
	if fmt.Sprint(r.begun) != "[D1 D2]" {
		t.Error(r.begun)
	}
	r.must(r.Continue(j.ID))
	r.run()
	r.expect(j.ID, Held, "3 devices done; look if all is well", 3)
	r.must(r.Continue(j.ID))
	r.run()
	d := r.expect(j.ID, Done, "", 19)
	if d.Ended.IsZero() || r.Continue(j.ID) == nil || r.Stop(j.ID) == nil {
		t.Error("a job that is done goes on")
	}
	if out, err := r.Output(j.ID, r.ids[4]); err != nil || out != "out of D5" {
		t.Error(out, err)
	}
	// Commands may hold passwords: nothing of a job is in clear on the disk.
	filepath.WalkDir(filepath.Join(r.dir, "bulk"), func(p string, e os.DirEntry, _ error) error {
		if !e.IsDir() {
			if b, _ := os.ReadFile(p); strings.ContainsAny(string(b), " \"{") {
				t.Errorf("%s is not sealed", p)
			}
		}
		return nil
	})
	r.must(r.Remove(j.ID))
	if _, err := r.Output(j.ID, r.ids[4]); err == nil {
		t.Error("the output is still there")
	}
}

func TestFailuresHold(t *testing.T) {
	r := newRig(t, 10)
	for _, n := range []string{"D2", "D3", "D9"} {
		r.answer[n] = result{state: Failed, text: "No"}
	}
	j := r.create(Spec{AtOnce: 1, Allowed: 1})
	r.run()
	r.expect(j.ID, Held, "2 devices failed", 1)
	r.must(r.Continue(j.ID)) // one more may fail from here on
	r.run()
	r.expect(j.ID, Done, "", 7)
	if len(r.told.events) != 3 || r.told.events[0] != "Reboot failed: No" {
		t.Error(r.told.events)
	}
	// The last device failing leaves nothing to hold for.
	k := r.create(Spec{Devices: []string{r.ids[1]}})
	r.run()
	r.expect(k.ID, Done, "", 0)
}

func TestStop(t *testing.T) {
	r := newRig(t, 6)
	r.hold["D1"], r.hold["D2"] = make(chan struct{}), make(chan struct{})
	j := r.create(Spec{AtOnce: 2})
	r.tick(r.ctx)
	r.must(r.Hold(j.ID))
	r.tick(r.ctx)
	if got := r.job(j.ID); got.count(Running) != 2 || got.State != Held {
		t.Fatalf("%+v", got)
	}
	// Another job leaves alone what this one works on.
	k := r.create(Spec{Devices: r.ids[:3]})
	for range 5 {
		r.tick(r.ctx)
	}
	if got := r.job(k.ID); got.Items[0].State != Waiting || got.State != Running {
		t.Errorf("%+v", got)
	}
	r.must(r.Stop(j.ID))
	if r.Remove(j.ID) == nil {
		t.Error("removed while it works")
	}
	r.hold = map[string]chan struct{}{}
	r.run()
	if got := r.expect(j.ID, Stopped, "", 0); got.count(Left) != 6 || got.Ended.IsZero() {
		t.Errorf("%+v", got)
	}
	r.expect(k.ID, Done, "", 3)
}

func TestClock(t *testing.T) {
	r := newRig(t, 5)
	in := func(d time.Duration) time.Time { return r.clock.Add(d) }
	j := r.create(Spec{Start: in(time.Hour), Until: in(2 * time.Hour), AtOnce: 1})
	late := r.create(Spec{Start: in(time.Hour)})
	r.run()
	r.expect(j.ID, Scheduled, "", 0)
	r.clock = in(90 * time.Minute) // the app was closed at the hour
	r.tick(r.ctx)
	r.expect(late.ID, Held, "NetToolBox was not running when the job was to begin", 0)
	r.wg.Wait()
	r.clock = in(time.Hour)
	r.run()
	r.expect(j.ID, Held, "The time for it is over", 1)
	r.must(r.Continue(j.ID))
	r.must(r.Continue(late.ID))
	r.run()
	r.expect(j.ID, Done, "", 5)
	r.expect(late.ID, Done, "", 5)
	for _, sp := range []Spec{{Kind: Reboot}, {Kind: "x", Devices: r.ids}, {Kind: Command, Devices: r.ids}, {Kind: Command, Devices: r.ids, Command: "a {{pass}}"},
		{Kind: Reboot, Devices: []string{"gone"}}, {Kind: Reboot, Devices: r.ids, Start: in(-time.Hour)}, {Kind: Reboot, Devices: r.ids, Start: in(time.Hour), Until: in(time.Minute)},
		{Kind: Reboot, Devices: r.ids, AtOnce: 500}, {Kind: Command, Devices: r.ids, Command: "ls", Undo: true}} {
		if _, err := r.Create(sp, "Anna"); err == nil {
			t.Errorf("taken: %+v", sp)
		}
	}
	o, _ := r.Store.Create(inventory.Input{Driver: "jother", Host: "o.lan", Name: "O"})
	if _, err := r.Create(Spec{Kind: Command, Command: "ls", Devices: []string{r.ids[0], o.ID}}, "Anna"); err == nil {
		t.Error("one command for two kinds of devices")
	}
}

func TestAppClosed(t *testing.T) {
	r := newRig(t, 4)
	r.hold["D2"] = make(chan struct{})
	ctx, stop := context.WithCancel(context.Background())
	r.ctx = ctx
	j := r.create(Spec{AtOnce: 1})
	for range 20 {
		r.tick(ctx)
		time.Sleep(time.Millisecond)
	}
	stop()
	r.wg.Wait()
	r.ctx, r.hold = context.Background(), map[string]chan struct{}{}
	r.open()
	got := r.expect(j.ID, Held, "NetToolBox was closed while the job ran", 1)
	if got.Items[1].State != Failed || got.Items[2].State != Waiting {
		t.Errorf("%+v", got.Items)
	}
	r.begun = nil
	r.must(r.Continue(j.ID))
	r.run()
	r.expect(j.ID, Done, "", 3)
	if fmt.Sprint(r.begun) != "[D3 D4]" { // nothing is done twice
		t.Error(r.begun)
	}
}

func TestOldJobsGo(t *testing.T) {
	r := newRig(t, 1)
	for range keepJobs + 3 {
		r.create(Spec{})
		r.clock = r.clock.Add(time.Second)
	}
	r.run()
	if n := len(r.List()); n != keepJobs {
		t.Errorf("%d jobs", n)
	}
	r.open()
	if n := len(r.List()); n != keepJobs {
		t.Errorf("%d jobs after a restart", n)
	}
}

func TestSavedCommands(t *testing.T) {
	r := newRig(t, 0)
	for _, c := range []Saved{{Name: "Version", Driver: "jfake", Text: "a"}, {Name: "Ntp", Driver: "jfake", Text: "b"}, {Name: "version", Driver: "jfake", Text: "c"}} {
		if _, err := r.SaveCommand(c); err != nil {
			t.Fatal(err)
		}
	}
	l, err := r.SavedCommands()
	if err != nil || len(l) != 2 || l[0].Name != "Ntp" || l[1].Text != "c" {
		t.Fatalf("%+v %v", l, err)
	}
	if l, _ = r.RemoveCommand(l[0].ID); len(l) != 1 {
		t.Error(l)
	}
	if _, err := r.SaveCommand(Saved{Name: "x", Driver: "nobody", Text: "y"}); err == nil {
		t.Error("for no device")
	}
}

func TestExpand(t *testing.T) {
	d := inventory.Device{Name: "Shop 1", Host: "10.0.0.1"}
	if s, err := expand(inventory.Filler{}, `/system identity set name="{{ Name }}" ; :do {} # {{host}}`, d); err != nil || s != `/system identity set name="Shop 1" ; :do {} # 10.0.0.1` {
		t.Error(s, err)
	}
	if _, err := expand(inventory.Filler{}, "{{site}}", d); err == nil {
		t.Error("an empty field")
	}
	d.Name = `x"; /system reset-configuration`
	if _, err := expand(inventory.Filler{}, "{{name}}", d); err == nil {
		t.Error("a name that is a command")
	}
}

func TestWhoGoesFirst(t *testing.T) {
	r := newRig(t, 5)
	id := func(n int) string { return r.ids[n-1] }
	// D1 feeds D2 and D3, and D3 feeds D4. D5 is next to D4, nobody knows how.
	r.tree.Put(id(1), id(2))
	r.tree.Put(id(1), id(3))
	r.tree.Put(id(3), id(4))
	r.tree.Beside[id(4)], r.tree.Beside[id(5)] = []string{id(5)}, []string{id(4)}
	r.hold["D4"], r.hold["D2"] = make(chan struct{}), make(chan struct{})
	j := r.create(Spec{AtOnce: 5})
	if got := r.job(j.ID); got.Items[4].Name != "D1" || len(got.Items[4].After) != 2 || got.Items[3].Name != "D3" || len(got.Items[0].After) != 0 {
		t.Fatalf("%+v", got.Items)
	}
	at := func(want string) {
		t.Helper()
		for range 5 {
			r.tick(r.ctx)
			time.Sleep(5 * time.Millisecond)
		}
		r.rm.Lock()
		defer r.rm.Unlock()
		got := slices.Clone(r.begun)
		slices.Sort(got)
		if fmt.Sprint(got) != want {
			t.Errorf("begun %v, want %s", got, want)
		}
	}
	at("[D2 D4]") // not D5 while D4 is being worked on, not those above
	// Another job is not to restart what this one hangs on; a command does no harm.
	k := r.create(Spec{Devices: []string{id(1)}})
	c := r.create(Spec{Devices: []string{id(1)}, Kind: Command, Command: "x"})
	at("[D1 D2 D4]")
	r.expect(c.ID, Done, "", 1)
	r.expect(k.ID, Running, "", 0)
	close(r.hold["D4"])
	at("[D1 D2 D3 D4 D5]")
	close(r.hold["D2"])
	r.run()
	r.expect(j.ID, Done, "", 5)
	r.expect(k.ID, Done, "", 1)

	r.told.expected = nil
	r.Service.expect(id(3))
	if fmt.Sprint(r.told.expected) != fmt.Sprint([]string{id(3), id(4)}) {
		t.Error(r.told.expected)
	}
	// One that fails does not keep those above waiting for ever.
	r.hold, r.answer["D4"] = map[string]chan struct{}{}, result{state: Failed, text: "No"}
	l := r.create(Spec{Allowed: 1, Careful: true})
	r.run()
	r.expect(l.ID, Done, "", 4)
}

func TestWindowed(t *testing.T) {
	r := newRig(t, 4)
	for i, site := range []string{"Lviv", "Lviv", "Office", "Lviv"} {
		if _, err := r.Store.Update(r.ids[i], inventory.Input{Driver: "jfake", Host: fmt.Sprintf("d%d.lan", i+1), Name: fmt.Sprintf("D%d", i+1), Site: site}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Create(Spec{Kind: Reboot, Devices: r.ids, Windowed: true}, "Anna"); err == nil || err.Error() != "There is no maintenance window for Lviv" {
		t.Fatal(err)
	}
	r.hours["Lviv"], r.hours["Office"] = [2]int{1, 3}, [2]int{4, 5}
	if _, err := r.Create(Spec{Kind: Reboot, Devices: r.ids, Windowed: true, Until: r.clock.Add(time.Hour)}, "Anna"); err == nil {
		t.Error("two ends")
	}
	r.hold["D2"] = make(chan struct{})
	j := r.create(Spec{Windowed: true, AtOnce: 1})
	r.run()
	next := func(want time.Time) {
		t.Helper()
		if got := r.expect(j.ID, Running, "", r.job(j.ID).count(Done)); !got.Next.Equal(want) {
			t.Errorf("next %s, want %s", got.Next, want)
		}
	}
	night := func(day, h int) time.Time { return time.Date(2026, 12, day, h, 0, 0, 0, time.UTC) }
	next(night(22, 1))
	r.open() // the app was closed meanwhile: it goes on waiting
	r.run()
	next(night(22, 1))
	r.clock = night(22, 2)
	for range 10 {
		r.tick(r.ctx)
		time.Sleep(2 * time.Millisecond)
	}
	next(time.Time{})
	r.clock = night(22, 3) // over: what was begun is finished, nothing else is begun
	close(r.hold["D2"])
	r.run()
	if fmt.Sprint(r.begun) != "[D1 D2]" {
		t.Error(r.begun)
	}
	next(night(22, 4))
	r.clock = night(22, 4)
	r.run()
	next(night(23, 1))
	// Put off by the device's work itself: it has its turn once more.
	r.answer["D4"] = result{state: Waiting, text: "Late"}
	r.clock = night(23, 1)
	r.tick(r.ctx)
	r.wg.Wait()
	if it := r.job(j.ID).Items[3]; it.State != Waiting || it.Text != "Late" || !it.Began.IsZero() {
		t.Errorf("%+v", it)
	}
	delete(r.hours, "Lviv") // somebody removed the window
	r.run()
	r.expect(j.ID, Held, "There is no maintenance window for Lviv", 3)
	delete(r.answer, "D4")
	r.hours["Lviv"] = [2]int{0, 24}
	r.must(r.Continue(j.ID))
	r.run()
	r.expect(j.ID, Done, "", 4)
}

// image is an update that is downloaded and checked; what becomes of it is up to the clock.
type image struct {
	driver.Session
	did []string
}

func (f *image) FirmwareInfo(context.Context, bool) (driver.FirmwareInfo, error) {
	return driver.FirmwareInfo{Installed: "1.0", Latest: "1.1", UpdateAvailable: true}, nil
}
func (f *image) FirmwareFetch(context.Context) error { f.did = append(f.did, "fetch"); return nil }
func (f *image) FirmwareProgress(context.Context) (driver.FirmwareProgress, error) {
	return driver.FirmwareProgress{State: "done"}, nil
}
func (f *image) FirmwareVerify(context.Context) (driver.FirmwareImage, error) {
	return driver.FirmwareImage{Present: true, Valid: true, ForThisDevice: true, Signed: true, KeepSettings: true}, nil
}
func (f *image) Health(context.Context) (model.Health, error) { return model.Health{}, nil }
func (f *image) FirmwareUpgrade(context.Context, bool) error {
	f.did = append(f.did, "upgrade")
	return errors.New("enough")
}
func (f *image) FirmwareCancel(context.Context) error  { f.did = append(f.did, "cancel"); return nil }
func (f *image) FirmwareDiscard(context.Context) error { f.did = append(f.did, "discard"); return nil }

func TestTooLateToInstall(t *testing.T) {
	r := newRig(t, 1)
	r.pace = time.Millisecond
	d, _ := r.Store.Get(r.ids[0])
	r.hours[""] = [2]int{1, 3}
	do := func(windowed bool) (result, string) {
		f := &image{}
		res := r.firmware(r.ctx, r.ctx, &Job{Spec: Spec{Windowed: windowed}}, d, f, f, func() error { return nil }, func(string) {})
		return res, fmt.Sprint(f.did)
	}
	if res, did := do(true); res.state != Waiting || did != "[fetch discard]" { // at noon
		t.Error(res, did)
	}
	if res, did := do(false); res.state != Failed || did != "[fetch upgrade]" {
		t.Error(res, did)
	}
	r.clock = r.clock.Add(14 * time.Hour)
	if _, did := do(true); did != "[fetch upgrade]" {
		t.Error(did)
	}
}

type shell struct{ driver.Session }

func (shell) ShellTarget() driver.ShellTarget { return driver.ShellTarget{} }

func TestCommandTakesFields(t *testing.T) {
	r := newRig(t, 1)
	f, err := r.Store.SaveField(inventory.Field{Name: "Sign", Type: "text"})
	if err != nil {
		t.Fatal(err)
	}
	job := r.create(Spec{Kind: Command, Devices: r.ids, Command: "name {{sign}}"})
	try := func() string {
		d, _ := r.Store.Get(r.ids[0])
		return r.command(context.Background(), &Job{ID: job.ID, Spec: Spec{Kind: Command, Command: "name {{sign}}"}}, d, shell{},
			func() error { return errors.New("filled in") }, func(string) {}).text
	}
	if got := try(); got != "The device has no sign to put in place of {{sign}}" {
		t.Error(got)
	}
	for value, want := range map[string]string{"lv-7": "Filled in", `x"; /quit`: "The sign of the device has characters that are not safe in a command"} {
		if _, err := r.Store.Label(inventory.Labels{IDs: r.ids, Fields: map[string]string{f.ID: value}}); err != nil {
			t.Fatal(err)
		}
		if got := try(); got != want {
			t.Errorf("%s: %s", value, got)
		}
	}
}
