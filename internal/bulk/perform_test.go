package bulk

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

// box is a device that restarts and takes updates. What it does wrong is up to the test.
type box struct {
	mu        sync.Mutex
	did       []string
	up        int64 // 0: it does not tell its uptime
	away      int   // polls it still misses
	installed string
	unread    int // times its version still cannot be read

	misses  int   // polls it misses while it restarts
	stays   bool  // takes the restart, and does nothing
	blinks  bool  // goes away and comes back without having restarted
	refuses error // the answer to a restart or an upgrade
	health  error

	info     driver.FirmwareInfo
	infoErr  error
	fetchErr error
	progress []driver.FirmwareProgress // one after another; the last one stays
	image    driver.FirmwareImage
	kept     bool   // the settings were to be kept
	next     string // the version after an upgrade
	mute     int    // how often its version cannot be read after an upgrade
	at       func(what string)
}

func newBox() *box {
	return &box{up: 5000, installed: "1.0", misses: 20, next: "1.1",
		info:     driver.FirmwareInfo{Latest: "1.1", UpdateAvailable: true},
		progress: []driver.FirmwareProgress{{State: "running", Percent: 40}, {State: "done"}},
		image:    driver.FirmwareImage{Present: true, Valid: true, ForThisDevice: true, Signed: true, KeepSettings: true}}
}

func (b *box) note(what string) {
	b.mu.Lock()
	b.did = append(b.did, what)
	at := b.at
	b.mu.Unlock()
	if at != nil {
		at(what)
	}
}

func (b *box) steps() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.did, " ")
}

// answers: it is not away any more.
func (b *box) answers() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.away == 0
}

func (b *box) restart() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refuses != nil || b.stays {
		return b.refuses
	}
	b.away = b.misses
	if b.up > 0 && !b.blinks {
		b.up = 1
	}
	return nil
}

func (b *box) Close() {}
func (b *box) Facts(context.Context) (model.Facts, error) {
	return model.Facts{Vendor: "Test", Model: "Box"}, nil
}
func (b *box) Health(context.Context) (model.Health, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.health != nil {
		return model.Health{}, b.health
	}
	if b.away > 0 {
		b.away--
		return model.Health{}, driver.ErrUnreachable
	}
	return model.Health{UptimeSec: b.up}, nil
}

// able is a box that can be restarted and updated from here; a bare one cannot.
type able struct{ *box }

func (b able) Reboot(context.Context) error { b.note("reboot"); return b.restart() }

func (b able) FirmwareInfo(_ context.Context, server bool) (driver.FirmwareInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if server {
		i := b.info
		i.Installed = b.installed
		return i, b.infoErr
	}
	if b.unread > 0 {
		b.unread--
		return driver.FirmwareInfo{}, driver.ErrUnreachable
	}
	return driver.FirmwareInfo{Installed: b.installed}, nil
}
func (b able) FirmwareFetch(context.Context) error { b.note("fetch"); return b.fetchErr }
func (b able) FirmwareProgress(context.Context) (driver.FirmwareProgress, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.progress[0]
	if len(b.progress) > 1 {
		b.progress = b.progress[1:]
	}
	return p, nil
}
func (b able) FirmwareVerify(context.Context) (driver.FirmwareImage, error) {
	b.note("verify")
	return b.image, nil
}
func (b able) FirmwareUpgrade(ctx context.Context, keep bool) error {
	b.note("upgrade")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	b.mu.Lock()
	b.kept = keep
	if b.refuses == nil {
		b.installed, b.unread = b.next, b.mute
	}
	b.mu.Unlock()
	return b.restart()
}
func (b able) FirmwareCancel(context.Context) error  { b.note("cancel"); return nil }
func (b able) FirmwareDiscard(context.Context) error { b.note("discard"); return nil }

var boxes sync.Map // host -> driver.Session

type boxDriver struct{}

func (boxDriver) Info() driver.Info { return driver.Info{ID: "jbox", Name: "Box"} }
func (boxDriver) Open(t driver.Target) (driver.Session, error) {
	s, ok := boxes.Load(t.Host)
	if !ok {
		return nil, driver.ErrUnreachable
	}
	return s.(driver.Session), nil
}

func init() { driver.Register(boxDriver{}) }

// bench is a rig that works on real sessions, with the monitor polling all the time.
type bench struct {
	*rig
	said []string
	sm   sync.Mutex
}

func newBench(t *testing.T) *bench {
	w := &bench{rig: newRig(t, 0)}
	w.act, w.pace = w.perform, time.Millisecond
	w.Backup = func(context.Context, string) error { return nil }
	return w
}

// add puts a device in the list and keeps polling it until the test ends.
func (w *bench) add(name string, s driver.Session) inventory.Device {
	w.t.Helper()
	host := strings.ToLower(strings.ReplaceAll(w.t.Name(), "/", "-")) + "-" + strings.ToLower(name) + ".lan"
	host = strings.ReplaceAll(host, "_", "-")
	boxes.Store(host, s)
	d, err := w.Store.Create(inventory.Input{Driver: "jbox", Host: host, Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.ids = append(w.ids, d.ID)
	w.Monitor.Poll(w.ctx, d.ID)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		for ctx.Err() == nil {
			w.Monitor.Poll(ctx, d.ID)
			time.Sleep(time.Millisecond)
		}
	})
	w.t.Cleanup(func() { cancel(); wg.Wait(); boxes.Delete(host) })
	return d
}

func (w *bench) say(text string) {
	w.sm.Lock()
	w.said = append(w.said, text)
	w.sm.Unlock()
}

// is compares a result; the time it took is a matter of the computer.
func (w *bench) is(got result, state, text string) {
	w.t.Helper()
	if got.state != state || !strings.HasPrefix(got.text, text) || text == "" {
		w.t.Errorf("%s %q, want %s %q", got.state, got.text, state, text)
	}
}

func TestReboot(t *testing.T) {
	for name, c := range map[string]struct {
		set         func(b *box)
		state, text string
		did         string
	}{
		"goes away":             {func(*box) {}, Done, "Back after ", "reboot"},
		"one missed poll":       {func(b *box) { b.misses = 1 }, Done, "Back after ", "reboot"},
		"faster than the polls": {func(b *box) { b.misses = 0 }, Done, "Back after ", "reboot"},
		"tells no uptime":       {func(b *box) { b.up, b.misses = 0, 60 }, Done, "Back after ", "reboot"}, // only its absence shows it,
		"refuses":               {func(b *box) { b.refuses = errors.New("no rights") }, Failed, "No rights", "reboot"},
		"away already":          {func(b *box) { b.health = driver.ErrUnreachable }, Skipped, "Not answering", ""},
		"wrong login":           {func(b *box) { b.health = driver.ErrAuth }, Skipped, "The saved login does not work", ""},
	} {
		t.Run(name, func(t *testing.T) {
			w, b := newBench(t), newBox()
			c.set(b)
			d := w.add("D1", able{b})
			w.is(w.perform(w.ctx, w.ctx, &Job{Spec: Spec{Kind: Reboot}}, d, w.say), c.state, c.text)
			if b.steps() != c.did {
				t.Errorf("did %q, want %q", b.steps(), c.did)
			}
			if !b.answers() {
				t.Error("it was not waited for")
			}
			if told := len(w.told.expected) == 1; told != (c.did != "") {
				t.Errorf("the alerts expect %v", w.told.expected)
			}
			if n := len(w.Monitor.Watched()); n != 0 {
				t.Errorf("%d still watched", n)
			}
		})
	}
	t.Run("cannot", func(t *testing.T) {
		w := newBench(t)
		d := w.add("D1", newBox())
		w.is(w.perform(w.ctx, w.ctx, &Job{Spec: Spec{Kind: Reboot}}, d, w.say), Skipped, "Cannot be restarted from here")
		w.is(w.perform(w.ctx, w.ctx, &Job{Spec: Spec{Kind: Firmware}}, d, w.say), Skipped, "Cannot be updated from here")
	})
}

// A device that is not back, or has not restarted at all, is no success.
func TestNotBack(t *testing.T) {
	const limit = 800 * time.Millisecond
	for name, c := range map[string]struct {
		set  func(b *box)
		want string
	}{
		"nothing happens":       {func(b *box) { b.stays = true }, "it took the restart, but has not restarted"},
		"stays away":            {func(b *box) { b.misses = 1 << 30 }, "it has not come back in 0 minutes"},
		"only lost for a while": {func(b *box) { b.blinks = true }, "it was away for a while and answers again, but has not restarted"},
	} {
		t.Run(name, func(t *testing.T) {
			w, b := newBench(t), newBox()
			c.set(b)
			d := w.add("D1", able{b})
			if err := b.restart(); err != nil {
				t.Fatal(err)
			}
			_, err := w.back(w.ctx, d.ID, 5000, limit)
			if err == nil || err.Error() != c.want {
				t.Errorf("%v, want %q", err, c.want)
			}
		})
	}
	t.Run("the app closes", func(t *testing.T) {
		w, b := newBench(t), newBox()
		b.stays = true
		d := w.add("D1", able{b})
		ctx, cancel := context.WithCancel(w.ctx)
		time.AfterFunc(20*time.Millisecond, cancel)
		if _, err := w.back(ctx, d.ID, 5000, time.Minute); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

func TestBackupFirst(t *testing.T) {
	for _, kind := range []string{Reboot, Firmware} {
		t.Run(kind, func(t *testing.T) {
			w, b := newBench(t), newBox()
			d := w.add("D1", able{b})
			j := &Job{Spec: Spec{Kind: kind, BackupFirst: true}}
			w.Backup = func(context.Context, string) error { return errors.New("the disk is full") }
			w.is(w.perform(w.ctx, w.ctx, j, d, w.say), Failed, "Nothing was done, because the backup failed: the disk is full")
			if b.steps() != "" || len(w.told.expected) != 0 {
				t.Errorf("did %q, expected %v", b.steps(), w.told.expected)
			}
			w.Backup = func(_ context.Context, id string) error { b.note("backup " + id); return nil }
			if res := w.perform(w.ctx, w.ctx, j, d, w.say); res.state != Done || !strings.HasPrefix(b.steps(), "backup "+d.ID+" ") {
				t.Errorf("%+v, did %q", res, b.steps())
			}
		})
	}
}

func TestUpgrade(t *testing.T) {
	const all = "fetch verify upgrade"
	for name, c := range map[string]struct {
		set         func(b *box)
		state, text string
		did         string
	}{
		"works":                    {func(*box) {}, Done, "1.0 → 1.1 in ", all},
		"faster than the polls":    {func(b *box) { b.misses = 0 }, Done, "1.0 → 1.1 in ", all},
		"another version than set": {func(b *box) { b.next = "1.1.2" }, Done, "1.0 → 1.1.2 in ", all},
		"slow to tell its version": {func(b *box) { b.mute = 5 }, Done, "1.0 → 1.1 in ", all},
		"never tells its version":  {func(b *box) { b.mute = 1 << 30 }, Failed, "It is back, but its version cannot be read: not answering", all},
		"back with the old one":    {func(b *box) { b.next = "1.0" }, Failed, "It is back with the old version 1.0", all},
		"refuses":                  {func(b *box) { b.refuses = errors.New("low battery") }, Failed, "Low battery", all},

		"up to date":         {func(b *box) { b.info.UpdateAvailable = false }, Skipped, "Up to date (1.0)", ""},
		"an older one":       {func(b *box) { b.info.Latest = "0.9" }, Skipped, "The server offers 0.9, which is older than 1.0", ""},
		"no update server":   {func(b *box) { b.info.ServerError = "no route" }, Failed, "The update server: no route", ""},
		"cannot be asked":    {func(b *box) { b.infoErr = driver.ErrUnreachable }, Failed, "Not answering", ""},
		"fetch refused":      {func(b *box) { b.fetchErr = errors.New("no space") }, Failed, "No space", "fetch cancel"},
		"download broke off": {func(b *box) { b.progress = []driver.FirmwareProgress{{State: "failed", Text: "no space"}} }, Failed, "The download did not finish: no space", "fetch cancel"},
		"download not begun": {func(b *box) { b.progress = []driver.FirmwareProgress{{State: "idle"}} }, Failed, "The download has not begun", "fetch cancel"},
		"damaged image":      {func(b *box) { b.image.Valid = false }, Failed, "The device did not take the image: it is damaged or for another device", "fetch verify discard"},
		"image of another": {func(b *box) { b.image.ForThisDevice, b.image.Message = false, "wrong board" }, Failed,
			"The device did not take the image: wrong board", "fetch verify discard"},
		"would lose settings": {func(b *box) { b.image.KeepSettings = false }, Failed, "This image cannot keep the settings", "fetch verify discard"},
	} {
		t.Run(name, func(t *testing.T) {
			w, b := newBench(t), newBox()
			c.set(b)
			d := w.add("D1", able{b})
			w.is(w.perform(w.ctx, w.ctx, &Job{Spec: Spec{Kind: Firmware, KeepSettings: true}}, d, w.say), c.state, c.text)
			if b.steps() != c.did {
				t.Errorf("did %q, want %q", b.steps(), c.did)
			}
			if !b.answers() {
				t.Error("it was not waited for")
			}
			flashed := c.did == all
			if told := len(w.told.expected) == 1; told != flashed {
				t.Errorf("the alerts expect %v", w.told.expected)
			}
			if flashed && !b.kept {
				t.Error("the settings were not to be kept")
			}
			if c.state == Done && !slices.Equal(w.said, []string{"Asking for updates", "Downloading 1.1", "Downloading 1.1, 40%", "Checking the image", "Installing 1.1", "Checking the version"}) {
				t.Errorf("said %q", w.said)
			}
		})
	}
	t.Run("without the settings", func(t *testing.T) {
		w, b := newBench(t), newBox()
		b.image.KeepSettings = false
		d := w.add("D1", able{b})
		w.is(w.perform(w.ctx, w.ctx, &Job{Spec: Spec{Kind: Firmware}}, d, w.say), Done, "1.0 → 1.1 in ")
		if b.kept {
			t.Error("the settings were to be kept")
		}
	})
}

// Stopping a job cuts an update off only as long as nothing has been changed.
func TestStopUpgrade(t *testing.T) {
	for at, c := range map[string]struct{ state, text, did string }{
		"fetch":   {Left, "Stopped before anything was changed", "fetch cancel"},
		"verify":  {Left, "Stopped before anything was changed", "fetch verify discard"},
		"upgrade": {Done, "1.0 → 1.1 in ", "fetch verify upgrade"},
	} {
		t.Run(at, func(t *testing.T) {
			w, b := newBench(t), newBox()
			stop, cancel := context.WithCancel(w.ctx)
			defer cancel()
			b.at = func(what string) {
				if what == at {
					cancel()
				}
			}
			d := w.add("D1", able{b})
			w.is(w.perform(w.ctx, stop, &Job{Spec: Spec{Kind: Firmware, KeepSettings: true}}, d, w.say), c.state, c.text)
			if b.steps() != c.did {
				t.Errorf("did %q, want %q", b.steps(), c.did)
			}
		})
	}
}

// A whole job: what is behind another goes first, and one that fails holds the rest.
func TestJobRestarts(t *testing.T) {
	w := newBench(t)
	var mu sync.Mutex
	var order []string
	list := map[string]*box{}
	for _, name := range []string{"D1", "D2", "D3"} {
		b := newBox()
		b.at = func(what string) {
			if what == "reboot" || what == "upgrade" {
				mu.Lock()
				order = append(order, name)
				mu.Unlock()
			}
		}
		list[name] = b
		w.add(name, able{b})
	}
	w.tree.Put(w.ids[0], w.ids[1]) // D1 feeds D2
	j := w.create(Spec{Kind: Reboot, AtOnce: 1})
	w.run()
	got := w.expect(j.ID, Done, "", 3)
	for _, it := range got.Items {
		if !strings.HasPrefix(it.Text, "Back after ") || it.Ended.IsZero() {
			t.Errorf("%+v", it)
		}
	}
	if slices.Index(order, "D2") > slices.Index(order, "D1") {
		t.Errorf("restarted %v", order)
	}
	if want := fmt.Sprint([]string{w.ids[0], w.ids[1]}); !strings.Contains(fmt.Sprint(w.told.expected), strings.Trim(want, "[]")) {
		t.Errorf("the alerts expect %v", w.told.expected)
	}

	order = nil
	list["D2"].next = "1.0"
	j = w.create(Spec{Kind: Firmware, KeepSettings: true, AtOnce: 1})
	w.run()
	got = w.job(j.ID)
	if got.State != Held || got.count(Failed) != 1 || fmt.Sprint(order) != "[D2]" {
		t.Errorf("%s %q, %d failed, updated %v", got.State, got.Reason, got.count(Failed), order)
	}
	if len(w.told.events) != 1 || !strings.Contains(w.told.events[0], "old version") {
		t.Errorf("told %q", w.told.events)
	}
	w.must(w.Continue(j.ID))
	w.run()
	w.expect(j.ID, Done, "", 2)
}
