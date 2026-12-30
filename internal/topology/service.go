// Package topology draws the map of the network: which device is connected to which, put together from
// the neighbours every device hears (MNDP, LLDP, CDP, a controller's own knowledge, radio links) and from
// the links somebody drew by hand.
package topology

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/safefile"
)

const (
	readEvery  = 5 * time.Minute
	freshFor   = 3 * readEvery
	keepLost   = 7 * 24 * time.Hour // a neighbour that is not heard any more
	writeEvery = time.Hour          // when only the times changed
	maxHeard   = 1000               // of one device
	maxDrawn   = 5000
	readers    = 8
)

var ErrNotFound = errors.New("no such link")

// Drawn is a link somebody drew.
type Drawn struct {
	ID    string `json:"id"`
	A     string `json:"a"`
	B     string `json:"b"`
	PortA string `json:"portA,omitempty"`
	PortB string `json:"portB,omitempty"`
	Kind  string `json:"kind"`
	Note  string `json:"note,omitempty"`
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// known is what a device told, kept for when it is away and for the next start.
type known struct {
	At       time.Time         `json:"at,omitzero"` // of the last report
	Heard    []Heard           `json:"heard,omitempty"`
	Hostname string            `json:"hostname,omitempty"`
	MACs     []string          `json:"macs,omitempty"`
	Addrs    []string          `json:"addrs,omitempty"`
	Ports    map[string]string `json:"ports,omitempty"`
	Gateway  string            `json:"gateway,omitempty"`
	Feeds    []string          `json:"feeds,omitempty"`   // ports whose PoE somebody lives on
	Uplinks  []string          `json:"uplinks,omitempty"` // ports that lead to the rest of the network

	tried time.Time
	err   string
}

type state struct {
	Devices map[string]*known           `json:"devices"`
	Drawn   []Drawn                     `json:"drawn"`
	Hidden  []Hidden                    `json:"hidden"`
	Layout  map[string]map[string]Point `json:"layout"` // view (a site, "" for all) -> node -> where
}

type Service struct {
	store *inventory.Store
	mon   *monitor.Manager
	path  string

	reading sync.Mutex // one round at a time

	mu    sync.Mutex
	st    state
	saved time.Time
	dirty bool // something is not in the file yet

	treeMu sync.Mutex
	tree   *Tree
	treeAt time.Time
}

func New(dataDir string, store *inventory.Store, mon *monitor.Manager) (*Service, error) {
	s := &Service{store: store, mon: mon, path: filepath.Join(dataDir, "topology.json"), saved: time.Now()}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &s.st); err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
	}
	if s.st.Devices == nil {
		s.st.Devices = map[string]*known{}
	}
	if s.st.Layout == nil {
		s.st.Layout = map[string]map[string]Point{}
	}
	return s, nil
}

// Run asks the devices for their neighbours now and then, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			if s.dirty {
				s.log(s.save())
			}
			s.mu.Unlock()
			return
		case <-t.C:
			s.Read(ctx, readEvery)
		}
	}
}

func (s *Service) log(err error) {
	if err != nil {
		log.Printf("topology: %v", err)
	}
}

// Read asks every device that is there and was not asked for this long.
func (s *Service) Read(ctx context.Context, age time.Duration) {
	s.reading.Lock()
	defer s.reading.Unlock()
	list := s.store.List()
	s.mu.Lock()
	s.note(list)
	var due []string
	for _, d := range list {
		snap := s.mon.Last(d.ID)
		if snap.State == model.StateOnline && slices.Contains(snap.Caps, "neighbors") && time.Since(s.st.Devices[d.ID].tried) >= age {
			due = append(due, d.ID)
		}
	}
	s.mu.Unlock()

	sem := make(chan struct{}, readers)
	var wg sync.WaitGroup
	for _, id := range due {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			list, err := s.ask(ctx, id)
			if ctx.Err() == nil {
				s.take(id, list, err, time.Now().UTC())
			}
		})
	}
	wg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirty || len(due) > 0 && time.Since(s.saved) > writeEvery {
		s.log(s.save())
	}
}

func (s *Service) ask(ctx context.Context, id string) ([]model.Neighbor, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	session, err := s.mon.Session(id)
	if err != nil {
		return nil, err
	}
	n, ok := session.(driver.NeighborLister)
	if !ok {
		return nil, driver.ErrUnsupported
	}
	return n.Neighbors(ctx)
}

func same(a, b model.Neighbor) bool {
	return portName(a.Interface) == portName(b.Interface) && normMAC(a.MAC) == normMAC(b.MAC) &&
		(normMAC(a.MAC) != "" || a.Identity == b.Identity && a.Address == b.Address)
}

// take puts a report in the place of the one before. Neighbours it misses are kept a while: a device that
// died is not heard any more, and where it was is just what one wants to know then.
func (s *Service) take(id string, list []model.Neighbor, err error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.st.Devices[id]
	if k == nil { // removed meanwhile
		return
	}
	k.tried, k.err = now, ""
	if err != nil {
		k.err = err.Error()
		return
	}
	if now.Equal(k.At) { // the clock of Windows moves in steps; the times tell the reports apart
		now = now.Add(1)
	}
	list = list[:min(len(list), maxHeard)]
	next := make([]Heard, 0, len(list))
	news := 0
	for _, n := range list {
		n.Description, n.UptimeSec = "", nil // not for the map
		next = append(next, Heard{n, now})
		if !slices.ContainsFunc(k.Heard, func(h Heard) bool { return h.Seen.Equal(k.At) && same(h.Neighbor, n) }) {
			news++
		}
	}
	for _, h := range k.Heard {
		if slices.ContainsFunc(list, func(n model.Neighbor) bool { return same(h.Neighbor, n) }) {
			continue
		}
		if h.Seen.Equal(k.At) {
			news++
		}
		if now.Sub(h.Seen) < keepLost && len(next) < maxHeard {
			next = append(next, h)
		}
	}
	s.dirty = s.dirty || news > 0 || k.At.IsZero()
	k.At, k.Heard = now, next
}

// note remembers by what the devices can be told, and forgets those that are gone. Called with the lock.
func (s *Service) note(list []inventory.Device) {
	here := map[string]bool{}
	for _, d := range list {
		here[d.ID] = true
		k := s.st.Devices[d.ID]
		if k == nil {
			k = &known{}
			s.st.Devices[d.ID] = k
		}
		snap := s.mon.Last(d.ID)
		if snap.State != model.StateOnline || snap.Facts == nil {
			continue
		}
		var macs, addrs []string
		ports := map[string]string{}
		put := func(l *[]string, v string) {
			if v != "" && !slices.Contains(*l, v) {
				*l = append(*l, v)
			}
		}
		put(&macs, normMAC(snap.Facts.MAC))
		for _, i := range snap.Interfaces {
			put(&macs, normMAC(i.MAC))
			for _, a := range i.Addrs {
				a, _, _ = strings.Cut(a, "/")
				if ip := net.ParseIP(a); ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
					put(&addrs, a)
				}
			}
			ports[i.ID] = i.Type
			if ports[i.Name] == "" && i.Name != "" {
				ports[i.Name] = i.Type
			}
		}
		slices.Sort(macs)
		slices.Sort(addrs)
		if !slices.Equal(macs, k.MACs) || !slices.Equal(addrs, k.Addrs) || k.Hostname != snap.Facts.Hostname {
			s.dirty = true
		}
		k.MACs, k.Addrs, k.Hostname = macs, addrs, snap.Facts.Hostname
		if len(ports) > 0 {
			k.Ports = ports
		}
		feeds, uplinks := powered(snap.Interfaces)
		if k.Gateway != snap.Facts.Gateway || !slices.Equal(k.Feeds, feeds) || !slices.Equal(k.Uplinks, uplinks) {
			s.dirty = true
		}
		k.Gateway, k.Feeds, k.Uplinks = snap.Facts.Gateway, feeds, uplinks
	}
	for id := range s.st.Devices {
		if !here[id] {
			delete(s.st.Devices, id)
			s.dirty = true
		}
	}
	s.st.Drawn = slices.DeleteFunc(s.st.Drawn, func(d Drawn) bool { return !here[d.A] || !here[d.B] })
}

func (s *Service) save() error {
	b, err := json.Marshal(s.st)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := safefile.Rename(tmp, s.path); err != nil {
		return err
	}
	s.saved, s.dirty = time.Now(), false
	return nil
}

func hostAddr(h string) string {
	if _, rest, ok := strings.Cut(h, "://"); ok {
		h = rest
	}
	if a, _, err := net.SplitHostPort(h); err == nil {
		h = a
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil && !ip.IsLoopback() {
		return ip.String()
	}
	return ""
}

// Map is the graph now. A controller is not on it: it is a program, and the box it may run in is there
// as a device of its own.
func (s *Service) Map() Graph {
	g, _ := s.build()
	return g
}

// End is what a port leads to: a device of the list, or without an id several of them behind one switch.
type End struct{ ID, Name string }

// Ends says for the ports of each device what is known to be there. A link nobody hears now counts too:
// it is asked for when a port went down.
func (s *Service) Ends() map[string]map[string]End {
	g, _ := s.build()
	nodes := map[string]Node{}
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	out := map[string]map[string]End{}
	put := func(from, port, to string) {
		a, b := nodes[from], nodes[to]
		if port == "" || a.Kind != "device" || b.Kind == "neighbor" {
			return
		}
		e := End{Name: "other devices"}
		if b.Kind == "device" {
			e = End{b.ID, b.Name}
		}
		if out[from] == nil {
			out[from] = map[string]End{}
		}
		if out[from][port].ID == "" {
			out[from][port] = e
		}
	}
	for _, l := range g.Links {
		if !l.Guess {
			put(l.A, l.PortA, l.B)
			put(l.B, l.PortB, l.A)
		}
	}
	return out
}

func (s *Service) build() (Graph, []Host) {
	hosts, hidden, drawn := s.hosts()
	return Build(hosts, hidden, drawn, time.Now()), hosts
}

// hosts are the devices as the map needs them, with what was taken off it and what was drawn.
func (s *Service) hosts() ([]Host, map[string]bool, []Drawn) {
	list := s.store.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(list)
	now := time.Now()
	var hosts []Host
	for _, d := range list {
		if drv, ok := driver.Get(d.Driver); ok && drv.Info().Controller && d.Parent == "" {
			continue
		}
		k := s.st.Devices[d.ID]
		h := Host{ID: d.ID, Name: d.Name, Hostname: k.Hostname, Site: d.Site, Child: d.Parent != "", MACs: k.MACs, Addrs: slices.Clone(k.Addrs), Ports: k.Ports, Gateway: k.Gateway, Feeds: k.Feeds, Uplinks: k.Uplinks,
			At: k.At, Heard: slices.Clone(k.Heard), Fresh: s.mon.Last(d.ID).State == model.StateOnline && k.err == "" && now.Sub(k.At) < freshFor}
		if a := hostAddr(d.Host); a != "" && !slices.Contains(h.Addrs, a) {
			h.Addrs = append(h.Addrs, a)
		}
		hosts = append(hosts, h)
	}
	hidden := map[string]bool{}
	for _, h := range s.st.Hidden {
		hidden[h.Key] = true
	}
	return hosts, hidden, slices.Clone(s.st.Drawn)
}

// Failed: devices that are there but did not tell their neighbours, and why.
func (s *Service) Failed() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for id, k := range s.st.Devices {
		if k.err != "" && s.mon.Last(id).State == model.StateOnline {
			out[id] = k.err
		}
	}
	return out
}

// Hidden is what somebody took off the map: the id of a node, or the pair "a|b" of a link.
type Hidden struct {
	Key  string `json:"key"`
	Name string `json:"name"` // as it was called on the map
}

func (s *Service) Hidden() []Hidden {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Hidden{}, s.st.Hidden...)
}

func (s *Service) Layout(view string) map[string]Point {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Point{}
	for k, p := range s.st.Layout[view] {
		out[k] = p
	}
	return out
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	return string(r[:min(len(r), n)])
}

// Draw adds a link.
func (s *Service) Draw(d Drawn) (Drawn, error) {
	d.PortA, d.PortB, d.Note = clip(d.PortA, 64), clip(d.PortB, 64), clip(d.Note, 200)
	d.Kind = cmp.Or(d.Kind, "wire")
	if !slices.Contains([]string{"wire", "wireless", "tunnel"}, d.Kind) {
		return d, errors.New("no such kind of link")
	}
	if d.A == d.B {
		return d, errors.New("choose two different devices")
	}
	for _, id := range []string{d.A, d.B} {
		x, err := s.store.Get(id)
		if err != nil {
			return d, errors.New("choose two devices")
		}
		if drv, ok := driver.Get(x.Driver); ok && drv.Info().Controller && x.Parent == "" {
			return d, fmt.Errorf("%s is a controller, and controllers are not on the map", x.Name)
		}
	}
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return d, err
	}
	d.ID = hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.st.Drawn) >= maxDrawn {
		return d, errors.New("too many links")
	}
	if slices.ContainsFunc(s.st.Drawn, func(o Drawn) bool {
		return PairKey(o.A, o.B) == PairKey(d.A, d.B) && (o.A == d.A && o.PortA == d.PortA && o.PortB == d.PortB || o.A == d.B && o.PortA == d.PortB && o.PortB == d.PortA)
	}) {
		return d, errors.New("this link is drawn already")
	}
	s.st.Drawn = append(s.st.Drawn, d)
	return d, s.save()
}

func (s *Service) Drawn(id string) (Drawn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.st.Drawn, func(d Drawn) bool { return d.ID == id })
	if i < 0 {
		return Drawn{}, false
	}
	return s.st.Drawn[i], true
}

func (s *Service) Erase(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.st.Drawn)
	if s.st.Drawn = slices.DeleteFunc(s.st.Drawn, func(d Drawn) bool { return d.ID == id }); len(s.st.Drawn) == n {
		return ErrNotFound
	}
	return s.save()
}

// Hide takes a neighbour or a link off the map, or brings it back.
func (s *Service) Hide(key, name string, hide bool) error {
	if key == "" || len(key) > 300 {
		return errors.New("nothing to hide")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Hidden = slices.DeleteFunc(s.st.Hidden, func(h Hidden) bool { return h.Key == key })
	if hide {
		if len(s.st.Hidden) >= maxDrawn {
			return errors.New("too much is hidden")
		}
		s.st.Hidden = append(s.st.Hidden, Hidden{key, name})
	}
	return s.save()
}

// Arrange keeps where somebody put the nodes of a view; without any, the view is laid out by itself again.
func (s *Service) Arrange(view string, at map[string]Point) error {
	for k, p := range at {
		if k == "" || len(k) > 300 || math.Abs(p.X) > 1e6 || math.Abs(p.Y) > 1e6 {
			return errors.New("bad place")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(at) == 0 {
		delete(s.st.Layout, view)
		return s.save()
	}
	l := s.st.Layout[view]
	if l == nil {
		l = map[string]Point{}
		s.st.Layout[view] = l
	}
	if len(l)+len(at) > maxDrawn {
		return errors.New("too many places")
	}
	for k, p := range at {
		l[k] = p
	}
	return s.save()
}
