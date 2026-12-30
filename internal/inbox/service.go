// Package inbox keeps the devices that were found on the network and are not in the list yet, until somebody
// adds them or says that they are not wanted. They come from searches (now, or by a schedule) and from the
// neighbours the devices of the list hear anyway.
package inbox

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/discovery"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/topology"
)

const (
	listenEvery = time.Minute         // the neighbours of the map
	lost        = 30 * 24 * time.Hour // not seen for so long: forgotten
	lostIgnored = 365 * 24 * time.Hour
	maxItems    = 2000
	maxNets     = 32
	writeEvery  = time.Hour // when only the times changed
)

var (
	ErrBusy     = errors.New("a search is already running")
	ErrNotFound = errors.New("no such device among those that were found")
)

// Map is what the map of the network knows. *topology.Service.
type Map interface {
	Strangers() (list []topology.Stranger, told []string)
	Known([]model.Neighbor) []string
}

type Alerts interface {
	Found(name, host, text string)
}

type Deps struct {
	Store  *inventory.Store
	Map    Map
	Alerts Alerts
	Wait   time.Duration // for answers; 0: as long as it usually takes
}

type Settings struct {
	Every    int      `json:"every"` // hours between searches; 0: only when asked
	Networks []string `json:"networks"`
	SNMP     bool     `json:"snmp"` // asks every address of the local networks
}

// Ear is a device of the list that hears a found one.
type Ear struct {
	Device string `json:"device"`
	Port   string `json:"port,omitempty"`
}

type Item struct {
	ID string `json:"id"`
	Thing
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Heard   *Ear      `json:"heard,omitempty"` // it was a neighbour, not an answer to a search
	Ignored bool      `json:"ignored,omitempty"`
	By      string    `json:"by,omitempty"` // who ignored it
}

type state struct {
	Settings
	Items  []*Item         `json:"items"`
	Last   time.Time       `json:"last,omitzero"` // search
	Failed []string        `json:"failed,omitempty"`
	Known  int             `json:"known,omitempty"` // of those that answered last time, in the list already
	Based  bool            `json:"based,omitempty"` // a search by the schedule was made with these settings: what comes now is new
	Due    bool            `json:"due,omitempty"`   // the schedule was switched on or asks elsewhere: not only after a whole interval
	Told   map[string]bool `json:"told,omitempty"`  // the same for the neighbours of a device
}

type Service struct {
	Deps
	path string
	now  func() time.Time
	look func(context.Context, discovery.Options, bool) ([]Thing, []string)

	mu     sync.Mutex
	st     state
	busy   bool
	saved  time.Time
	dirty  bool
	soon   chan struct{}
	listen time.Time
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, path: filepath.Join(dataDir, "inbox.json"), now: time.Now, look: look, soon: make(chan struct{}, 1), saved: time.Now()}
	s.st.SNMP = true
	s.Wait = cmp.Or(d.Wait, 4*time.Second)
	b, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(b, &s.st)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if s.st.Told == nil {
		s.st.Told = map[string]bool{}
	}
	return s, nil
}

// save is called with the lock.
func (s *Service) save() error {
	b, err := json.Marshal(s.st)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := safefile.Rename(s.path+".tmp", s.path); err != nil {
		return err
	}
	s.saved, s.dirty = time.Now(), false
	return nil
}

func (s *Service) log(err error) {
	if err != nil {
		log.Printf("found devices: %v", err)
	}
}

// Run makes the searches, one at a time as two would share a port: by the schedule and when asked.
// It also listens to the map, until ctx ends.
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
		case <-s.soon:
			s.search(ctx, false)
		case <-t.C:
			s.tick(ctx)
		}
	}
}

func (s *Service) tick(ctx context.Context) {
	s.mu.Lock()
	now := s.now()
	due := s.st.Every > 0 && (s.st.Due || now.Before(s.st.Last) || now.Sub(s.st.Last) >= time.Duration(s.st.Every)*time.Hour)
	hear := now.Before(s.listen) || now.Sub(s.listen) >= listenEvery
	s.mu.Unlock()
	if hear {
		s.hear()
	}
	if due {
		s.search(ctx, true)
	}
}

// Search begins one now. Somebody is looking: what it finds is on the page, and nobody is alerted.
func (s *Service) Search() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return ErrBusy
	}
	s.busy = true
	select {
	case s.soon <- struct{}{}:
	default:
	}
	return nil
}

func (s *Service) search(ctx context.Context, planned bool) {
	s.mu.Lock()
	s.busy = true
	set := s.st.Settings
	s.mu.Unlock()

	targets, err := discovery.Addresses(set.Networks)
	things, failed := s.look(ctx, discovery.Options{Wait: s.Wait, Targets: targets}, set.SNMP)
	if err != nil {
		failed = append(failed, err.Error())
	}
	known := s.known(things)

	s.mu.Lock()
	s.busy = false
	if ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	now := s.now().UTC()
	s.st.Last, s.st.Failed, s.st.Known = now, failed, 0
	var news []Item
	for i, t := range things {
		if known[i] != "" {
			s.st.Known++
		}
		if it, first := s.take(t, now); it != nil {
			it.Heard = nil
			if first && known[i] == "" {
				news = append(news, *it)
			}
		}
	}
	tell := planned && s.st.Based
	if planned && slices.Equal(set.Networks, s.st.Networks) && set.SNMP == s.st.SNMP { // not changed meanwhile
		s.st.Due, s.st.Based = false, s.st.Based || len(failed) == 0
	}
	s.tidy(now)
	s.log(s.save())
	s.mu.Unlock()
	if tell {
		s.tell(news)
	}
}

// hear takes the neighbours that are not in the list. No device is asked for it.
func (s *Service) hear() {
	if s.Map == nil {
		return
	}
	list, told := s.Map.Strangers()
	var things []Thing
	var by [][]topology.Ear
	var seen []time.Time
	for _, x := range list {
		if t, ok := thingOf(x); ok {
			at := s.now()
			if x.Seen != nil {
				at = *x.Seen
			}
			things, by, seen = append(things, t), append(by, x.By), append(seen, at.UTC())
		}
	}
	known := s.known(things)
	s.mu.Lock()
	s.listen = s.now()
	var news []Item
	now := false // to write it: what is forgotten in a crash would be news once more, or never
	for i, t := range things {
		it, first := s.take(t, seen[i])
		if it == nil || !first {
			continue
		}
		now = true
		if len(by[i]) > 0 {
			it.Heard = &Ear{by[i][0].Device, by[i][0].Port}
		}
		// New is what comes to a device whose neighbours are known already.
		if known[i] == "" && slices.ContainsFunc(by[i], func(e topology.Ear) bool { return s.st.Told[e.Device] }) {
			news = append(news, *it)
		}
	}
	for _, id := range told {
		if !s.st.Told[id] {
			s.st.Told[id], s.dirty, now = true, true, true
		}
	}
	for id := range s.st.Told {
		if _, err := s.Store.Get(id); err != nil {
			delete(s.st.Told, id)
			s.dirty = true
		}
	}
	s.tidy(s.now().UTC())
	if s.dirty && (now || time.Since(s.saved) > writeEvery || s.saved.After(time.Now())) {
		s.log(s.save())
	}
	s.mu.Unlock()
	s.tell(news)
}

// thingOf leaves out phones (most have a bridge for the computer behind them) and computers, and those without an address: there is nothing to add them by.
func thingOf(x topology.Stranger) (Thing, bool) {
	caps := strings.ToLower(x.Caps)
	has := func(l ...string) bool {
		return slices.ContainsFunc(l, func(c string) bool { return strings.Contains(caps, c) })
	}
	if x.Address == "" || has("phone") || has("station") && !has("bridge", "router", "wlan", "repeater") {
		return Thing{}, false
	}
	t := Thing{Name: x.Name, Vendor: x.Platform, Model: x.Board, Version: version(x.Version), MAC: strings.ToUpper(x.MAC), Address: x.Address}
	if t.Name == t.Address || strings.EqualFold(t.Name, t.MAC) {
		t.Name = ""
	}
	about := strings.ToLower(x.Platform + " " + x.Board)
	switch {
	case strings.Contains(about, "mikrotik"):
		t.Vendor, t.Driver = "MikroTik", "routeros"
	case strings.Contains(about, "teltonika"):
		t.Vendor, t.Driver = "Teltonika", "rutos"
	case strings.Contains(about, "ubiquiti"), strings.Contains(about, "unifi"), strings.Contains(about, "ubnt"):
		t.Vendor = "Ubiquiti"
	default:
		t.Driver = "snmp"
	}
	return t, true
}

// take finds the item of a thing or makes one. Called with the lock.
func (s *Service) take(t Thing, now time.Time) (it *Item, first bool) {
	i := slices.IndexFunc(s.st.Items, func(o *Item) bool { return o.sure(t) })
	if i < 0 {
		i = slices.IndexFunc(s.st.Items, func(o *Item) bool { return o.maybe(t) })
	}
	if i >= 0 {
		it = s.st.Items[i]
	} else {
		if len(s.st.Items) >= maxItems {
			return nil, false
		}
		if t.Address != "" { // what was there before has gone, and it had nothing to be known by elsewhere
			s.st.Items = slices.DeleteFunc(s.st.Items, func(o *Item) bool {
				return o.Address == t.Address && o.Port == t.Port && o.MAC == "" && !o.Ignored && o.Last.Before(now)
			})
		}
		it, first = &Item{ID: newID(), First: now}, true
		s.st.Items = append(s.st.Items, it)
	}
	it.learn(t)
	if now.After(it.Last) {
		it.Last = now
	}
	s.dirty = true
	return it, first
}

// sure: by what no other device has.
func (it *Item) sure(t Thing) bool {
	return it.Port == t.Port && (t.MAC != "" && it.MAC == t.MAC || t.Software != "" && it.Software == t.Software)
}

// maybe: at the same address, and nothing speaks against it. Another name is another device that got the
// address later; another MAC too, unless the name is the same: then it is another port.
func (it *Item) maybe(t Thing) bool {
	if t.Address == "" || it.Address != t.Address || it.Port != t.Port {
		return false
	}
	a, _, _ := strings.Cut(strings.ToLower(it.Name), ".") // some tell the domain too
	b, _, _ := strings.Cut(strings.ToLower(t.Name), ".")
	if a != "" && b != "" {
		return a == b
	}
	return it.MAC == "" || t.MAC == "" || it.MAC == t.MAC
}

func (it *Item) learn(t Thing) {
	for _, f := range []struct {
		to   *string
		from string
	}{{&it.Name, t.Name}, {&it.Model, t.Model}, {&it.Version, t.Version}, {&it.Address, t.Address}, {&it.Software, t.Software}, {&it.SSID, t.SSID}} {
		*f.to = cmp.Or(f.from, *f.to)
	}
	it.MAC = cmp.Or(it.MAC, t.MAC)
	// Its own protocol knows better what it is than SNMP or a neighbour does.
	if it.Vendor == "" || t.Driver != "snmp" {
		it.Vendor = cmp.Or(t.Vendor, it.Vendor)
	}
	it.Family = cmp.Or(t.Family, it.Family)
	if t.Driver != "snmp" && t.Driver != "" || it.Driver == "" && it.Family == "" {
		it.Driver = t.Driver
	}
	it.Port, it.Factory, it.Uptime = t.Port, t.Factory, t.Uptime
}

func (s *Service) tidy(now time.Time) {
	n := len(s.st.Items)
	s.st.Items = slices.DeleteFunc(s.st.Items, func(it *Item) bool {
		return now.Sub(it.Last) > lost && (!it.Ignored || now.Sub(it.Last) > lostIgnored)
	})
	s.dirty = s.dirty || len(s.st.Items) != n
}

func (s *Service) tell(news []Item) {
	if s.Alerts == nil {
		return
	}
	for _, it := range news {
		what := strings.TrimSpace(it.Vendor + " " + it.Model)
		at := it.Address
		if it.Port != 0 {
			at = net.JoinHostPort(at, strconv.Itoa(it.Port))
		}
		s.Alerts.Found(cmp.Or(it.Name, at), at, "Found on the network: "+cmp.Or(what, "a device")+" at "+at)
	}
}

// Overview is what the page shows.
type Overview struct {
	Settings
	Items  []Item    `json:"items"` // not in the list; the newest first
	Busy   bool      `json:"busy"`
	Last   time.Time `json:"last,omitzero"`
	Next   time.Time `json:"next,omitzero"`
	Failed []string  `json:"failed"`
	Known  int       `json:"known"` // answered too, but are in the list
}

func (s *Service) Overview() Overview {
	s.mu.Lock()
	o := Overview{Settings: s.st.Settings, Items: []Item{}, Busy: s.busy, Last: s.st.Last, Failed: append([]string{}, s.st.Failed...), Known: s.st.Known}
	o.Networks = append([]string{}, s.st.Networks...)
	if o.Every > 0 {
		o.Next = s.st.Last.Add(time.Duration(o.Every) * time.Hour)
		if s.st.Due {
			o.Next = s.now()
		}
	}
	for _, it := range s.st.Items {
		o.Items = append(o.Items, *it)
	}
	s.mu.Unlock()
	things := make([]Thing, len(o.Items))
	for i, it := range o.Items {
		things[i] = it.Thing
	}
	known, kept := s.known(things), o.Items[:0]
	for i, it := range o.Items {
		if known[i] == "" {
			kept = append(kept, it)
		}
	}
	o.Items = kept
	slices.SortStableFunc(o.Items, func(a, b Item) int {
		return cmp.Or(b.First.Compare(a.First), alerts.Natural(a.Name, b.Name))
	})
	return o
}

// Waiting counts those somebody has to decide about.
func (s *Service) Waiting() (n int) {
	for _, it := range s.Overview().Items {
		if !it.Ignored {
			n++
		}
	}
	return n
}

func (s *Service) Set(in Settings) error {
	if in.Every < 0 || in.Every > 168 {
		return errors.New("a search can run every 1 to 168 hours")
	}
	var nets []string
	for _, n := range in.Networks {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(nets, n) {
			nets = append(nets, n)
		}
	}
	if len(nets) > maxNets {
		return fmt.Errorf("at most %d networks", maxNets)
	}
	if _, err := discovery.Addresses(nets); err != nil {
		return err
	}
	in.Networks = nets
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.st
	if !slices.Equal(nets, s.st.Networks) || in.SNMP != s.st.SNMP || s.st.Every == 0 {
		s.st.Based, s.st.Due = false, true // more will answer now, and that is no news
	}
	s.st.Settings = in
	if err := s.save(); err != nil {
		s.st = old
		return err
	}
	return nil
}

// Ignore puts items aside, or takes them back.
func (s *Service) Ignore(ids []string, on bool, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []*Item
	for _, id := range ids {
		i := slices.IndexFunc(s.st.Items, func(it *Item) bool { return it.ID == id })
		if i < 0 {
			return ErrNotFound
		}
		list = append(list, s.st.Items[i])
	}
	for _, it := range list {
		it.Ignored, it.By = on, ""
		if on {
			it.By = by
		}
	}
	return s.save()
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}
