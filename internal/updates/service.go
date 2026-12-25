// Package updates knows which devices run old firmware, and at what hours they may be worked on. It
// changes nothing on the devices itself: updates are jobs (package bulk), which ask here for the windows.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
)

const (
	atOnce      = 4
	checkLimit  = time.Minute
	retryFailed = 3 * time.Hour
	// A device that restarts just now is no failure: it is asked again soon, so many times.
	retryAway = 2 * time.Minute
	triesAway = 3
)

var ErrNotFound = errors.New("no such maintenance window")

type Deps struct {
	Store   *inventory.Store
	Monitor interface {
		Session(id string) (driver.Session, error)
		Last(id string) model.Snapshot
	}
}

// States of a device.
const (
	Unchecked = "unchecked"
	Checking  = "checking"
	Current   = "current"
	Available = "available"
	Failed    = "failed"
	Elsewhere = "elsewhere" // it is updated in another place; Note says where
)

// Row is what is known about the firmware of a device.
type Row struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Installed string    `json:"installed,omitempty"`
	Latest    string    `json:"latest,omitempty"`
	Channel   string    `json:"channel,omitempty"`
	Note      string    `json:"note,omitempty"`
	Error     string    `json:"error,omitempty"`
	Checked   time.Time `json:"checked,omitzero"`
	Since     time.Time `json:"since,omitzero"` // since when this version is offered
}

type found struct {
	Row
	Seen string `json:"seen,omitempty"` // the version the monitor saw then: another one now asks for a new look
}

type state struct {
	Every   int               `json:"every"` // hours between the checks; 0: only when asked for
	Found   map[string]*found `json:"found"`
	Windows []Window          `json:"windows"`
}

type away struct {
	tries int
	until time.Time // not asked again before
}

type Service struct {
	Deps
	path string
	now  func() time.Time

	mu      sync.Mutex
	st      state
	queue   []string
	running map[string]bool
	away    map[string]away // did not answer the last check
	wg      sync.WaitGroup
	wake    chan struct{}
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, path: filepath.Join(dataDir, "updates.json"), now: time.Now, st: state{Every: 24},
		running: map[string]bool{}, away: map[string]away{}, wake: make(chan struct{}, 1)}
	b, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(b, &s.st)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", s.path, err) // it holds the windows: not to be written over
	}
	if s.st.Found == nil {
		s.st.Found = map[string]*found{}
	}
	return s, nil
}

func (s *Service) write(st state) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".tmp", b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(s.path+".tmp", s.path)
}

// keep makes a change once it is in the file. Called with the lock.
func (s *Service) keep(change func(*state)) error {
	next := s.st
	change(&next)
	if err := s.write(next); err != nil {
		return err
	}
	s.st = next
	return nil
}

type Overview struct {
	Every   int      `json:"every"`
	Devices []Row    `json:"devices"`
	Windows []Window `json:"windows"`
}

func (s *Service) able(id string) bool {
	return slices.Contains(s.Monitor.Last(id).Caps, "firmware")
}

// Overview has a row for every device whose firmware can be updated from here.
func (s *Service) Overview() Overview {
	out := Overview{Devices: []Row{}, Windows: s.Windows()}
	list := s.Store.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Every = s.st.Every
	for _, d := range list {
		f := s.st.Found[d.ID]
		if f == nil && !s.able(d.ID) {
			continue
		}
		r := Row{ID: d.ID, State: Unchecked}
		if f != nil {
			r = f.Row
		}
		if slices.Contains(s.queue, d.ID) {
			r.State = Checking
		}
		out.Devices = append(out.Devices, r)
	}
	return out
}

func (s *Service) SetEvery(hours int) error {
	if hours < 0 || hours > 24*7 {
		return errors.New("from every hour to once a week, or 0 for only by hand")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.poke()
	return s.keep(func(st *state) { st.Every = hours })
}

// Check asks for a look at these devices now. Those that do not answer are left out.
func (s *Service) Check(devices []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, id := range devices {
		if _, err := s.Store.Get(id); err != nil || !s.able(id) || s.Monitor.Last(id).State != model.StateOnline {
			continue
		}
		n++
		s.enqueue(id)
	}
	s.poke()
	if n == 0 {
		return 0, errors.New("none of these devices answers now")
	}
	return n, nil
}

func (s *Service) enqueue(id string) {
	if !slices.Contains(s.queue, id) {
		s.queue = append(s.queue, id)
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run looks for new firmware until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

func (s *Service) due(id string, now time.Time, seen string) bool {
	f := s.st.Found[id]
	if a, ok := s.away[id]; ok {
		return !now.Before(a.until)
	}
	if s.st.Every == 0 { // by hand; only what is known to be wrong is looked at again
		return f != nil && f.Seen != seen && seen != ""
	}
	if f == nil || f.Seen != seen && seen != "" {
		return true
	}
	every := time.Duration(s.st.Every) * time.Hour
	if f.Error != "" {
		every = min(every, retryFailed)
	}
	return now.Sub(f.Checked) >= every
}

func (s *Service) seen(id string) string {
	if f := s.Monitor.Last(id).Facts; f != nil {
		return f.Firmware
	}
	return ""
}

func (s *Service) tick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	now, here := s.now(), map[string]bool{}
	list := s.Store.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range list {
		here[d.ID] = true
		if sn := s.Monitor.Last(d.ID); sn.State == model.StateOnline && s.able(d.ID) && s.due(d.ID, now, s.seen(d.ID)) {
			s.enqueue(d.ID)
		}
	}
	if slices.ContainsFunc(slices.Collect(maps.Keys(s.st.Found)), func(id string) bool { return !here[id] }) {
		left := maps.Clone(s.st.Found)
		maps.DeleteFunc(left, func(id string, _ *found) bool { return !here[id] })
		s.log(s.keep(func(st *state) { st.Found = left }))
	}
	s.queue = slices.DeleteFunc(s.queue, func(id string) bool { return !here[id] })
	maps.DeleteFunc(s.away, func(id string, _ away) bool { return !here[id] })
	for _, id := range s.queue {
		if len(s.running) >= atOnce {
			break
		}
		if s.running[id] {
			continue
		}
		s.running[id] = true
		s.wg.Go(func() {
			f, gone := s.look(ctx, id)
			s.mu.Lock()
			delete(s.running, id)
			s.queue = slices.DeleteFunc(s.queue, func(x string) bool { return x == id })
			if a := s.away[id]; gone && a.tries+1 < triesAway {
				s.away[id] = away{a.tries + 1, s.now().Add(retryAway)}
			} else if ctx.Err() == nil {
				delete(s.away, id)
				s.take(id, f)
			}
			s.mu.Unlock()
			s.poke()
		})
	}
}

func (s *Service) log(err error) {
	if err != nil {
		log.Printf("updates: %v", err)
	}
}

// take keeps what a look found. A failed one does not take away what is known. Called with the lock.
func (s *Service) take(id string, f *found) {
	old := s.st.Found[id]
	if f.Error != "" && old != nil {
		f.Installed, f.Latest, f.Channel, f.Note, f.Since = old.Installed, old.Latest, old.Channel, old.Note, old.Since
		if f.Seen != old.Seen { // of another version
			f.Installed, f.Latest, f.Since = "", "", time.Time{}
		}
	}
	if f.State == Available {
		if f.Since = f.Checked; old != nil && old.Latest == f.Latest && !old.Since.IsZero() {
			f.Since = old.Since
		}
	}
	all := maps.Clone(s.st.Found)
	all[id] = f
	s.log(s.keep(func(st *state) { st.Found = all }))
}

// look asks a device. gone: it did not answer at all.
func (s *Service) look(ctx context.Context, id string) (f *found, gone bool) {
	f = &found{Row: Row{ID: id, Checked: s.now().UTC()}, Seen: s.seen(id)}
	fail := func(text string) (*found, bool) {
		f.State, f.Error = Failed, text
		return f, false
	}
	sess, err := s.Monitor.Session(id)
	if err != nil {
		return fail(driver.Describe(err))
	}
	fw, ok := sess.(driver.Firmware)
	if !ok {
		return fail("Cannot be updated from here")
	}
	ctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	i, err := fw.FirmwareInfo(ctx, true)
	if err != nil {
		fail(driver.Describe(err))
		return f, driver.Classify(err) == model.StateOffline
	}
	f.Installed, f.Latest, f.Channel, f.Note = i.Installed, i.Latest, i.Channel, i.Note
	switch {
	case i.Note != "" && !i.UpdateAvailable:
		f.State = Elsewhere
	case i.ServerError != "":
		return fail("The update server: " + i.ServerError)
	case i.UpdateAvailable && !Older(i.Latest, i.Installed):
		f.State = Available
	case i.Latest == "":
		return fail("The device does not know what is on the update server")
	default:
		f.State = Current
	}
	return f, false
}
