package inbox

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/discovery"
	_ "nettoolbox/internal/drivers/airos"
	_ "nettoolbox/internal/drivers/routeros"
	_ "nettoolbox/internal/drivers/snmp"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/topology"
)

type world struct {
	*testing.T
	*Service
	dir    string
	store  *inventory.Store
	clock  time.Time
	there  []Thing
	failed []string
	asked  []discovery.Options
	snmp   bool

	strangers []topology.Stranger
	told      []string
	mine      map[string]string // MAC or address -> id, as the map knows
	alerted   []string
}

func (w *world) Strangers() ([]topology.Stranger, []string) { return w.strangers, w.told }
func (w *world) Known(l []model.Neighbor) []string {
	out := make([]string, len(l))
	for i, n := range l {
		out[i] = w.mine[cmp.Or(n.MAC, n.Address)]
	}
	return out
}
func (w *world) Found(name, host, text string) {
	w.alerted = append(w.alerted, name+"|"+host+"|"+text)
}

func (w *world) open() {
	w.Helper()
	s, err := New(w.dir, Deps{Store: w.store, Map: w, Alerts: w})
	if err != nil {
		w.Fatal(err)
	}
	s.now = func() time.Time { return w.clock }
	s.look = func(_ context.Context, o discovery.Options, snmp bool) ([]Thing, []string) {
		w.asked, w.snmp = append(w.asked, o), snmp
		return slices.Clone(w.there), w.failed
	}
	w.Service = s
}

func newWorld(t *testing.T) *world {
	w := &world{T: t, dir: t.TempDir(), clock: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC), mine: map[string]string{}}
	box, err := secrets.Open(w.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if w.store, err = inventory.Open(w.dir, box); err != nil {
		t.Fatal(err)
	}
	w.open()
	return w
}

func (w *world) add(driver, host string) string {
	w.Helper()
	d, err := w.store.Create(inventory.Input{Driver: driver, Host: host, Name: host, Config: map[string]any{"username": "a"}, Secrets: map[string]string{"password": "x", "community": "x"}})
	if err != nil {
		w.Fatal(err)
	}
	return d.ID
}

// after moves the clock and does what is due then.
func (w *world) after(d time.Duration) {
	w.clock = w.clock.Add(d)
	w.tick(context.Background())
}

func (w *world) names() string {
	var out []string
	for _, it := range w.Overview().Items {
		out = append(out, it.Name)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (w *world) want(items string, alerts int) {
	w.Helper()
	if got := w.names(); got != items {
		w.Errorf("items %q, want %q", got, items)
	}
	if len(w.alerted) != alerts {
		w.Errorf("alerts %q, want %d", w.alerted, alerts)
	}
}

var (
	core = Thing{Name: "core", Vendor: "MikroTik", Model: "CCR2004", MAC: "48:A9:8A:00:00:01", Address: "10.0.0.1", Driver: "routeros"}
	roof = Thing{Name: "roof", Vendor: "Ubiquiti", Model: "LBE", MAC: "80:2A:A8:00:00:02", Address: "10.0.0.2", Driver: "airos", Family: "airos"}
	rack = Thing{Name: "rack", Vendor: "Cisco", Address: "10.0.0.3", Driver: "snmp"}
)

func TestSchedule(t *testing.T) {
	w := newWorld(t)
	w.there = []Thing{core}
	w.after(48 * time.Hour)
	if len(w.asked) != 0 {
		t.Fatal("searches without being asked to")
	}
	w.want("", 0)
	if err := w.Set(Settings{Every: 6, SNMP: true, Networks: []string{"10.9.0.0/30"}}); err != nil {
		t.Fatal(err)
	}
	w.after(time.Minute) // the first one: all of it was there before
	if len(w.asked) != 1 || !slices.Equal(w.asked[0].Targets, []string{"10.9.0.1", "10.9.0.2"}) || !w.snmp {
		t.Fatalf("%+v", w.asked)
	}
	w.want("core", 0)
	w.there = []Thing{core, roof}
	w.after(5 * time.Hour)
	w.want("core", 0) // not yet
	w.after(time.Hour)
	w.want("core roof", 1)
	if w.alerted[0] != "roof|10.0.0.2|Found on the network: Ubiquiti LBE at 10.0.0.2" {
		t.Error(w.alerted[0])
	}
	w.open() // it goes on after a restart
	w.after(6 * time.Hour)
	w.want("core roof", 1)
	if o := w.Overview(); !o.Next.Equal(w.clock.Add(6*time.Hour)) || o.Every != 6 {
		t.Errorf("%+v", o)
	}

	// With another network more answer at once, and that is no news.
	if err := w.Set(Settings{Every: 6, SNMP: true}); err != nil {
		t.Fatal(err)
	}
	w.there = append(w.there, rack)
	n := len(w.asked)
	w.after(time.Minute)
	w.want("core rack roof", 1)
	w.there = append(w.there, Thing{Address: "10.0.0.3", Port: 1161, Driver: "snmp"})
	w.after(time.Minute)
	if len(w.asked) != n+1 {
		t.Errorf("%d searches after a change of the networks", len(w.asked)-n)
	}
	// Another interval asks nothing by itself.
	if err := w.Set(Settings{Every: 24, SNMP: true}); err != nil {
		t.Fatal(err)
	}
	w.after(6 * time.Hour)
	if len(w.asked) != n+1 {
		t.Error("a search before its time")
	}
	w.after(24 * time.Hour)
	w.want(" core rack roof", 2)
	if last := w.alerted[len(w.alerted)-1]; last != "10.0.0.3:1161|10.0.0.3:1161|Found on the network: a device at 10.0.0.3:1161" {
		t.Error(last)
	}
	w.there = w.there[:len(w.there)-1]
	w.st.Items = w.st.Items[:len(w.st.Items)-1]
	w.alerted = w.alerted[:1]
	// Asked by hand: who asks sees the page.
	w.there = append(w.there, Thing{Name: "new", MAC: "02:00:00:00:00:09", Address: "10.0.0.9"})
	w.search(context.Background(), false)
	w.want("core new rack roof", 1)
	// A clock that was set back must not stop the searches.
	n = len(w.asked)
	w.after(-24 * time.Hour)
	if len(w.asked) != n+1 {
		t.Error("no search after the clock was set back")
	}
}

func TestFirstFailed(t *testing.T) {
	w := newWorld(t)
	w.failed = []string{"SNMP: no network"}
	w.Set(Settings{Every: 1})
	w.after(time.Hour)
	if o := w.Overview(); len(o.Failed) != 1 || w.snmp {
		t.Errorf("%+v", o)
	}
	w.failed, w.there = nil, []Thing{core} // it could not be found before
	w.after(time.Hour)
	w.want("core", 0)
	w.there = append(w.there, roof)
	w.after(time.Hour)
	w.want("core roof", 1)
}

func TestSame(t *testing.T) {
	with := func(x Thing, f func(*Thing)) Thing { f(&x); return x }
	for _, c := range []struct {
		name string
		a, b Thing
		same bool
	}{
		{"moved", core, with(core, func(x *Thing) { x.Address = "10.0.0.50" }), true},
		{"renamed", core, with(core, func(x *Thing) { x.Name = "edge" }), true},
		{"another port", core, with(core, func(x *Thing) { x.MAC = "48:A9:8A:00:00:07" }), true},
		{"with the domain", core, with(core, func(x *Thing) { x.MAC, x.Name = "", "Core.lan" }), true},
		{"over SNMP", core, Thing{Name: "core", Address: "10.0.0.1", Driver: "snmp"}, true},
		{"without a name", core, Thing{Address: "10.0.0.1"}, true},
		{"the address went to another", core, with(roof, func(x *Thing) { x.Address = "10.0.0.1" }), false},
		{"the same, nameless", with(core, func(x *Thing) { x.Name = "" }), with(roof, func(x *Thing) { x.Address, x.Name = "10.0.0.1", "" }), false},
		{"another without a MAC", rack, Thing{Name: "pdu", Address: "10.0.0.3"}, false},
		{"behind a port", rack, with(rack, func(x *Thing) { x.Port = 1161 }), false},
		{"the same licence", with(core, func(x *Thing) { x.Software = "ABCD" }), Thing{Name: "x", MAC: "02:00:00:00:00:01", Address: "10.0.0.8", Software: "ABCD"}, true},
		{"no address", with(core, func(x *Thing) { x.Address = "" }), with(roof, func(x *Thing) { x.Address = "" }), false},
	} {
		w := newWorld(t)
		w.there = []Thing{c.a}
		w.search(context.Background(), false)
		w.clock = w.clock.Add(time.Hour)
		w.there = []Thing{c.b}
		w.search(context.Background(), false)
		if n := len(w.st.Items); (n == 1) != c.same && !(c.a.MAC == "" && !c.same && c.a.Port == c.b.Port) {
			t.Errorf("%s: %d items", c.name, n)
		}
	}
}

// Nothing but an address and a name: when another one answers there, the old one has gone.
func TestReplaced(t *testing.T) {
	w := newWorld(t)
	w.there = []Thing{rack}
	w.search(context.Background(), false)
	w.clock = w.clock.Add(time.Hour)
	w.there = []Thing{{Name: "pdu", Address: rack.Address, Driver: "snmp"}}
	w.search(context.Background(), false)
	w.want("pdu", 0)
}

func TestLearn(t *testing.T) {
	w := newWorld(t)
	w.there = []Thing{core}
	w.search(context.Background(), false)
	w.there = []Thing{{Name: "core", Vendor: "RouterOS box", Version: "7.20", Address: "10.0.0.1", Driver: "snmp"}}
	w.search(context.Background(), false)
	it := w.Overview().Items[0]
	if it.Vendor != "MikroTik" || it.Driver != "routeros" || it.Model != "CCR2004" || it.MAC != core.MAC || it.Version != "7.20" {
		t.Errorf("%+v", it)
	}
	// The other way round its own protocol is believed.
	w = newWorld(t)
	w.there = []Thing{{Name: "core", Vendor: "RouterOS box", Address: "10.0.0.1", Driver: "snmp"}}
	w.search(context.Background(), false)
	w.there = []Thing{core}
	w.search(context.Background(), false)
	if it := w.Overview().Items[0]; it.Vendor != "MikroTik" || it.Driver != "routeros" || it.MAC != core.MAC {
		t.Errorf("%+v", it)
	}
	// A UniFi access point is not added by itself, whatever else answers there.
	w = newWorld(t)
	w.there = []Thing{{Name: "ap", Vendor: "Ubiquiti", Family: "unifi", MAC: "74:AC:B9:00:00:01", Address: "10.0.0.6"}, {Name: "ap", Address: "10.0.0.6", Driver: "snmp"}}
	w.search(context.Background(), false)
	if it := w.Overview().Items; len(it) != 1 || it[0].Driver != "" {
		t.Errorf("%+v", it)
	}
}

func TestKnown(t *testing.T) {
	w := newWorld(t)
	fwd := rack
	fwd.Name, fwd.Port = "behind", 1161
	udm := Thing{Name: "udm", Vendor: "Ubiquiti", Family: "console", Driver: "unifi", MAC: "74:AC:B9:00:00:02", Address: "10.0.0.1"}
	w.there = []Thing{core, udm, roof, rack, fwd}
	w.Set(Settings{Every: 1, SNMP: true})
	w.after(time.Hour)
	w.want("behind core rack roof udm", 0)
	w.add("routeros", "10.0.0.1")
	w.want("behind rack roof udm", 0) // another vendor at the same address is another device
	id := w.add("airos", "https://10.0.0.99")
	w.mine[roof.MAC] = id // the map knows its MAC
	w.want("behind rack udm", 0)
	w.mine[rack.Address] = id // what is behind a port of its own is not known by the address
	w.want("behind udm", 0)
	delete(w.mine, rack.Address)
	w.add("snmp", "10.0.0.3:1161")
	w.want("rack udm", 0)
	sw := w.add("snmp", "10.0.0.3")
	w.want("udm", 0)
	if n := w.Waiting(); n != 1 {
		t.Error(n)
	}
	w.after(time.Hour)
	if o := w.Overview(); o.Known != 4 {
		t.Errorf("%d of the list answered", o.Known)
	}
	// Taken off the list it is waiting again, but it is no news.
	if _, err := w.store.Delete(sw); err != nil {
		t.Fatal(err)
	}
	w.after(time.Hour)
	w.want("rack udm", 0)
	// What is in the list and answers for the first time is no news either.
	w.add("routeros", "10.0.0.20")
	w.there = append(w.there, Thing{Name: "hq", Vendor: "MikroTik", Driver: "routeros", MAC: "48:A9:8A:00:00:20", Address: "10.0.0.20"})
	w.after(time.Hour)
	w.want("rack udm", 0)
}

func TestIgnore(t *testing.T) {
	w := newWorld(t)
	w.there = []Thing{core, roof}
	w.search(context.Background(), false)
	id := func(name string) string {
		for _, it := range w.Overview().Items {
			if it.Name == name {
				return it.ID
			}
		}
		return ""
	}
	if err := w.Ignore([]string{id("core"), "nobody"}, true, "Anna"); err != ErrNotFound || w.Waiting() != 2 {
		t.Error(err, w.Waiting())
	}
	if err := w.Ignore([]string{id("core")}, true, "Anna"); err != nil {
		t.Fatal(err)
	}
	w.open()
	if w.Waiting() != 1 {
		t.Error("forgotten at a restart")
	}
	w.there = nil
	w.clock = w.clock.Add(31 * 24 * time.Hour)
	w.search(context.Background(), false)
	w.want("core", 0) // the other one has not been seen for a month
	if it := w.Overview().Items[0]; !it.Ignored || it.By != "Anna" {
		t.Errorf("%+v", it)
	}
	w.Ignore([]string{id("core")}, false, "Oleg")
	if it := w.Overview().Items[0]; it.Ignored || it.By != "" {
		t.Errorf("%+v", it)
	}
	w.search(context.Background(), false)
	w.want("", 0)
}

func TestHear(t *testing.T) {
	w := newWorld(t)
	a, b := w.add("routeros", "10.0.0.1"), w.add("routeros", "10.0.0.2")
	seen := w.clock
	node := func(name, addr, mac, platform, caps, by string) topology.Stranger {
		return topology.Stranger{Node: topology.Node{Name: name, Address: addr, MAC: mac, Platform: platform, Caps: caps, Seen: &seen}, By: []topology.Ear{{Device: by, Port: "ether3"}}}
	}
	w.told = []string{a}
	w.strangers = []topology.Stranger{
		node("gate", "10.0.0.10", "48:a9:8a:00:00:10", "MikroTik", "", a),
		node("phone", "10.0.0.11", "02:00:00:00:00:11", "Yealink", "bridge,telephone", a),
		node("desk", "10.0.0.12", "02:00:00:00:00:12", "Linux", "station", a),
		node("voip", "10.0.0.14", "02:00:00:00:00:14", "Yealink", "telephone", a),
		node("mac", "10.0.0.15", "02:00:00:00:00:15", "Linux", "bridge,station", a),
		node("quiet", "", "02:00:00:00:00:13", "MikroTik", "", a),
	}
	w.after(time.Minute)
	w.want("gate mac", 0) // the first time everybody is new
	if it := w.Overview().Items[0]; it.Heard == nil || *it.Heard != (Ear{a, "ether3"}) || !it.Last.Equal(seen) {
		t.Errorf("%+v", it)
	}
	if len(w.asked) != 0 {
		t.Error("a search nobody asked for")
	}
	// The second device tells its neighbours for the first time, the first one has got a new one.
	w.told = []string{a, b}
	w.strangers = append(w.strangers, node("far", "10.0.0.20", "02:00:00:00:00:20", "Cisco", "router", b))
	w.after(30 * time.Second) // too soon to look again
	w.want("gate mac", 0)
	w.after(30 * time.Second)
	w.want("far gate mac", 0)
	w.strangers = append(w.strangers, node("late", "10.0.0.21", "02:00:00:00:00:21", "Ubiquiti", "", b))
	w.strangers = append(w.strangers, node("ours", "10.0.0.30", "02:00:00:00:00:30", "MikroTik", "", b))
	w.mine["02:00:00:00:00:30"] = b // of the list after all: no news
	w.open()
	w.after(time.Second)
	w.want("far gate late mac", 1)
	for _, it := range w.Overview().Items {
		if want := map[string]string{"gate": "routeros", "far": "snmp", "late": "", "mac": "snmp"}[it.Name]; it.Driver != want {
			t.Errorf("%s: %q", it.Name, it.Driver)
		}
	}
	// It answers to a search too: the same one, and no news.
	w.there = []Thing{{Name: "gate", Vendor: "MikroTik", Model: "hAP", Driver: "routeros", MAC: "48:A9:8A:00:00:10", Address: "10.0.0.10"}}
	w.search(context.Background(), true)
	w.want("far gate late mac", 1)
}

func TestSearch(t *testing.T) {
	w := newWorld(t)
	started, release := make(chan struct{}), make(chan struct{})
	w.look = func(ctx context.Context, _ discovery.Options, _ bool) ([]Thing, []string) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return []Thing{core}, nil
	}
	if err := w.Search(); err != nil {
		t.Fatal(err)
	}
	if err := w.Search(); err != ErrBusy || !w.Overview().Busy {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.Service.Run(ctx) }()
	<-started
	if err := w.Search(); err != ErrBusy {
		t.Error(err)
	}
	close(release)
	for w.Overview().Busy {
		time.Sleep(time.Millisecond)
	}
	w.want("core", 0)
	cancel()
	<-done
}

func TestFile(t *testing.T) {
	w := newWorld(t)
	w.there = []Thing{core}
	w.search(context.Background(), false)
	p := filepath.Join(w.dir, "inbox.json")
	// A search that was cut off says nothing.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.there = []Thing{core, roof}
	w.search(ctx, false)
	w.want("core", 0)
	if w.Overview().Busy {
		t.Error("still searching")
	}
	if err := os.WriteFile(p, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(w.dir, Deps{Store: w.store}); err == nil || !strings.Contains(err.Error(), "inbox.json") {
		t.Error(err)
	}
}

func TestMany(t *testing.T) {
	w := newWorld(t)
	for i := range maxItems + 5 {
		w.there = append(w.there, Thing{Name: "x", MAC: string(rune(0x4e00 + i)), Address: ""})
	}
	w.search(context.Background(), false)
	if n := len(w.st.Items); n != maxItems {
		t.Error(n)
	}
	w.Set(Settings{Every: 1})
	if err := w.Set(Settings{Networks: make([]string, 3)}); err != nil {
		t.Error("empty lines: ", err)
	}
	var many []string
	for i := range maxNets + 1 {
		many = append(many, "10.0.0."+string(rune('0'+i%10))+string(rune('0'+i/10%10)))
	}
	if err := w.Set(Settings{Networks: many}); err == nil {
		t.Error("too many networks")
	}
}

func TestVersion(t *testing.T) {
	for in, want := range map[string]string{"7.24.5 (stable) 2026-09-29 14:21:27": "7.24.5 (stable)", "8.7.17": "8.7.17", "": "", "2026-09-29": "2026-09-29"} {
		if got := version(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
