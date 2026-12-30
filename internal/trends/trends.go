// Package trends keeps what the monitor measures - processor, memory, traffic, signal - for the charts of
// a device: every minute for three days, every quarter of an hour for forty days, every two hours for
// thirteen months. Each step has the average and the worst value, so a short peak is not lost in it.
//
// Nothing is asked of the devices for it. What was not measured leaves a gap, never a zero.
package trends

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
)

const (
	saveEvery = 5 * time.Minute // so much is lost in a power cut; more often would wear out an SD card
	maxPorts  = 64              // of one device
	maxPoints = 720             // in one answer, more or less
	maxSpan   = 400 * day
)

type Service struct {
	dir   string
	store *inventory.Store
	mon   *monitor.Manager
	now   func() time.Time

	mu      sync.Mutex
	devices map[string]*device
	failing bool
	tidied  string
}

type device struct {
	mu     sync.Mutex
	gone   bool // removed: nothing is written any more
	books  [len(levels)]*book
	seen   time.Time
	uptime int64
}

func New(dataDir string, store *inventory.Store, mon *monitor.Manager) *Service {
	return &Service{dir: filepath.Join(dataDir, "trends"), store: store, mon: mon, now: time.Now, devices: map[string]*device{}}
}

func (s *Service) device(id string) *device {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[id]
	if d == nil {
		d = &device{}
		for i, l := range levels {
			d.books[i] = &book{level: l, dir: filepath.Join(s.dir, id)}
		}
		s.devices[id] = d
	}
	return d
}

// see takes one poll.
func (s *Service) see(id string, sn model.Snapshot) {
	if sn.Misses > 0 || sn.CheckedAt.IsZero() {
		return // the figures are those of the poll before
	}
	d := s.device(id)
	d.mu.Lock()
	defer d.mu.Unlock()
	if sn.CheckedAt.Equal(d.seen) || d.gone {
		return // the same poll, told again
	}
	sec := 30 // as often as the fleet is asked
	if !d.seen.IsZero() {
		sec = int(min(max(sn.CheckedAt.Sub(d.seen), time.Second), time.Minute) / time.Second)
	}
	d.seen = sn.CheckedAt
	list := measured(sn)
	if h := sn.Health; h != nil && sn.State == model.StateOnline && h.UptimeSec > 0 {
		if d.uptime > 0 && h.UptimeSec+60 < d.uptime {
			list = append(list, value{key: "restart", avg: 1})
		}
		d.uptime = h.UptimeSec
	}
	if len(list) == 0 {
		return
	}
	for _, b := range d.books {
		b.add(sn.CheckedAt, sec, list)
	}
}

// measured gives the values of a poll. The key is the kind, and for one of several the id of the port,
// modem or radio.
func measured(sn model.Snapshot) []value {
	var out []value
	add := func(key string, v float64) {
		if !math.IsNaN(v) && !math.IsInf(v, 0) && len(key) < 200 {
			out = append(out, value{key: key, avg: v})
		}
	}
	maybe := func(key string, v *float64) {
		if v != nil {
			add(key, *v)
		}
	}
	switch sn.State {
	case model.StateOffline:
		add("up", 0)
		return out
	case model.StateAuthFailed, model.StateError: // it is there
		add("up", 1)
		return out
	case model.StateOnline:
		add("up", 1)
	default:
		return nil
	}
	if sn.LatencyMs > 0 {
		add("latency", float64(sn.LatencyMs))
	}
	if h := sn.Health; h != nil {
		maybe("cpu", h.CPUPct)
		maybe("load", h.Load1)
		maybe("mem", h.MemPct)
		maybe("temp", h.TempC)
	}
	if sn.Clients != nil {
		add("clients", float64(*sn.Clients))
	}
	for _, i := range ports(sn.Interfaces) {
		maybe("rx:"+i.ID, i.RxBps)
		maybe("tx:"+i.ID, i.TxBps)
	}
	for _, m := range sn.Modems {
		maybe("rsrp:"+m.ID, m.RSRP)
		maybe("rsrq:"+m.ID, m.RSRQ)
		maybe("sinr:"+m.ID, m.SINR)
	}
	for _, r := range sn.Radios {
		maybe("signal:"+r.ID, r.SignalDBm)
		maybe("busy:"+r.ID, r.BusyPct)
	}
	return out
}

// ports leaves out those that are down, and the connections of customers that RouterOS shows as ports for
// as long as they last ("<pppoe-anna>"): a server has hundreds, and there are new ones every day.
func ports(list []model.Interface) []model.Interface {
	var out []model.Interface
	for _, i := range list {
		if i.Uncounted || strings.HasPrefix(i.Name, "<") || !i.Up && val(i.RxBps) == 0 && val(i.TxBps) == 0 {
			continue
		}
		out = append(out, i)
	}
	if len(out) > maxPorts {
		slices.SortStableFunc(out, func(a, b model.Interface) int {
			switch {
			case a.Uplink == b.Uplink:
				return 0
			case a.Uplink:
				return -1
			}
			return 1
		})
		out = out[:maxPorts]
	}
	return out
}

func val(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// Run follows the monitor until ctx ends.
func (s *Service) Run(ctx context.Context) {
	events, unsub := s.mon.Hub().Subscribe()
	defer unsub()
	s.begin()
	save := time.NewTicker(saveEvery)
	defer save.Stop()
	for {
		select {
		case <-ctx.Done():
			s.save(true)
			return
		case e := <-events:
			switch {
			case e.Type == "removed":
				s.forget(e.DeviceID)
			case e.Type == "device" && e.Snapshot != nil:
				if _, err := s.store.Get(e.DeviceID); err == nil {
					s.see(e.DeviceID, *e.Snapshot)
				}
			}
		case <-save.C:
			s.save(false)
		}
	}
}

// begin: devices that were removed while nobody watched.
func (s *Service) begin() {
	list, _ := os.ReadDir(s.dir)
	for _, f := range list {
		if _, err := s.store.Get(f.Name()); f.IsDir() && errors.Is(err, inventory.ErrNotFound) {
			s.forget(f.Name())
		}
	}
}

func (s *Service) forget(id string) {
	d := s.device(id)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gone = true
	s.mu.Lock()
	delete(s.devices, id)
	s.mu.Unlock()
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		log.Printf("trends: %v", err)
	}
}

// save writes what is finished; at the end also the steps that are going on.
func (s *Service) save(end bool) {
	s.mu.Lock()
	list := make([]*device, 0, len(s.devices))
	for _, d := range s.devices {
		list = append(list, d)
	}
	today := s.now().UTC().Format(time.DateOnly)
	tidy := s.tidied != today
	s.tidied = today
	s.mu.Unlock()
	var failed error
	for _, d := range list {
		d.mu.Lock()
		for _, b := range d.books {
			if d.gone {
				break
			}
			if end {
				b.close()
			}
			if err := b.write(); err != nil {
				failed = err
			}
			if tidy {
				b.tidy(s.now())
			}
		}
		d.mu.Unlock()
	}
	if failed != nil && !s.failing { // a full disk is news once, not every five minutes
		log.Printf("trends: %v", failed)
	}
	s.failing = failed != nil
}

// Series is one value over time, step by step; NaN is a step without a value.
type Series struct {
	Avg  Numbers `json:"avg"`
	Peak Numbers `json:"peak"` // the highest, or the lowest where that is the bad one
}

type Numbers []float64

func (n Numbers) MarshalJSON() ([]byte, error) {
	b := []byte{'['}
	for i, v := range n {
		if i > 0 {
			b = append(b, ',')
		}
		if math.IsNaN(v) {
			b = append(b, "null"...)
		} else {
			b = strconv.AppendFloat(b, v, 'g', 4, 64)
		}
	}
	return append(b, ']'), nil
}

// Port sums up what went through a port in the span, in bit/s.
type Port struct {
	ID     string  `json:"id"`
	RxAvg  float64 `json:"rxAvg"`
	TxAvg  float64 `json:"txAvg"`
	RxPeak float64 `json:"rxPeak"`
	TxPeak float64 `json:"txPeak"`
}

// View is a span of the history of a device. Times are Unix milliseconds; step i begins at From + i*Step.
type View struct {
	From   int64              `json:"from"`
	Step   int64              `json:"step"`
	Count  int                `json:"count"`
	Since  int64              `json:"since,omitempty"` // the history begins here
	Series map[string]*Series `json:"series"`          // of the ports only the one that was picked
	Ports  []Port             `json:"ports"`           // the busiest first
	Port   string             `json:"port,omitempty"`
}

var ErrSpan = errors.New("the time has to end after it begins, and to span 13 months at most")

// View gives the span [from, to). port: whose traffic; "" or one that is not there: the busiest.
func (s *Service) View(id string, from, to time.Time, port string) (*View, error) {
	now := s.now()
	if to.After(now) {
		to = now.Add(time.Second) // the step that begins right now is one of them
	}
	if !from.Before(to) || to.Sub(from) > maxSpan {
		return nil, ErrSpan
	}
	d := s.device(id)
	d.mu.Lock()
	defer d.mu.Unlock()

	var b *book
	for i := range d.books { // the finest that still knows the beginning
		b = d.books[i]
		if now.Sub(from) <= b.keep && to.Sub(from)/b.step <= 4*maxPoints {
			break
		}
	}
	step := int64(b.step / time.Second)
	first, last := from.Unix()/step, (to.Unix()+step-1)/step
	merge := max(1, (last-first+maxPoints/2)/maxPoints)
	first -= first % merge
	count := int((last - first + merge - 1) / merge)
	out := &View{From: first * step * 1000, Step: merge * step * 1000, Count: count, Series: map[string]*Series{}, Ports: []Port{}}

	type sum struct{ avg, weight, peak []float64 }
	sums := map[string]*sum{}
	err := b.each(first, first+int64(count)*merge, func(t int64, n int, v value) {
		x := sums[v.key]
		if x == nil {
			x = &sum{make([]float64, count), make([]float64, count), make([]float64, count)}
			sums[v.key] = x
		}
		i := (t - first) / merge
		if x.weight[i] == 0 || isLow(v.key) && v.peak < x.peak[i] || !isLow(v.key) && v.peak > x.peak[i] {
			x.peak[i] = v.peak
		}
		w := float64(max(1, n))
		x.avg[i] += v.avg * w
		x.weight[i] += w
	})
	if err != nil {
		return nil, err
	}
	byPort := map[string]*Port{}
	for key, x := range sums {
		all, weight, peak := 0.0, 0.0, 0.0
		for i, w := range x.weight {
			if w == 0 {
				x.avg[i], x.peak[i] = math.NaN(), math.NaN()
				continue
			}
			all, weight, peak = all+x.avg[i], weight+w, max(peak, x.peak[i])
			x.avg[i] /= w
		}
		out.Series[key] = &Series{Avg: x.avg, Peak: x.peak}
		kind, name, _ := strings.Cut(key, ":")
		if kind != "rx" && kind != "tx" {
			continue
		}
		p := byPort[name]
		if p == nil {
			p = &Port{ID: name}
			byPort[name] = p
		}
		if kind == "rx" {
			p.RxAvg, p.RxPeak = all/weight, peak
		} else {
			p.TxAvg, p.TxPeak = all/weight, peak
		}
	}
	for _, p := range byPort {
		out.Ports = append(out.Ports, *p)
	}
	slices.SortFunc(out.Ports, func(a, b Port) int {
		if x, y := a.RxAvg+a.TxAvg, b.RxAvg+b.TxAvg; x != y {
			if x > y {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if byPort[port] != nil {
		out.Port = port
	} else if len(out.Ports) > 0 {
		out.Port = out.Ports[0].ID
	}
	for key := range out.Series {
		if kind, name, _ := strings.Cut(key, ":"); (kind == "rx" || kind == "tx") && name != out.Port {
			delete(out.Series, key)
		}
	}
	for _, b := range d.books {
		if t, ok := b.begins(); ok && (out.Since == 0 || t.UnixMilli() < out.Since) {
			out.Since = t.UnixMilli()
		}
	}
	return out, nil
}
