// Package exposure looks after the services that are open on the devices: Telnet, web pages, SNMP and the
// like, and who can reach them. It reads the settings of the devices; nothing is scanned.
package exposure

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
)

const (
	readEvery  = time.Hour
	writeEvery = 6 * time.Hour // when only the times changed
	tick       = 20 * time.Second
	readers    = 8
)

var ErrNotFound = errors.New("no such service")

type Deps struct {
	Store   *inventory.Store
	Monitor interface {
		Last(id string) model.Snapshot
		Session(id string) (driver.Session, error)
	}
	Alerts interface {
		Trouble(deviceID, kind, text string, since time.Time)
		Renew(deviceID, kind string)
	}
}

// Accepted: somebody says that a service may be open as far as it was then, on one device or on all.
// It counts again once more people can reach it.
type Accepted struct {
	Service string    `json:"service"`
	Device  string    `json:"device,omitempty"`
	Reach   string    `json:"reach"`
	Note    string    `json:"note,omitempty"`
	By      string    `json:"by,omitempty"`
	At      time.Time `json:"at"`
}

// known is what a device told, kept for when it is away.
type known struct {
	At     time.Time    `json:"at,omitzero"`
	Access model.Access `json:"access"`
	Since  time.Time    `json:"since,omitzero"` // of the alert
	Warned []string     `json:"warned,omitempty"`

	tried time.Time
	err   string
	asked bool // by hand
}

type state struct {
	Devices  map[string]*known `json:"devices"`
	Accepted []Accepted        `json:"accepted"`
}

type Service struct {
	Deps
	path string
	now  func() time.Time
	wake chan struct{}

	mu    sync.Mutex
	st    state
	saved time.Time
	dirty bool
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, path: filepath.Join(dataDir, "exposure.json"), now: time.Now, wake: make(chan struct{}, 1), saved: time.Now()}
	b, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(b, &s.st)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", s.path, err) // people's decisions: not to be written over
	}
	if s.st.Devices == nil {
		s.st.Devices = map[string]*known{}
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
		log.Printf("open services: %v", err)
	}
}

// Finding is a service of a device, judged.
type Finding struct {
	model.Service
	Level string    `json:"level"`
	Why   string    `json:"why"`
	Fix   string    `json:"fix,omitempty"`
	Aside *Accepted `json:"aside,omitempty"` // somebody says it may be so
}

type Row struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at,omitzero"` // when it told
	Busy     bool      `json:"busy,omitempty"`
	Error    string    `json:"error,omitempty"`  // of the last time it was asked
	Reason   string    `json:"reason,omitempty"` // why there is nothing
	Public   []string  `json:"public,omitempty"`
	Looked   []string  `json:"looked,omitempty"` // see model.Access
	Services []Finding `json:"services"`         // the worst first
}

type Overview struct {
	Devices []Row `json:"devices"`
}

// Overview is about the devices that may be seen.
func (s *Service) Overview(sees func(inventory.Device) bool) Overview {
	list := s.Store.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Overview{Devices: []Row{}}
	for _, d := range list {
		if !sees(d) {
			continue
		}
		r, k := Row{ID: d.ID, Services: []Finding{}}, s.st.Devices[d.ID]
		if k != nil {
			r.At, r.Busy, r.Error = k.At, k.asked, k.err
		}
		snap := s.Monitor.Last(d.ID)
		switch {
		case len(snap.Caps) > 0 && !can(snap):
			r = Row{ID: d.ID, Services: r.Services, Reason: "This kind of device does not tell which services are open"}
		case k == nil || k.At.IsZero():
			if r.Error == "" {
				r.Reason = "It has not been asked yet"
			}
		default:
			r.Public, r.Looked, r.Services = k.Access.Public, k.Access.Looked, s.judged(d.ID, k.Access)
		}
		out.Devices = append(out.Devices, r)
	}
	return out
}

func can(snap model.Snapshot) bool { return slices.Contains(snap.Caps, "access") }

// judged is called with the lock.
func (s *Service) judged(id string, a model.Access) []Finding {
	out := make([]Finding, 0, len(a.Services))
	for _, v := range a.Services {
		f := Finding{Service: v}
		f.Level, f.Why, f.Fix = judge(v)
		if i := slices.IndexFunc(s.st.Accepted, func(x Accepted) bool {
			return x.Service == v.ID && (x.Device == "" || x.Device == id) && rank(v.Reach) <= rank(x.Reach)
		}); i >= 0 && f.Level != Fine {
			x := s.st.Accepted[i]
			f.Aside = &x
		}
		out = append(out, f)
	}
	place := func(f Finding) int {
		if f.Aside != nil {
			return 2
		}
		return map[string]int{Danger: 0, Warning: 1, Fine: 3}[f.Level]
	}
	slices.SortStableFunc(out, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(place(a), place(b)), cmp.Compare(rank(b.Reach), rank(a.Reach)))
	})
	return out
}

// Accept says that a service may be open that far; on: false takes that back.
func (s *Service) Accept(a Accepted, on bool) error {
	a.Note = strings.TrimSpace(a.Note)
	if utf8.RuneCountInString(a.Note) > 500 {
		return errors.New("the note is too long")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.st.Accepted
	list := slices.DeleteFunc(slices.Clone(old), func(x Accepted) bool { return x.Service == a.Service && x.Device == a.Device })
	if on {
		if rank(a.Reach) < 0 {
			return errors.New("it has to be said from where it may be reached")
		}
		if !s.runs(a.Service, a.Device) {
			return ErrNotFound
		}
		a.At = s.now().UTC()
		list = append(list, a)
	} else if len(list) == len(old) {
		return ErrNotFound
	}
	s.st.Accepted = list
	if err := s.save(); err != nil {
		s.st.Accepted = old
		return err
	}
	s.poke()
	return nil
}

func (s *Service) runs(service, device string) bool {
	for id, k := range s.st.Devices {
		if (device == "" || device == id) && slices.ContainsFunc(k.Access.Services, func(v model.Service) bool { return v.ID == service }) {
			return true
		}
	}
	return false
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Check asks these devices now, or all; it says how many of them can be asked.
func (s *Service) Check(ids []string) int {
	list, n := s.Store.List(), 0
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(list)
	for _, d := range list {
		if snap := s.Monitor.Last(d.ID); (len(ids) == 0 || slices.Contains(ids, d.ID)) && snap.State == model.StateOnline && can(snap) {
			s.st.Devices[d.ID].asked = true
			n++
		}
	}
	s.poke()
	return n
}

// Run asks the devices now and then, and warns, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		s.warn() // what is known already comes first
		select {
		case <-ctx.Done():
			s.mu.Lock()
			if s.dirty {
				s.log(s.save())
			}
			s.mu.Unlock()
			return
		case <-t.C:
		case <-s.wake:
		}
		s.read(ctx)
	}
}

// note makes room for new devices and forgets those that are gone. Called with the lock.
func (s *Service) note(list []inventory.Device) {
	here := map[string]bool{}
	for _, d := range list {
		here[d.ID] = true
		if s.st.Devices[d.ID] == nil {
			s.st.Devices[d.ID] = &known{}
		}
	}
	for id := range s.st.Devices {
		if !here[id] {
			delete(s.st.Devices, id)
			s.dirty = true
		}
	}
	n := len(s.st.Accepted)
	s.st.Accepted = slices.DeleteFunc(slices.Clone(s.st.Accepted), func(a Accepted) bool { return a.Device != "" && !here[a.Device] })
	s.dirty = s.dirty || len(s.st.Accepted) != n
}

func (s *Service) read(ctx context.Context) {
	list := s.Store.List()
	var due []string
	s.mu.Lock()
	s.note(list)
	for _, d := range list {
		snap, k := s.Monitor.Last(d.ID), s.st.Devices[d.ID]
		if len(snap.Caps) > 0 && !can(snap) && !k.At.IsZero() { // it is something else now
			k.At, k.Access, s.dirty = time.Time{}, model.Access{}, true
		}
		if snap.State != model.StateOnline || !can(snap) {
			k.asked = false
		} else if k.asked || s.now().Sub(k.tried) >= readEvery {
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
			a, err := s.ask(ctx, id)
			if ctx.Err() == nil {
				s.take(id, a, err)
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

func (s *Service) ask(ctx context.Context, id string) (model.Access, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	session, err := s.Monitor.Session(id)
	if err != nil {
		return model.Access{}, err
	}
	r, ok := session.(driver.AccessReader)
	if !ok {
		return model.Access{}, driver.ErrUnsupported
	}
	return r.Access(ctx)
}

func (s *Service) take(id string, a model.Access, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.st.Devices[id]
	if k == nil { // removed meanwhile
		return
	}
	k.tried, k.err, k.asked = s.now(), "", false
	if err != nil { // what it told before stays
		k.err = driver.Describe(err)
		return
	}
	s.dirty = s.dirty || k.At.IsZero() || !reflect.DeepEqual(k.Access, a)
	k.At, k.Access = s.now().UTC(), a
}

// warn makes a trouble of what is dangerous and not accepted.
func (s *Service) warn() {
	type say struct {
		device, text string
		since        time.Time
		again        bool
	}
	var out []say
	list := s.Store.List()
	s.mu.Lock()
	for _, d := range list {
		k := s.st.Devices[d.ID]
		if k == nil || k.At.IsZero() && len(k.Warned) == 0 {
			continue
		}
		var ids, names []string
		for _, f := range s.judged(d.ID, k.Access) {
			if f.Level == Danger && f.Aside == nil {
				ids, names = append(ids, f.ID), append(names, f.Name)
			}
		}
		slices.Sort(ids)
		x := say{device: d.ID}
		if len(ids) > 0 {
			if len(k.Warned) == 0 {
				k.Since = s.now().UTC()
			}
			x.text, x.since = "Anybody on the internet can reach "+and(names), k.Since
			x.again = len(k.Warned) > 0 && slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(k.Warned, id) })
		}
		if !slices.Equal(ids, k.Warned) {
			k.Warned, s.dirty = ids, true
		}
		out = append(out, x)
	}
	if s.dirty {
		s.log(s.save())
	}
	s.mu.Unlock()
	for _, x := range out {
		s.Alerts.Trouble(x.device, alerts.KindExposed, x.text, x.since)
		if x.again {
			s.Alerts.Renew(x.device, alerts.KindExposed)
		}
	}
}

// and: "Telnet, FTP and SNMP".
func and(names []string) string {
	n := len(names)
	if n < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
}
