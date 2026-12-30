package topology

import (
	"context"
	"slices"
	"testing"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
)

func TestStrangers(t *testing.T) {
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
	mon, ctx := monitor.New(store), context.Background()
	var ids []string
	for _, h := range []string{"1.lan", "2.lan"} {
		d, err := store.Create(inventory.Input{Driver: "topofake", Host: h, Name: h})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, d.ID)
		mon.Poll(ctx, d.ID)
	}
	s, err := New(dir, store, mon)
	if err != nil {
		t.Fatal(err)
	}
	if list, told := s.Strangers(); len(list) != 0 || len(told) != 0 {
		t.Fatal(list, told)
	}
	s.Read(ctx, 0)
	if list, told := s.Strangers(); len(list) != 0 || len(told) != 2 { // each other they know
		t.Fatal(list, told)
	}
	now := time.Now().UTC()
	new1 := model.Neighbor{Interface: "e1", MAC: "02:00:00:00:77:01", Address: "10.0.0.77", Identity: "gate"}
	for _, id := range ids {
		s.take(id, []model.Neighbor{new1, new1}, nil, now)
	}
	list, _ := s.Strangers()
	if len(list) != 1 || list[0].Name != "gate" || list[0].Address != "10.0.0.77" || !slices.Equal(list[0].By, []Ear{{ids[0], "e1"}, {ids[1], "e1"}}) {
		t.Fatalf("%+v", list)
	}
	if err := s.Hide(list[0].ID, list[0].Name, true); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Strangers(); len(list) != 0 {
		t.Errorf("hidden on the map: %+v", list)
	}

	got := s.Known([]model.Neighbor{
		{MAC: "02:00:00:00:00:01"}, // by the MAC, at another address
		{Address: "10.0.0.2"},
		new1,
		{Identity: "h-1.lan", MAC: "02:00:00:00:77:02", Address: "10.0.0.78"}, // only the name is the same
		{},
	})
	if want := []string{ids[0], ids[1], "", "", ""}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}
