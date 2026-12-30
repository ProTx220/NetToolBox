package trends

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
)

// plain is a driver that is only there to be named.
type plain struct{}

func (plain) Info() driver.Info                          { return driver.Info{ID: "plain", Vendor: "X", Name: "X"} }
func (plain) Open(driver.Target) (driver.Session, error) { return nil, driver.ErrUnsupported }
func init()                                              { driver.Register(plain{}) }

type bench struct {
	*Service
	t   *testing.T
	dir string
	at  time.Time
	id  string
}

func newBench(t *testing.T) *bench {
	t.Helper()
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	st, err := inventory.Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, dir: dir, at: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), id: "abc"}
	b.Service = New(dir, st, monitor.New(st))
	b.now = func() time.Time { return b.at }
	return b
}

// again is the program after a restart.
func (b *bench) again() {
	now := b.now
	b.Service = New(b.dir, b.store, b.mon)
	b.now = now
}

func (b *bench) poll(after time.Duration, sn model.Snapshot) {
	b.at = b.at.Add(after)
	sn.CheckedAt = b.at
	if sn.State == "" {
		sn.State = model.StateOnline
	}
	b.see(b.id, sn)
}

func (b *bench) view(back time.Duration, port string) *View {
	b.t.Helper()
	v, err := b.View(b.id, b.at.Add(-back), b.at.Add(time.Second), port)
	if err != nil {
		b.t.Fatal(err)
	}
	return v
}

func cpu(v float64) model.Snapshot {
	return model.Snapshot{Health: &model.Health{CPUPct: &v}}
}

// at gives the value of the step in which t lies.
func at(v *View, n Numbers, t time.Time) float64 { return n[(t.UnixMilli()-v.From)/v.Step] }

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-3*math.Max(1, math.Abs(b)) }

func known(n Numbers) (out []float64) {
	for _, v := range n {
		if !math.IsNaN(v) {
			out = append(out, v)
		}
	}
	return out
}

func TestStepsAndPeaks(t *testing.T) {
	b := newBench(t)
	start := b.at
	b.poll(0, cpu(10))
	b.poll(30*time.Second, cpu(90))
	b.poll(30*time.Second, cpu(20)) // the next minute
	v := b.view(time.Hour, "")
	if v.Step != 60_000 {
		t.Fatal(v.Step)
	}
	c := v.Series["cpu"]
	if a, p := at(v, c.Avg, start), at(v, c.Peak, start); !near(a, 50) || !near(p, 90) {
		t.Error(a, p)
	}
	if a := at(v, c.Avg, start.Add(time.Minute)); !near(a, 20) { // it goes on still
		t.Error(a)
	}
	if n := len(known(c.Avg)); n != 2 {
		t.Error(n, "the rest was not measured")
	}
	// The peak of one poll is there in the year too.
	y := b.view(365*day, "").Series["cpu"]
	if p := slices.Max(known(y.Peak)); !near(p, 90) {
		t.Error(p)
	}
	js, err := json.Marshal(c)
	if err != nil || !strings.Contains(string(js), "null") || !strings.Contains(string(js), "50,20") {
		t.Error(string(js), err)
	}
}

// Somebody looks at the page: ten polls in the time of one. They must not count ten times.
func TestWatchedWeighsNoMore(t *testing.T) {
	b := newBench(t)
	b.poll(0, cpu(0))
	for range 10 {
		b.poll(30*time.Second, cpu(0))
	}
	for range 100 {
		b.poll(3*time.Second, cpu(100))
	}
	v := b.view(30*day, "").Series["cpu"]
	if a := known(v.Avg); len(a) != 1 || a[0] < 45 || a[0] > 52 { // half of the ten minutes
		t.Error(a)
	}
}

func TestSignalKeepsTheLowest(t *testing.T) {
	b := newBench(t)
	for _, x := range []float64{-80, -118, -85} {
		b.poll(10*time.Second, model.Snapshot{Modems: []model.Modem{{ID: "1-1", RSRP: &x}}})
	}
	s := b.view(time.Hour, "").Series["rsrp:1-1"]
	if p := known(s.Peak); len(p) != 1 || !near(p[0], -118) {
		t.Error(p)
	}
	// Also when several steps are shown as one.
	x := -125.0
	b.poll(50*time.Second, model.Snapshot{Modems: []model.Modem{{ID: "1-1", RSRP: &x}}})
	if p := known(b.view(day, "").Series["rsrp:1-1"].Peak); len(p) != 1 || !near(p[0], -125) {
		t.Error(p)
	}
}

func TestStates(t *testing.T) {
	b := newBench(t)
	start := b.at
	b.poll(0, cpu(5))
	held := cpu(77)
	held.Misses = 1
	b.poll(time.Minute, held) // a lost poll repeats old figures
	off := cpu(77)            // and so may an absence
	off.State = model.StateOffline
	b.poll(time.Minute, off)
	refused := model.Snapshot{State: model.StateAuthFailed}
	b.poll(time.Minute, refused)
	lost := model.Snapshot{State: model.StateNoController}
	b.poll(time.Minute, lost)
	v := b.view(time.Hour, "")
	if c := known(v.Series["cpu"].Avg); len(c) != 1 || !near(c[0], 5) {
		t.Error(c)
	}
	up := v.Series["up"]
	for i, want := range []float64{1, math.NaN(), 0, 1, math.NaN()} {
		if got := at(v, up.Avg, start.Add(time.Duration(i)*time.Minute)); got != want && !(math.IsNaN(got) && math.IsNaN(want)) {
			t.Errorf("minute %d: %v, want %v", i, got, want)
		}
	}
	// The same poll told twice is one.
	sn := cpu(100)
	b.poll(time.Minute, sn)
	b.poll(0, cpu(0))
	v = b.view(time.Hour, "")
	if a := at(v, v.Series["cpu"].Avg, start.Add(5*time.Minute)); !near(a, 100) {
		t.Error(a)
	}
}

func TestRestart(t *testing.T) {
	b := newBench(t)
	for _, up := range []int64{1000, 1030, 20, 50, 0, 80} {
		b.poll(time.Minute, model.Snapshot{Health: &model.Health{UptimeSec: up}})
	}
	r := b.view(time.Hour, "").Series["restart"]
	if r == nil || len(known(r.Peak)) != 1 {
		t.Fatal(r)
	}
}

func ports2(rates ...float64) model.Snapshot {
	var sn model.Snapshot
	for i, r := range rates {
		half := r / 2
		sn.Interfaces = append(sn.Interfaces, model.Interface{ID: fmt.Sprintf("ether%d", i+1), Name: fmt.Sprintf("ether%d", i+1), Up: true, RxBps: &r, TxBps: &half})
	}
	return sn
}

func TestPorts(t *testing.T) {
	b := newBench(t)
	sn := ports2(1e6, 5e8, 0)
	big := 9e9
	sn.Interfaces = append(sn.Interfaces,
		model.Interface{ID: "<pppoe-anna>", Name: "<pppoe-anna>", Up: true, RxBps: &big, TxBps: &big},
		model.Interface{ID: "ether9", Name: "ether9", RxBps: new(float64), TxBps: new(float64)},        // down
		model.Interface{ID: "veth", Name: "veth", Up: true, Uncounted: true, RxBps: &big, TxBps: &big}) // tells nothing
	b.poll(0, sn)
	v := b.view(time.Hour, "")
	if len(v.Ports) != 3 || v.Ports[0].ID != "ether2" || v.Port != "ether2" || !near(v.Ports[0].RxAvg, 5e8) || !near(v.Ports[0].TxPeak, 2.5e8) {
		t.Errorf("%+v", v.Ports)
	}
	if v.Series["rx:ether2"] == nil || v.Series["tx:ether2"] == nil || v.Series["rx:ether1"] != nil {
		t.Error("only the picked port is sent")
	}
	if v = b.view(time.Hour, "ether3"); v.Port != "ether3" || known(v.Series["rx:ether3"].Avg)[0] != 0 {
		t.Error("nothing went through it, and that is known")
	}
	if v = b.view(time.Hour, "gone"); v.Port != "ether2" {
		t.Error(v.Port)
	}
	many := make([]float64, 200)
	sn = ports2(many...)
	sn.Interfaces[150].Uplink = true
	if l := ports(sn.Interfaces); len(l) != maxPorts || l[0].ID != "ether151" || l[1].ID != "ether1" {
		t.Error(len(l), l[0].ID)
	}
}

// Stopped in the middle of a step, twice: what was measured on both sides belongs together.
func TestStoppedAndStarted(t *testing.T) {
	b := newBench(t)
	start := b.at
	b.poll(0, cpu(10))
	b.save(true)
	b.again()
	b.poll(20*time.Second, cpu(40)) // the first poll counts 30 s again
	b.save(true)
	b.again()
	v := b.view(time.Hour, "")
	c := v.Series["cpu"]
	if a, p := at(v, c.Avg, start), at(v, c.Peak, start); !near(a, 25) || !near(p, 40) {
		t.Error(a, p)
	}
	if v.Since != start.UnixMilli() {
		t.Error(v.Since)
	}
	for i := range levels {
		if n := len(b.device(b.id).books[i].files()); n != 1 {
			t.Error(levels[i].name, n)
		}
	}
}

// A power cut leaves half a record at the end. The next one must not be lost behind it.
func TestTornFile(t *testing.T) {
	b := newBench(t)
	start := b.at
	b.poll(0, cpu(10))
	b.save(true)
	path := b.device(b.id).books[0].files()[0]
	whole, _ := os.ReadFile(path)
	for cut := 1; cut < len(whole); cut += 3 {
		if err := os.WriteFile(path, append(slices.Clone(whole), whole[:cut]...), 0o600); err != nil {
			t.Fatal(err)
		}
		b.again()
		b.poll(5*time.Minute, cpu(60))
		b.save(true)
		v := b.view(20*time.Hour, "")
		if a, z := at(v, v.Series["cpu"].Avg, start), at(v, v.Series["cpu"].Avg, b.at); !near(a, 10) || !near(z, 60) {
			t.Fatal(cut, a, z)
		}
	}
	os.WriteFile(path, []byte("something else entirely, much longer than a record"), 0o600)
	b.again()
	b.poll(time.Minute, cpu(60))
	b.save(true)
	if v := b.view(time.Minute, ""); !near(at(v, v.Series["cpu"].Avg, b.at), 60) {
		t.Error("begun anew")
	}
}

// A bit that fell over on the disk: that row is not believed.
func TestDamagedRow(t *testing.T) {
	b := newBench(t)
	start := b.at
	b.poll(0, cpu(10))
	b.poll(time.Minute, cpu(60))
	b.save(true)
	path := b.device(b.id).books[0].files()[0]
	data, _ := os.ReadFile(path)
	data[len(data)-1] ^= 0x40
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	b.again()
	v := b.view(time.Hour, "")
	if a, z := at(v, v.Series["cpu"].Avg, start), at(v, v.Series["cpu"].Avg, b.at); !near(a, 10) || !math.IsNaN(z) {
		t.Error(a, z)
	}
}

// A new series after the file was begun, in a program that did not write its beginning.
func TestNamesGoOn(t *testing.T) {
	b := newBench(t)
	b.poll(0, ports2(1, 2))
	b.save(true)
	b.again()
	b.poll(time.Minute, ports2(3, 4, 5))
	b.save(true)
	v := b.view(time.Hour, "ether3")
	if len(v.Ports) != 3 || !near(v.Ports[0].RxPeak, 5) || !near(v.Ports[1].RxPeak, 4) || !near(v.Ports[2].RxPeak, 3) {
		t.Errorf("%+v", v.Ports)
	}
}

// Two years of a device: the levels, how long each is kept, and how much room it takes.
func TestLongHistory(t *testing.T) {
	b := newBench(t)
	begin := b.at
	for i := range 2 * 365 * 12 {
		sn := ports2(1e6, 2e6)
		c := float64(i % 100)
		sn.Health = &model.Health{CPUPct: &c}
		b.poll(2*time.Hour, sn)
		if i%60 == 0 {
			b.save(false)
		}
	}
	b.save(true)
	for i, want := range []int{4, 3, 3} { // days, months, years at most
		if n := len(b.device(b.id).books[i].files()); n > want || n == 0 {
			t.Error(levels[i].name, n, b.device(b.id).books[i].files())
		}
	}
	for back, step := range map[time.Duration]time.Duration{3 * time.Hour: time.Minute, day: 2 * time.Minute, 7 * day: 15 * time.Minute, 30 * day: time.Hour, 365 * day: 12 * time.Hour} {
		v := b.view(back, "")
		if v.Step != step.Milliseconds() || v.Count > 2*maxPoints || len(v.Series["cpu"].Avg) != v.Count {
			t.Errorf("%v: step %v, %d", back, time.Duration(v.Step)*time.Millisecond, v.Count)
		}
	}
	if v := b.view(365*day, ""); len(known(v.Series["cpu"].Avg)) < 725 || v.Since <= begin.UnixMilli() || v.Since < b.at.Add(-800*day).UnixMilli() {
		t.Error(len(known(v.Series["cpu"].Avg)), v.Since)
	}
	// Ten days ago the minutes are gone, the quarters are not.
	v, err := b.View(b.id, b.at.Add(-11*day), b.at.Add(-10*day), "")
	if err != nil || v.Step != (15*time.Minute).Milliseconds() || len(known(v.Series["cpu"].Avg)) != 12 {
		t.Error(err, v.Step)
	}
}

func TestSpans(t *testing.T) {
	b := newBench(t)
	for _, x := range [][2]time.Duration{{0, 0}, {-time.Hour, -2 * time.Hour}, {-500 * day, 0}, {time.Hour, 2 * time.Hour}} {
		if _, err := b.View(b.id, b.at.Add(x[0]), b.at.Add(x[1]), ""); err != ErrSpan {
			t.Error(x, err)
		}
	}
	v := b.view(day, "")
	if js, err := json.Marshal(v); err != nil || !strings.Contains(string(js), `"series":{},"ports":[]`) {
		t.Error(string(js), err)
	}
}

func TestRemoved(t *testing.T) {
	b := newBench(t)
	d, err := b.store.Create(inventory.Input{Driver: "plain", Host: "a.lan", Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{d.ID, "gone"} {
		b.id = id
		b.poll(0, cpu(1))
	}
	b.save(true)
	b.again()
	b.begin()
	if _, err := os.Stat(filepath.Join(b.dir, "trends", d.ID)); err != nil {
		t.Error("of a device that is there:", err)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "trends", "gone")); err == nil {
		t.Error("the history of a removed device is still there")
	}
}

func TestPack(t *testing.T) {
	for _, v := range []float64{0, 1, -118.5, 99.99, 1e10, 12345678, 0.01, -0.3} {
		x := pack(v)
		if got := unpack([]byte{byte(x >> 16), byte(x >> 8), byte(x)}); math.Abs(got-v) > 5e-5*math.Abs(v) {
			t.Error(v, got)
		}
	}
}

// One busy device for a day at the finest level: it says what a fleet needs on the disk.
func TestRoom(t *testing.T) {
	b := newBench(t)
	r := make([]float64, 10)
	for i := range 2 * 60 * 24 {
		for k := range 3 {
			r[k] = float64((i*7919 + k*104729) % 1e6)
		}
		sn := ports2(r...)
		c := float64(i * 31 % 100)
		sn.Health = &model.Health{CPUPct: &c, MemPct: &c, TempC: &c}
		b.poll(30*time.Second, sn)
	}
	b.save(true)
	var sizes []int64
	for _, k := range b.device(b.id).books {
		all := int64(0)
		for _, f := range k.files() {
			i, _ := os.Stat(f)
			all += i.Size()
		}
		sizes = append(sizes, all)
	}
	t.Logf("a day: %v bytes", sizes)
	if sizes[0] > 200_000 {
		t.Error("too much")
	}
}
