package monitor

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
)

// fake is a device whose counters grow by 1 MB per poll; "down" makes it stop answering.
type fakeDriver struct{}

var (
	fakeBytes atomic.Uint64
	fakeDown  atomic.Bool
)

func (fakeDriver) Info() driver.Info {
	return driver.Info{ID: "fake", Vendor: "Test", Name: "Fake", Fields: []driver.Field{
		{Key: "password", Label: "Password", Type: "password", Secret: true, Required: true},
	}}
}

func (fakeDriver) Open(t driver.Target) (driver.Session, error) {
	if t.Secrets["password"] != "pw" {
		return nil, errors.New("secret did not arrive decrypted")
	}
	return fakeSession{}, nil
}

type fakeSession struct{}

func (fakeSession) Close() {}
func (fakeSession) Facts(context.Context) (model.Facts, error) {
	return model.Facts{Vendor: "Test", Model: "F1"}, nil
}
func (fakeSession) Health(context.Context) (model.Health, error) {
	if fakeDown.Load() {
		return model.Health{}, driver.ErrUnreachable
	}
	return model.Health{UptimeSec: 10}, nil
}
func (fakeSession) Interfaces(context.Context) ([]model.Interface, error) {
	n := fakeBytes.Add(1 << 20)
	return []model.Interface{{ID: "lan", Name: "eth0", Up: true, RxBytes: n, TxBytes: n / 2}}, nil
}
func (fakeSession) Modems(context.Context) ([]model.Modem, error) { return nil, driver.ErrUnsupported }

func init() { driver.Register(fakeDriver{}) }

func TestPollRatesCapsAndOffline(t *testing.T) {
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	d, err := store.Create(inventory.Input{Driver: "fake", Host: "10.0.0.1", Secrets: map[string]string{"password": "pw"}})
	if err != nil {
		t.Fatal(err)
	}
	m := New(store)
	events, unsub := m.Hub().Subscribe()
	defer unsub()

	s1 := m.Poll(context.Background(), d.ID)
	if s1.State != model.StateOnline || s1.Facts == nil || s1.Facts.Model != "F1" {
		t.Fatalf("first poll: %+v", s1)
	}
	if s1.Interfaces[0].RxBps != nil {
		t.Fatal("no rate expected from a single poll")
	}
	time.Sleep(600 * time.Millisecond)
	s2 := m.Poll(context.Background(), d.ID)
	rx := s2.Interfaces[0].RxBps
	if rx == nil || *rx < 8e6 || *rx > 16e6 { // 1 MB in ~0.6 s ≈ 14 Mbit/s
		t.Fatalf("rate = %v", rx)
	}
	want := []string{"overview", "interfaces"} // mobile is unsupported, no reboot
	if len(s2.Caps) != len(want) || s2.Caps[0] != want[0] || s2.Caps[1] != want[1] {
		t.Fatalf("caps = %v", s2.Caps)
	}

	if s2.Since != s1.Since || s1.Since.IsZero() || len(s2.Issues) != 0 {
		t.Fatalf("since %v, then %v; issues %v", s1.Since, s2.Since, s2.Issues)
	}

	fakeDown.Store(true)
	defer fakeDown.Store(false)
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if s := m.Poll(gone, d.ID); s.State != model.StateOnline || s.Misses != 0 {
		t.Fatalf("a poll nobody waits for counted: %+v", s)
	}
	// Two lost polls are not an outage yet; what was known stays.
	m1 := m.Poll(context.Background(), d.ID)
	m2 := m.Poll(context.Background(), d.ID)
	if m2.State != model.StateOnline || m2.Misses != 2 || m2.Error == "" || m2.Health == nil || len(m2.Interfaces) != 1 {
		t.Fatalf("second lost poll: %+v", m2)
	}
	s3 := m.Poll(context.Background(), d.ID)
	if s3.Since != m1.CheckedAt || s3.Misses != 0 || len(s3.Issues) != 1 || s3.Issues[0].Kind != "offline" {
		t.Fatalf("away since %v, first miss %v: %+v", s3.Since, m1.CheckedAt, s3)
	}
	if s3.State != model.StateOffline || s3.Error == "" || s3.Error[0] != 'N' {
		t.Fatalf("offline poll: %+v", s3)
	}
	if len(s3.Caps) != 2 || s3.Facts == nil {
		t.Fatalf("an absent device keeps its pages and facts: %+v", s3)
	}
	if got := m.Last(d.ID); got.State != model.StateOffline {
		t.Fatalf("last = %v", got.State)
	}
	if n := len(events); n != 5 {
		t.Fatalf("%d events published, want 5", n)
	}
	fakeDown.Store(false)
	if s := m.Poll(context.Background(), d.ID); s.State != model.StateOnline || s.Since != s.CheckedAt || len(s.Issues) != 0 {
		t.Fatalf("back: %+v", s)
	}
}

func TestWatchdog(t *testing.T) {
	w := watchdog{}
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	at := func(sec int, cpu float64) []model.Issue {
		s := model.Snapshot{State: model.StateOnline, Health: &model.Health{CPUPct: &cpu}}
		return w.check(&s, DefaultLimits(), t0.Add(time.Duration(sec)*time.Second))
	}
	for _, c := range []struct {
		sec    int
		cpu    float64
		raised bool
	}{
		{0, 99, false}, {30, 40, false}, // a moment
		{60, 99, false}, {90, 95, false}, {120, 99, true}, // a minute
		{150, 80, true}, // below the limit, not yet well below
		{180, 70, false}, {210, 92, false},
	} {
		if got := at(c.sec, c.cpu); (len(got) == 1) != c.raised {
			t.Errorf("at %d s with %.0f%%: %+v, want raised %v", c.sec, c.cpu, got, c.raised)
		}
	}
	w.missed()
	if got := at(300, 99); len(got) != 0 { // the time before the lost poll does not count
		t.Errorf("after a lost poll: %+v", got)
	}
	// The best modem counts; nothing measured, nothing raised.
	weak, good := -118.0, -90.0
	s := model.Snapshot{State: model.StateOnline, Health: &model.Health{}, Modems: []model.Modem{{RSRP: &weak}, {RSRP: &good}, {}}}
	w.check(&s, DefaultLimits(), t0)
	if got := w.check(&s, DefaultLimits(), t0.Add(time.Hour)); len(got) != 0 {
		t.Errorf("one good modem: %+v", got)
	}
	s.Modems = s.Modems[:1]
	w.check(&s, DefaultLimits(), t0)
	if got := w.check(&s, DefaultLimits(), t0.Add(time.Hour)); len(got) != 1 || got[0].Kind != "signal" || got[0].Since != t0 {
		t.Errorf("weak signal: %+v", got)
	}
}

// hub is a controller with one device, "a". Its counters are as old as hubReport says.
type hubDriver struct{}

var (
	hubDown   atomic.Bool
	hubReport atomic.Int64
	hubOpened atomic.Int64
)

func (hubDriver) Info() driver.Info {
	return driver.Info{ID: "hub", Vendor: "Test", Name: "Hub", Controller: true}
}
func (hubDriver) Open(driver.Target) (driver.Session, error) {
	hubOpened.Add(1)
	return &hubSession{}, nil
}

type hubSession struct{ closed atomic.Bool }

func (s *hubSession) Close()                                     { s.closed.Store(true) }
func (s *hubSession) Facts(context.Context) (model.Facts, error) { return model.Facts{Model: "H"}, nil }
func (s *hubSession) Health(context.Context) (model.Health, error) {
	if hubDown.Load() {
		return model.Health{}, driver.ErrUnreachable
	}
	return model.Health{UptimeSec: 5}, nil
}
func (s *hubSession) Managed(context.Context) ([]driver.ManagedDevice, error) { return nil, nil }
func (s *hubSession) OpenManaged(ref string) (driver.Session, error)          { return &leaf{s}, nil }

type leaf struct{ hub *hubSession }

func (l *leaf) Close() {}
func (l *leaf) Facts(context.Context) (model.Facts, error) {
	return model.Facts{Model: "L", Address: "10.0.0.7"}, nil
}
func (l *leaf) Health(context.Context) (model.Health, error) {
	if hubDown.Load() || l.hub.closed.Load() {
		return model.Health{}, fmt.Errorf("%w: %w", driver.ErrNoController, driver.ErrUnreachable)
	}
	return model.Health{UptimeSec: 7}, nil
}
func (l *leaf) Interfaces(context.Context) ([]model.Interface, error) {
	at := hubReport.Load()
	return []model.Interface{{ID: "p", RxBytes: uint64(at) * 1000, CountedAt: time.Unix(at, 0)}}, nil
}

func init() { driver.Register(hubDriver{}) }

func TestThroughAController(t *testing.T) {
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	hub, err := store.Create(inventory.Input{Driver: "hub", Host: "10.0.0.1", Name: "Hub"})
	if err != nil {
		t.Fatal(err)
	}
	made, err := store.Adopt(hub.ID, []inventory.Adopted{{Ref: "a", Name: "Leaf", Host: "10.0.0.7"}, {Ref: "a", Name: "Twice", Host: "10.0.0.7"}})
	if err != nil || len(made) != 1 {
		t.Fatal(made, err)
	}
	id, ctx := made[0].ID, context.Background()
	m := New(store)

	hubReport.Store(1000)
	s := m.Poll(ctx, id)
	if s.State != model.StateOnline || s.LatencyMs != 0 || s.Facts.Address != "10.0.0.7" || s.Interfaces[0].RxBps != nil {
		t.Fatalf("%+v", s)
	}
	hubReport.Store(1010) // 10 s later by the device's report, whenever we ask
	rate := func() float64 {
		r := m.Poll(ctx, id).Interfaces[0].RxBps
		if r == nil {
			return -1
		}
		return *r
	}
	if r := rate(); r != 8000 {
		t.Errorf("%v bit/s", r)
	}
	if r := rate(); r != 8000 {
		t.Errorf("%v bit/s from the same report again", r)
	}

	// Another address of the controller: a new session there, and the device goes over to it.
	if _, err := store.Update(hub.ID, inventory.Input{Driver: "hub", Host: "10.0.0.2", Name: "Hub"}); err != nil {
		t.Fatal(err)
	}
	m.Forget(hub.ID, false)
	if s = m.Poll(ctx, id); s.State != model.StateOnline || hubOpened.Load() != 2 {
		t.Errorf("%s after %d sessions: %s", s.State, hubOpened.Load(), s.Error)
	}

	// The controller away: the device is no trouble of its own.
	hubDown.Store(true)
	defer hubDown.Store(false)
	for range downAfter {
		s = m.Poll(ctx, id)
	}
	if s.State != model.StateNoController || len(s.Issues) != 0 {
		t.Errorf("%+v", s)
	}
	for range downAfter {
		s = m.Poll(ctx, hub.ID)
	}
	if s.Issues == nil && s.State == model.StateOffline {
		t.Errorf("%+v", s)
	}

	gone, err := store.Delete(hub.ID)
	if err != nil || len(gone) != 2 || len(store.List()) != 0 {
		t.Errorf("%v, %v, %d left", gone, err, len(store.List()))
	}
}
