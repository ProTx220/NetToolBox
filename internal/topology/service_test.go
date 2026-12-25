package topology

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
)

type fake struct{ host string }

var bLost, broken atomic.Bool

func (fake) Info() driver.Info                            { return driver.Info{ID: "topofake", Name: "Fake"} }
func (fake) Open(t driver.Target) (driver.Session, error) { return fake{t.Host}, nil }
func (fake) Close()                                       {}
func (fake) Health(context.Context) (model.Health, error) { return model.Health{UptimeSec: 9}, nil }
func (f fake) Facts(context.Context) (model.Facts, error) {
	return model.Facts{Hostname: "h-" + f.host, MAC: "02:00:00:00:00:0" + f.host[:1]}, nil
}
func (f fake) Interfaces(context.Context) ([]model.Interface, error) {
	return []model.Interface{{ID: "e1", Type: "Ethernet", Addrs: []string{"10.0.0." + f.host[:1] + "/24"}}}, nil
}
func (f fake) Neighbors(context.Context) ([]model.Neighbor, error) {
	if broken.Load() {
		return nil, errors.New("no rights")
	}
	if f.host == "1.lan" && !bLost.Load() {
		return []model.Neighbor{{Interface: "e1", MAC: "02:00:00:00:00:02"}}, nil
	}
	return nil, nil
}

func init() { driver.Register(fake{}) }

// The clock of Windows moves in steps: two reports can come at the same time.
func TestTakeSameTime(t *testing.T) {
	k, now := &known{}, time.Now().UTC()
	s := &Service{st: state{Devices: map[string]*known{"a": k}}}
	s.take("a", []model.Neighbor{{Interface: "e1", MAC: "02:00:00:00:00:02"}}, nil, now)
	s.take("a", nil, nil, now)
	if len(k.Heard) != 1 || k.Heard[0].Seen.Equal(k.At) {
		t.Errorf("a lost neighbour looks heard: %+v", k)
	}
}

func TestService(t *testing.T) {
	bLost.Store(false)
	broken.Store(false)
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	mon := monitor.New(store)
	var ids []string
	for _, h := range []string{"1.lan", "2.lan"} {
		d, err := store.Create(inventory.Input{Driver: "topofake", Host: h, Name: h})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, d.ID)
	}
	open := func() *Service {
		t.Helper()
		s, err := New(dir, store, mon)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s, ctx := open(), context.Background()
	s.Read(ctx, 0) // nobody polled yet: nothing to ask, and no fall
	for _, id := range ids {
		mon.Poll(ctx, id)
	}
	s.Read(ctx, 0)
	if g := s.Map(); len(g.Links) != 1 || g.Links[0].Old {
		t.Fatalf("%+v", g)
	}
	bLost.Store(true)
	s.Read(ctx, time.Hour) // asked a moment ago
	if g := s.Map(); g.Links[0].Old {
		t.Errorf("%+v", g)
	}
	s.Read(ctx, 0)
	if g := s.Map(); len(g.Links) != 1 || !g.Links[0].Old {
		t.Errorf("%+v", g)
	}
	broken.Store(true)
	s.Read(ctx, 0)
	if f := s.Failed(); f[ids[0]] != "no rights" {
		t.Error(f)
	}
	broken.Store(false)

	if _, err := s.Draw(Drawn{A: ids[0], B: ids[0]}); err == nil {
		t.Error("a link to itself")
	}
	if _, err := s.Draw(Drawn{A: ids[0], B: "nobody"}); err == nil {
		t.Error("a link to nobody")
	}
	d, err := s.Draw(Drawn{A: ids[1], B: ids[0], PortA: "lan1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Draw(Drawn{A: ids[0], B: ids[1], PortB: "lan1"}); err == nil {
		t.Error("the same link again")
	}
	if err := s.Arrange("Lviv", map[string]Point{ids[0]: {1, 2}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Hide("n:x", "x", true); err != nil {
		t.Fatal(err)
	}

	s = open() // the next start
	if g := s.Map(); len(g.Links) != 1 || g.Links[0].Drawn != d.ID {
		t.Errorf("%+v", g)
	}
	if s.Layout("Lviv")[ids[0]] != (Point{1, 2}) || len(s.Layout("")) != 0 || len(s.Hidden()) != 1 {
		t.Error(s.Layout("Lviv"), s.Hidden())
	}
	if err := s.Arrange("Lviv", nil); err != nil || len(s.Layout("Lviv")) != 0 {
		t.Error(err, s.Layout("Lviv"))
	}
	if s.Erase(d.ID) != nil || s.Erase(d.ID) == nil {
		t.Error("erase")
	}
	if _, err := s.Draw(Drawn{A: ids[0], B: ids[1]}); err != nil {
		t.Error(err)
	}
	store.Delete(ids[1])
	if g := s.Map(); len(g.Links) != 0 && g.Nodes[0].ID != ids[0] || len(s.st.Drawn) != 0 {
		t.Errorf("%+v", g)
	}
}
