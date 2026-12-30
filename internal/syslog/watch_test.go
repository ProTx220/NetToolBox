package syslog

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

func (r *rig) watch(w Watch) Watch {
	r.t.Helper()
	w, err := r.SaveWatch(w)
	if err != nil {
		r.t.Fatal(err)
	}
	return w
}

// news gives what was told since the last time.
func (r *rig) news() string {
	out := strings.Join(r.told, "|")
	r.told = nil
	return out
}

func TestWatchTexts(t *testing.T) {
	r := newRig(t)
	r.device("A", "routeros", "10.0.0.1", model.Facts{})
	w := r.watch(Watch{Name: "W", Text: " Login Failure \n\nlink DOWN\nlink DOWN", Except: "from 10.0.0.9\n ether5 ", Quiet: 1})
	if w.Text != "Login Failure\nlink DOWN" || w.Except != "from 10.0.0.9\nether5" {
		t.Errorf("%q %q", w.Text, w.Except)
	}
	for _, c := range []struct {
		text string
		told bool
	}{
		{"system,error login failure for user x from 10.0.0.8", true},
		{"system,error login failure for user x From 10.0.0.9", false},
		{"interface,info ether1 link down", true},
		{"interface,info ETHER5 link down", false},
		{"interface,info ether1 link up", false},
	} {
		r.clock = r.clock.Add(2 * time.Minute)
		r.send("10.0.0.1", c.text)
		if got := r.news(); (got != "") != c.told {
			t.Errorf("%s: %q", c.text, got)
		}
	}
}

func TestWatchTags(t *testing.T) {
	r := newRig(t)
	id := r.device("A", "routeros", "10.0.0.1", model.Facts{})
	r.device("B", "routeros", "10.0.0.2", model.Facts{})
	d, err := r.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.Update(id, inventory.Input{Name: d.Name, Driver: d.Driver, Host: d.Host, Site: d.Site, Tags: []string{"Core"}, Config: map[string]any{"username": "a"}}); err != nil {
		t.Fatal(err)
	}
	r.look()
	r.watch(Watch{Name: "W", Text: "x", Tags: []string{"core", "edge"}, Quiet: 1})
	r.send("10.0.0.2", "system,info x two")
	r.send("10.0.0.1", "system,info x one")
	if got := r.news(); got != "W: x one" {
		t.Error(got)
	}
}

func TestWatchCount(t *testing.T) {
	r := newRig(t)
	r.device("A", "routeros", "10.0.0.1", model.Facts{})
	r.device("B", "routeros", "10.0.0.2", model.Facts{})
	w := r.watch(Watch{Name: "W", Text: "x", Count: 3, Within: 10, Quiet: 30})
	at := func(min int, from string) {
		r.clock = time.Date(2026, 12, 23, 10, min, 0, 0, time.UTC)
		r.send(from, fmt.Sprintf("system,info x %d", min))
	}
	at(0, "10.0.0.1")
	at(1, "10.0.0.2") // another device counts for itself
	at(2, "10.0.0.1")
	at(10, "10.0.0.1") // the first is 10 minutes old: too long ago
	if got := r.news(); got != "" {
		t.Error(got)
	}
	at(11, "10.0.0.1")
	if got := r.news(); got != "W, 3 times in 10 min: x 11" {
		t.Error(got)
	}
	for m := 12; m <= 40; m++ { // it goes on, in the pause
		at(m, "10.0.0.1")
	}
	if got := r.news(); got != "" {
		t.Error(got)
	}
	at(41, "10.0.0.1") // the pause is over, and it still goes on
	if got := r.news(); got != "W, 3 times in 10 min: x 41" {
		t.Error(got)
	}
	// Changed: it is another watch, without the pause of the old one.
	w.Count = 0
	if w = r.watch(w); w.Within != 0 {
		t.Error(w.Within)
	}
	at(42, "10.0.0.1")
	if got := r.news(); got != "W: x 42" {
		t.Error(got)
	}
	r.reopen(r.Store)
	at(43, "10.0.0.1") // the watches are ready after a start too
	if got := r.news(); got != "W: x 43" {
		t.Error(got)
	}
	if _, err := r.DeleteWatch(w.ID); err != nil || len(r.strikes) != 0 {
		t.Error(err, r.strikes)
	}
	at(44, "10.0.0.2")
	if got := r.news(); got != "" {
		t.Error(got)
	}
}

// After an alert it takes as many new messages again, also when the pause is shorter than the time they have.
func TestWatchBeginsAnew(t *testing.T) {
	k, w := &strikes{}, Watch{Count: 3, Within: 60, Quiet: 5}
	for i, want := range []bool{false, false, true, false, false, true} {
		if got := k.hit(w, time.Unix(0, 0).Add(time.Duration(i)*10*time.Minute)); got != want {
			t.Errorf("message %d: %v", i, got)
		}
	}
	for i := range 5 * maxCount { // a storm in the pause does not grow without end
		k.hit(w, time.Unix(3001, int64(i)))
	}
	if len(k.hits) > w.Count {
		t.Error(len(k.hits))
	}
}

func TestWatchForgets(t *testing.T) {
	r := newRig(t)
	id := r.device("A", "routeros", "10.0.0.1", model.Facts{})
	w := r.watch(Watch{Name: "W", Text: "x", Count: 3, Within: 10, Quiet: 30})
	r.send("10.0.0.1", "system,info x")
	if len(r.strikes[w.ID]) != 1 {
		t.Fatal(r.strikes)
	}
	if _, err := r.Store.Delete(id); err != nil {
		t.Fatal(err)
	}
	r.look()
	if len(r.strikes[w.ID]) != 0 {
		t.Error("a removed device is remembered")
	}
}

func TestWatchLimits(t *testing.T) {
	r := newRig(t)
	many := strings.Repeat("a\n", 3)
	for i := range maxTexts + 1 {
		many += fmt.Sprintf("t%d\n", i)
	}
	for _, bad := range []Watch{
		{Name: "x", Text: "y", Quiet: 1, Count: 2},
		{Name: "x", Text: "y", Quiet: 1, Count: 2, Within: 24*60 + 1},
		{Name: "x", Text: "y", Quiet: 1, Count: maxCount + 1, Within: 5},
		{Name: "x", Text: many, Quiet: 1},
		{Name: "x", Text: "y", Except: many, Quiet: 1},
		{Name: "x", Text: "y\n" + strings.Repeat("я", 201), Quiet: 1},
		{Name: "x", Except: "y", Quiet: 1},
	} {
		if _, err := r.SaveWatch(bad); err == nil {
			t.Errorf("taken: %+v", bad)
		}
	}
	r.watch(Watch{Name: "x", Text: strings.Repeat("я", 200), Quiet: 1, Count: -5, Within: 7})
}

func TestTry(t *testing.T) {
	r := newRig(t)
	r.device("A", "routeros", "10.0.0.1", model.Facts{})
	b := r.device("B", "routeros", "10.0.0.2", model.Facts{})
	day := r.clock
	at := func(d time.Duration, from, text string) {
		r.clock = day.Add(d)
		r.send(from, "system,error "+text)
	}
	at(-8*24*time.Hour, "10.0.0.1", "x too old")
	at(-3*time.Hour, "10.0.0.2", "x of b")
	for i := range 7 {
		at(time.Duration(i-60)*time.Minute, "10.0.0.1", fmt.Sprintf("x %d", i))
	}
	at(-10*time.Minute, "10.0.0.1", "y")
	at(-9*time.Minute, "10.0.0.1", "x but not this")
	r.clock = day

	got, err := r.Try(Watch{Text: "x", Except: "not this", Quiet: 3, Off: true}) // needs no name
	if err != nil {
		t.Fatal(err)
	}
	// Of A at 0, 3 and 6 minutes, of B one.
	if got.Matches != 8 || got.Alerts != 4 || got.Days != 7 || !got.Since.IsZero() || len(got.Entries) != tryShown || got.Entries[0].Text != "x 6" {
		t.Errorf("%+v", got)
	}
	if got, _ := r.Try(Watch{Text: "x", Except: "not this", Quiet: 60, Count: 5, Within: 10}); got.Matches != 8 || got.Alerts != 1 {
		t.Errorf("%+v", got)
	}
	if got, _ := r.Try(Watch{Text: "nothing", Quiet: 60}); got.Matches != 0 || got.Alerts != 0 || got.Entries == nil {
		t.Errorf("%+v", got)
	}
	if _, err := r.Try(Watch{Quiet: 60}); err == nil {
		t.Error("taken without a text")
	}
	if r.news(); len(r.Watches()) != 0 || len(r.strikes) != 0 {
		t.Error("a trial leaves traces")
	}
	// What was sent by a device that is gone does not count.
	if _, err := r.Store.Delete(b); err != nil {
		t.Fatal(err)
	}
	r.look()
	if got, _ := r.Try(Watch{Text: "x", Quiet: 3}); slices.ContainsFunc(got.Entries, func(e Entry) bool { return e.Device == b }) || got.Matches != 8 {
		t.Errorf("%+v", got)
	}
}

func TestWatchGroups(t *testing.T) {
	r := newRig(t)
	a := r.device("A", "routeros", "10.0.0.1", model.Facts{})
	r.device("B", "routeros", "10.0.0.2", model.Facts{})
	site, roof := "Lviv", "Roof"
	if _, err := r.Store.Label(inventory.Labels{IDs: []string{a}, Site: &site, Group: &roof}); err != nil {
		t.Fatal(err)
	}
	r.look()
	r.watch(Watch{Name: "W", Text: "x", Groups: []inventory.Group{{Site: "Lviv", Name: "Roof"}}, Quiet: 1})
	r.watch(Watch{Name: "V", Text: "x", Groups: []inventory.Group{{Site: "", Name: "Roof"}}, Quiet: 1})
	r.send("10.0.0.2", "system,info x two")
	r.send("10.0.0.1", "system,info x one")
	if got := r.news(); got != "W: x one" {
		t.Error(got)
	}
}
