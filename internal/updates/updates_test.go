package updates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
)

type fake struct{}

func (fake) Info() driver.Info                          { return driver.Info{ID: "ufake", Name: "Fake"} }
func (fake) Open(driver.Target) (driver.Session, error) { return nil, context.Canceled }

func init() { driver.Register(fake{}) }

type box struct {
	driver.Firmware
	info driver.FirmwareInfo
	err  error
}

func (box) Facts(context.Context) (model.Facts, error)                        { return model.Facts{}, nil }
func (box) Health(context.Context) (model.Health, error)                      { return model.Health{}, nil }
func (box) Close()                                                            {}
func (b box) FirmwareInfo(context.Context, bool) (driver.FirmwareInfo, error) { return b.info, b.err }

type world struct {
	mu    sync.Mutex
	snaps map[string]model.Snapshot
	boxes map[string]box
	asked int
}

func (w *world) Last(id string) model.Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snaps[id]
}

func (w *world) Session(id string) (driver.Session, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked++
	return w.boxes[id], nil
}

func (w *world) put(id string, i driver.FirmwareInfo, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.boxes[id] = box{info: i, err: err}
	w.snaps[id] = model.Snapshot{State: model.StateOnline, Caps: []string{"firmware"}, Facts: &model.Facts{Firmware: i.Installed}}
}

type rig struct {
	*Service
	t     *testing.T
	dir   string
	w     *world
	store *inventory.Store
	clock time.Time
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), w: &world{snaps: map[string]model.Snapshot{}, boxes: map[string]box{}},
		clock: time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local)} // a Wednesday
	b, err := secrets.Open(r.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.store, err = inventory.Open(r.dir, b); err != nil {
		t.Fatal(err)
	}
	r.open()
	return r
}

func (r *rig) open() {
	r.t.Helper()
	var err error
	if r.Service, err = New(r.dir, Deps{Store: r.store, Monitor: r.w}); err != nil {
		r.t.Fatal(err)
	}
	r.now = func() time.Time { return r.clock }
}

func (r *rig) add(name string) string {
	r.t.Helper()
	d, err := r.store.Create(inventory.Input{Driver: "ufake", Host: name + ".lan", Name: name})
	if err != nil {
		r.t.Fatal(err)
	}
	return d.ID
}

func (r *rig) run() {
	for range 10 {
		r.tick(context.Background())
		r.wg.Wait()
	}
}

func (r *rig) row(id string) Row {
	r.t.Helper()
	for _, x := range r.Overview().Devices {
		if x.ID == id {
			return x
		}
	}
	return Row{}
}

func TestChecks(t *testing.T) {
	r := newRig(t)
	a, b, c, d := r.add("A"), r.add("B"), r.add("C"), r.add("D")
	r.w.put(a, driver.FirmwareInfo{Installed: "7.16.1", Latest: "7.16.2", Channel: "stable", UpdateAvailable: true}, nil)
	r.w.put(b, driver.FirmwareInfo{Installed: "7.16.2", Latest: "7.16.2"}, nil)
	r.w.put(c, driver.FirmwareInfo{Installed: "7.17", Latest: "7.16.2", UpdateAvailable: true}, nil) // older
	if r.row(a).State != Unchecked || len(r.Overview().Devices) != 3 {                               // D cannot be updated
		t.Fatalf("%+v", r.Overview())
	}
	r.run()
	first := r.clock.UTC()
	if x := r.row(a); x.State != Available || x.Latest != "7.16.2" || !x.Since.Equal(first) || r.row(b).State != Current || r.row(c).State != Current {
		t.Fatalf("%+v", r.Overview())
	}
	asked := r.w.asked
	r.clock = r.clock.Add(23 * time.Hour)
	r.run()
	if r.w.asked != asked {
		t.Error("asked again too early")
	}
	// The next check fails: what is known stays, and it is tried again sooner than in a day.
	r.w.put(a, driver.FirmwareInfo{Installed: "7.16.1"}, errors.New("no DNS"))
	r.clock = r.clock.Add(time.Hour)
	r.run()
	if x := r.row(a); x.State != Failed || x.Error != "No DNS" || x.Latest != "7.16.2" || !x.Since.Equal(first) {
		t.Errorf("%+v", x)
	}
	r.w.put(a, driver.FirmwareInfo{Installed: "7.16.1", Latest: "7.16.2", UpdateAvailable: true}, nil)
	r.clock = r.clock.Add(retryFailed)
	r.open()
	r.run()
	if x := r.row(a); x.State != Available || !x.Since.Equal(first) || x.Error != "" {
		t.Errorf("%+v", x)
	}
	// Updated: the monitor sees another version, and nobody waits for the next day.
	r.w.put(a, driver.FirmwareInfo{Installed: "7.16.2", Latest: "7.16.2"}, nil)
	if err := r.SetEvery(0); err != nil {
		t.Fatal(err)
	}
	r.run()
	if x := r.row(a); x.State != Current || x.Installed != "7.16.2" {
		t.Errorf("%+v", x)
	}
	asked = r.w.asked
	r.clock = r.clock.Add(1000 * time.Hour)
	r.run()
	if r.w.asked != asked {
		t.Error("asked without being told to")
	}
	if n, err := r.Check([]string{a, d, "gone"}); n != 1 || err != nil || r.row(a).State != Checking {
		t.Error(n, err, r.row(a))
	}
	r.run()
	if _, err := r.Check([]string{d}); err == nil {
		t.Error("a check of nothing")
	}
	r.w.put(b, driver.FirmwareInfo{Note: "Updated on its own pages"}, nil)
	r.w.put(c, driver.FirmwareInfo{Installed: "1", ServerError: "no route"}, nil)
	r.Check([]string{b, c})
	r.run()
	if r.row(b).State != Elsewhere || r.row(c).Error != "The update server: no route" {
		t.Errorf("%+v", r.Overview())
	}
	if _, err := r.store.Delete(b); err != nil {
		t.Fatal(err)
	}
	r.run()
	if r.st.Found[b] != nil || r.SetEvery(-1) == nil {
		t.Error("kept")
	}
}

// Caught while it restarts: what was known stands, and it is asked again in a moment.
func TestAway(t *testing.T) {
	r := newRig(t)
	a := r.add("A")
	ok := driver.FirmwareInfo{Installed: "7.16.1", Latest: "7.16.2", UpdateAvailable: true}
	r.w.put(a, ok, nil)
	r.run()
	r.w.put(a, ok, driver.ErrUnreachable)
	r.clock = r.clock.Add(24 * time.Hour)
	for n := range triesAway {
		if x := r.row(a); x.State != Available {
			t.Fatalf("%d: %+v", n, x)
		}
		asked := r.w.asked
		r.run()
		if r.w.asked != asked+1 {
			t.Errorf("%d: asked %d times", n, r.w.asked-asked)
		}
		r.clock = r.clock.Add(retryAway)
	}
	if x := r.row(a); x.State != Failed || x.Latest != "7.16.2" {
		t.Errorf("%+v", x)
	}
	r.w.put(a, ok, nil)
	r.clock = r.clock.Add(retryFailed)
	r.run()
	if x := r.row(a); x.State != Available || len(r.away) != 0 {
		t.Errorf("%+v", x)
	}
}

func TestWindows(t *testing.T) {
	r := newRig(t)
	save := func(w Window) Window {
		t.Helper()
		w, err := r.SaveWindow(w)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.Local) }
	when := func(site string, now time.Time) string {
		open, next, ok := r.When(site, now)
		switch {
		case !ok:
			return "never"
		case open:
			return "open"
		}
		return next.Local().Format("2 15:04")
	}
	if when("Lviv", at(23, 1, 0)) != "never" {
		t.Error("a window out of nowhere")
	}
	// Over midnight, from Friday and from Saturday (25 and 26 December 2026).
	all := save(Window{Name: " Weekend nights ", Days: []int{6, 5, 5}, From: "23:00", To: "04:00"})
	for _, c := range []struct {
		now  time.Time
		want string
	}{
		{at(23, 12, 0), "25 23:00"}, {at(25, 22, 59), "25 23:00"}, {at(25, 23, 0), "open"}, {at(26, 3, 44), "open"}, {at(26, 3, 45), "26 23:00"},
		{at(26, 12, 0), "26 23:00"}, {at(27, 2, 0), "open"}, {at(27, 4, 0), "1 23:00"}, {at(27, 23, 30), "1 23:00"},
	} {
		if got := when("Lviv", c.now); got != c.want {
			t.Errorf("%s: %s, want %s", c.now, got, c.want)
		}
	}
	if !r.Within("Lviv", at(26, 3, 59)) || r.Within("Lviv", at(26, 4, 0)) || r.Within("Lviv", at(25, 22, 0)) {
		t.Error("within")
	}
	if r.Quiet("Lviv", at(26, 0, 0)) {
		t.Error("quiet without being asked to be")
	}
	all.Quiet = true
	save(all)
	if !r.Quiet("Lviv", at(26, 3, 59)) || r.Quiet("Lviv", at(26, 4, 0)) {
		t.Error("quiet")
	}
	// A site with its own windows does not follow the one for all.
	save(Window{Name: "Lviv", Days: []int{3}, From: "02:00", To: "03:00", Sites: []string{"Lviv", "", "Lviv"}})
	two := save(Window{Name: "Lviv at noon", Days: []int{4}, From: "12:00", To: "12:30", Sites: []string{"Lviv"}})
	if got := when("Lviv", at(23, 12, 0)) + when("Office", at(23, 12, 0)) + when("Lviv", at(24, 12, 0)); got != "24 12:0025 23:00open" {
		t.Error(got)
	}
	// All day, every day: it never ends.
	two.Days, two.From, two.To = []int{0, 1, 2, 3, 4, 5, 6}, "00:00", "00:00"
	save(two)
	if got := when("Lviv", at(23, 23, 50)); got != "24 00:00" {
		t.Error(got)
	}
	r.open()
	r.clock = at(25, 23, 30)
	l := r.Windows()
	if len(l) != 3 || l[2].Name != "Weekend nights" || !l[2].Open || fmt.Sprint(l[2].Days, l[0].Sites) != "[5 6] [Lviv]" {
		t.Errorf("%+v", l)
	}
	if name, err := r.RemoveWindow(all.ID); name != "Weekend nights" || err != nil || when("Office", at(23, 1, 0)) != "never" {
		t.Error(name, err)
	}
	if _, err := r.RemoveWindow(all.ID); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	for _, w := range []Window{{Days: []int{1}, From: "01:00", To: "02:00"}, {Name: "x", From: "01:00", To: "02:00"}, {Name: "x", Days: []int{7}, From: "01:00", To: "02:00"},
		{Name: "x", Days: []int{1}, From: "01:00", To: "01:20"}, {Name: "x", Days: []int{1}, From: "1", To: "02:00"}, {ID: "gone", Name: "x", Days: []int{1}, From: "01:00", To: "02:00"}} {
		if _, err := r.SaveWindow(w); err == nil {
			t.Errorf("taken: %+v", w)
		}
	}
}

// On the nights when the clocks change a window still begins and ends by the clock on the wall.
func TestClocksChange(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Skip(err)
	}
	w := Window{Days: []int{0}, From: "01:00", To: "05:00"}
	for day, hours := range map[time.Time]float64{time.Date(2027, 3, 28, 1, 30, 0, 0, kyiv): 3, time.Date(2027, 10, 31, 1, 30, 0, 0, kyiv): 5, time.Date(2027, 6, 6, 1, 30, 0, 0, kyiv): 4} {
		from, to, ok := w.now(day)
		if !ok || from.Hour() != 1 || to.Hour() != 5 || to.Sub(from).Hours() != hours {
			t.Error(day, from, to)
		}
	}
}

func TestDamaged(t *testing.T) { // the windows are in the file: it is not written over
	r := newRig(t)
	if _, err := r.SaveWindow(Window{Name: "x", Days: []int{1}, From: "01:00", To: "02:00"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(r.dir, r.Deps); err == nil || !strings.Contains(err.Error(), "updates.json") {
		t.Error(err)
	}
}

func TestOlder(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"7.16.2", "7.16.10", true}, {"7.17", "7.16.1", false}, {"7.16", "7.16.1", true}, {"7.16.1", "7.16.1", false},
		{"7.17beta4", "7.17", false}, {"6.49.18", "7.16", true},
		{"RUTX_R_00.07.08.2", "RUTX_R_00.07.09", true}, {"RUTX_R_00.07.10", "RUTX_R_00.07.09.3", false},
	} {
		if Older(c.a, c.b) != c.want {
			t.Errorf("%s before %s: %v", c.a, c.b, !c.want)
		}
	}
}
