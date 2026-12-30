package templates

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
)

const (
	atOnce       = 4
	checkLimit   = 5 * time.Minute
	retryFailed  = time.Hour // a check that failed is tried again after so long, or with the next one
	keepChanges  = 200       // of one device; the number of all is kept too
	maxTemplates = 200
)

var (
	ErrNotFound = errors.New("no such template")
	ErrChanged  = errors.New("the template was changed since the job was made; make a new one")
)

// Alerter is told which devices are not as they should be (alerts.Service).
type Alerter interface {
	Trouble(deviceID, kind, text string, since time.Time)
}

type Deps struct {
	Box     *secrets.Box
	Store   *inventory.Store
	Monitor interface {
		Session(id string) (driver.Session, error)
		Last(id string) model.Snapshot
	}
	Alerts Alerter
}

// result is how a device stands against a template.
type result struct {
	Rev     int                 `json:"rev"` // of the template it was compared with
	Checked time.Time           `json:"checked"`
	Since   time.Time           `json:"since,omitzero"` // the first check that found it different
	Count   int                 `json:"count"`          // of the differences
	Changes []snapshots.Change  `json:"changes,omitempty"`
	Skipped []snapshots.Skipped `json:"skipped,omitempty"`
	Error   string              `json:"error,omitempty"`
}

type saved struct {
	Every   int                           `json:"every"` // hours between the checks; 0: only when asked for
	Results map[string]map[string]*result `json:"results"`
}

type pair struct{ device, template string }

type Service struct {
	Deps
	dir   string
	now   func() time.Time
	pause time.Duration // before a device that went silent after a change is asked again

	mu      sync.Mutex
	list    []*Template // by name
	st      saved
	queue   []pair
	running map[string]bool // devices
	told    map[string]string
	locks   map[string]*sync.Mutex // one work on a device at a time
	wg      sync.WaitGroup
	wake    chan struct{}
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, dir: filepath.Join(dataDir, "templates"), now: time.Now, pause: 3 * time.Second,
		st: saved{Every: 24, Results: map[string]map[string]*result{}}, running: map[string]bool{}, told: map[string]string{},
		locks: map[string]*sync.Mutex{}, wake: make(chan struct{}, 1)}
	files, _ := os.ReadDir(s.dir)
	for _, f := range files {
		id := f.Name()
		if !idRe.MatchString(id) {
			continue
		}
		t := &Template{}
		if err := s.read(id, t); err != nil || t.ID != id { // a damaged one hides only itself
			log.Printf("template %s cannot be read: %v", id, err)
			continue
		}
		s.list = append(s.list, t)
	}
	s.sort()
	if err := s.read(stateFile, &s.st); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("results of the templates cannot be read: %v", err) // the next checks make them again
	}
	if s.st.Results == nil {
		s.st.Results = map[string]map[string]*result{}
	}
	return s, nil
}

// --- files: <data>/templates/<id> and .../state, sealed, for settings hold passwords ---

const stateFile = "state.sealed"

var idRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

func (s *Service) read(name string, v any) error {
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		return err
	}
	text, err := s.Box.Unseal(string(b), "templates/"+name)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(text), v)
}

func (s *Service) write(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	sealed, err := s.Box.Seal(string(b), "templates/"+name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(s.dir, name)
	if err := os.WriteFile(path+".tmp", []byte(sealed), 0o600); err != nil {
		return err
	}
	return safefile.Rename(path+".tmp", path)
}

func (s *Service) saveState() {
	if err := s.write(stateFile, s.st); err != nil {
		log.Printf("results of the templates: %v", err)
	}
}

func (s *Service) sort() {
	slices.SortFunc(s.list, func(a, b *Template) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
}

func (s *Service) find(id string) *Template {
	for _, t := range s.list {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// --- templates ---

// Save keeps a template: a new one without an id, a changed one with it. The devices are looked at next.
func (s *Service) Save(t Template, by string) (*Template, error) {
	if err := t.check(s.Store.Filler()); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.list {
		if o.ID != t.ID && strings.EqualFold(o.Name, t.Name) {
			return nil, errors.New("there is a template with this name")
		}
	}
	old := s.find(t.ID)
	switch {
	case t.ID != "" && old == nil:
		return nil, ErrNotFound
	case old != nil && old.Rev != t.Rev:
		return nil, errors.New("someone else has changed this template meanwhile; open it again")
	case old == nil && len(s.list) >= maxTemplates:
		return nil, errors.New("too many templates")
	case old == nil:
		b := make([]byte, 6)
		rand.Read(b)
		t.ID, t.Rev = hex.EncodeToString(b), 0
	}
	t.Rev++
	t.By, t.Changed = by, s.now().UTC()
	if err := s.write(t.ID, t); err != nil {
		return nil, err
	}
	if old != nil {
		*old = t
	} else {
		s.list = append(s.list, &t)
	}
	s.sort()
	s.poke()
	return t.clone(), nil
}

func (s *Service) Remove(id string) (name string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.find(id)
	if t == nil {
		return "", ErrNotFound
	}
	if err := os.Remove(filepath.Join(s.dir, id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	s.list = slices.DeleteFunc(s.list, func(x *Template) bool { return x == t })
	s.poke()
	return t.Name, nil
}

// SetEvery sets the hours between the checks; 0 leaves them to people.
func (s *Service) SetEvery(hours int) error {
	if hours < 0 || hours > 24*30 {
		return errors.New("from an hour to 30 days")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Every = hours
	s.poke()
	return s.write(stateFile, s.st)
}

// States of a device.
const (
	Unchecked = "unchecked"
	Checking  = "checking"
	Match     = "match"
	Drift     = "drift"
	Failed    = "failed"
)

// Row is how one device stands.
type Row struct {
	ID      string    `json:"id"`
	State   string    `json:"state"`
	Checked time.Time `json:"checked,omitzero"`
	Since   time.Time `json:"since,omitzero"`
	Count   int       `json:"count,omitempty"`
	Fixable int       `json:"fixable,omitempty"` // of these can be changed from here
	Skipped int       `json:"skipped,omitempty"` // that could not be compared
	Error   string    `json:"error,omitempty"`
}

// Summary is a template in the list, without its values.
type Summary struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Scope
	Picked  int      `json:"picked,omitempty"` // devices named one by one: "devices" here are the covered ones
	Watch   bool     `json:"watch"`
	Titles  []string `json:"titles"`
	Devices []Row    `json:"devices"`
}

type Overview struct {
	Every     int       `json:"every"`
	Templates []Summary `json:"templates"`
}

func (s *Service) Overview() Overview {
	devices := s.Store.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Overview{Every: s.st.Every, Templates: []Summary{}}
	for _, t := range s.list {
		m := Summary{ID: t.ID, Name: t.Name, Driver: t.Driver, Scope: t.Scope, Picked: len(t.Scope.Devices), Watch: t.Watch, Devices: s.rows(t, devices)}
		for _, sec := range t.Sections {
			title := sec.Menu[len(sec.Menu)-1]
			if !slices.Contains(m.Titles, title) {
				m.Titles = append(m.Titles, title)
			}
		}
		out.Templates = append(out.Templates, m)
	}
	return out
}

func (s *Service) rows(t *Template, devices []inventory.Device) []Row {
	out := []Row{}
	for _, d := range devices {
		if t.covers(d) {
			out = append(out, s.row(t, d.ID))
		}
	}
	return out
}

func (s *Service) row(t *Template, id string) Row {
	r := Row{ID: id, State: Unchecked}
	if x := s.st.Results[id][t.ID]; x != nil && x.Rev == t.Rev {
		r.Checked, r.Since, r.Count, r.Skipped, r.Error = x.Checked, x.Since, x.Count, len(x.Skipped), x.Error
		for _, c := range x.Changes {
			if c.Blocked == "" {
				r.Fixable++
			}
		}
		switch {
		case x.Error != "":
			r.State = Failed
		case x.Count > 0:
			r.State = Drift
		default:
			r.State = Match
		}
	}
	if slices.Contains(s.queue, pair{id, t.ID}) {
		r.State = Checking
	}
	return r
}

// Get gives a template and how its devices stand.
func (s *Service) Get(id string) (*Template, []Row, error) {
	devices := s.Store.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.find(id)
	if t == nil {
		return nil, nil, ErrNotFound
	}
	return t.clone(), s.rows(t, devices), nil
}

// Found is what the last check of a device found.
type Found struct {
	Changes []snapshots.Change  `json:"changes"`
	Skipped []snapshots.Skipped `json:"skipped"`
	Count   int                 `json:"count"`
}

func (s *Service) Found(id, device string) (Found, error) {
	d, err := s.Store.Get(device)
	if err != nil {
		return Found{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.find(id)
	if t == nil || !t.covers(d) {
		return Found{}, ErrNotFound
	}
	out := Found{Changes: []snapshots.Change{}, Skipped: []snapshots.Skipped{}}
	if x := s.st.Results[device][id]; x != nil && x.Rev == t.Rev {
		out.Count = x.Count
		out.Changes, out.Skipped = append(out.Changes, x.Changes...), append(out.Skipped, x.Skipped...)
	}
	return out, nil
}

// Check asks for a look at devices of a template now. Those that do not answer are left out.
func (s *Service) Check(id string, devices []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.find(id)
	if t == nil {
		return 0, ErrNotFound
	}
	n := 0
	for _, dev := range devices {
		d, err := s.Store.Get(dev)
		if err != nil || !t.covers(d) || s.Monitor.Last(dev).State != model.StateOnline {
			continue
		}
		n++
		s.enqueue(pair{dev, id})
	}
	s.poke()
	if n == 0 {
		return 0, errors.New("none of these devices answers now")
	}
	return n, nil
}

func (s *Service) enqueue(p pair) {
	if !slices.Contains(s.queue, p) {
		s.queue = append(s.queue, p)
	}
}

// --- the checks ---

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run checks the devices until ctx ends.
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

func (s *Service) due(t *Template, id string, now time.Time) bool {
	r := s.st.Results[id][t.ID]
	if r == nil || r.Rev != t.Rev {
		return true // a new template, or a new device: the page should have something to say
	}
	if !t.Watch || s.st.Every == 0 {
		return false
	}
	every := time.Duration(s.st.Every) * time.Hour
	if r.Error != "" {
		every = min(every, retryFailed)
	}
	return now.Sub(r.Checked) >= every
}

func (s *Service) tick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	now, devices := s.now(), s.Store.List()
	s.mu.Lock()
	covered := map[pair]bool{}
	for _, d := range devices {
		online := s.Monitor.Last(d.ID).State == model.StateOnline
		for _, t := range s.list {
			if !t.covers(d) {
				continue
			}
			p := pair{d.ID, t.ID}
			covered[p] = true
			if online && s.due(t, d.ID, now) {
				s.enqueue(p)
			}
		}
	}
	// What is said about devices and templates that are gone is forgotten.
	dirty := false
	for id, of := range s.st.Results {
		for t := range of {
			if !covered[pair{id, t}] {
				delete(of, t)
				dirty = true
			}
		}
		if len(of) == 0 {
			delete(s.st.Results, id)
		}
	}
	s.queue = slices.DeleteFunc(s.queue, func(p pair) bool { return !covered[p] })
	if dirty {
		s.saveState()
	}
	for _, p := range s.queue {
		if len(s.running) >= atOnce {
			break
		}
		if s.running[p.device] {
			continue
		}
		s.running[p.device] = true
		s.wg.Go(func() {
			s.check(ctx, p)
			s.mu.Lock()
			delete(s.running, p.device)
			s.queue = slices.DeleteFunc(s.queue, func(x pair) bool { return x == p })
			s.mu.Unlock()
			s.poke()
		})
	}
	s.mu.Unlock()
	s.tell()
}

// tell reports the devices that differ from a watched template, and those that do no more.
func (s *Service) tell() {
	type trouble struct {
		text  string
		since time.Time
	}
	now := map[string]trouble{}
	s.mu.Lock()
	for id, of := range s.st.Results {
		var names []string
		n, since := 0, time.Time{}
		for _, t := range s.list { // by name
			r := of[t.ID]
			if r == nil || !t.Watch || r.Count == 0 {
				continue
			}
			names = append(names, "“"+t.Name+"”")
			n += r.Count
			if since.IsZero() || r.Since.Before(since) {
				since = r.Since
			}
		}
		if len(names) > 0 {
			word := "template "
			if len(names) > 1 {
				word = "templates "
			}
			now[id] = trouble{"Differs from the " + word + strings.Join(names, ", ") + " in " + places(n), since}
		}
	}
	var over []string
	for id := range s.told {
		if _, still := now[id]; !still {
			over = append(over, id)
			delete(s.told, id)
		}
	}
	for id, t := range now {
		if s.told[id] == t.text {
			delete(now, id)
		} else {
			s.told[id] = t.text
		}
	}
	s.mu.Unlock()
	for _, id := range over {
		s.Alerts.Trouble(id, alerts.KindDrift, "", time.Time{})
	}
	for id, t := range now {
		s.Alerts.Trouble(id, alerts.KindDrift, t.text, t.since)
	}
}

func places(n int) string {
	if n == 1 {
		return "1 place"
	}
	return fmt.Sprintf("%d places", n)
}

func (s *Service) lock(device string) (unlock func()) {
	s.mu.Lock()
	l := s.locks[device]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[device] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// compare reads the device and tells how it stands.
func (s *Service) compare(ctx context.Context, d inventory.Device, t *Template) (snapshots.Diff, *snapshots.Snapshot, []snapshots.Wanted, driver.Configurable, error) {
	fail := func(err error) (snapshots.Diff, *snapshots.Snapshot, []snapshots.Wanted, driver.Configurable, error) {
		return snapshots.Diff{}, nil, nil, nil, err
	}
	wanted, err := t.wanted(s.Store.Filler(), d)
	if err != nil {
		return fail(err)
	}
	sess, err := s.Monitor.Session(d.ID)
	if err != nil {
		return fail(err)
	}
	dev, ok := sess.(driver.Configurable)
	if !ok {
		return fail(errors.New("the settings of this device cannot be read from here"))
	}
	have, err := snapshots.ReadWanted(ctx, dev, wanted)
	if err != nil {
		return fail(err)
	}
	return snapshots.Against(have, wanted, login(d)), have, wanted, dev, nil
}

func (s *Service) check(ctx context.Context, p pair) {
	defer s.lock(p.device)()
	s.mu.Lock()
	t := s.find(p.template)
	if t != nil {
		t = t.clone()
	}
	s.mu.Unlock()
	d, err := s.Store.Get(p.device)
	if t == nil || err != nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	diff, have, _, _, err := s.compare(cctx, d, t)
	if ctx.Err() != nil {
		return
	}
	s.keep(d.ID, t, diff, have, err)
}

// keep writes down how a device stands.
func (s *Service) keep(device string, t *Template, diff snapshots.Diff, have *snapshots.Snapshot, err error) {
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.find(t.ID) == nil {
		return
	}
	of := s.st.Results[device]
	if of == nil {
		of = map[string]*result{}
		s.st.Results[device] = of
	}
	r := &result{Rev: t.Rev, Checked: now, Count: len(diff.Changes), Skipped: diff.Skipped,
		Changes: slices.Clone(diff.Changes[:min(len(diff.Changes), keepChanges)])}
	old := of[t.ID]
	switch {
	case err != nil:
		r.Error = explain(err)
		if old != nil && old.Rev == t.Rev { // what was found before still counts
			r.Count, r.Changes, r.Skipped, r.Since = old.Count, old.Changes, old.Skipped, old.Since
		}
	case have != nil && len(have.Errors) > 0:
		r.Error = "Not all of it could be read: " + have.Errors[slices.Sorted(maps.Keys(have.Errors))[0]]
	}
	if r.Count > 0 && r.Since.IsZero() {
		if r.Since = now; old != nil && old.Count > 0 {
			r.Since = old.Since
		}
	}
	of[t.ID] = r
	s.saveState()
}

func explain(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "The device took too long to answer"
	}
	return driver.Describe(err)
}

// --- bringing devices to the template: a bulk job ---

// Fits implements bulk.Templates.
func (s *Service) Fits(id string, devices []inventory.Device) (string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.find(id)
	if t == nil {
		return "", 0, ErrNotFound
	}
	for _, d := range devices {
		if !t.covers(d) {
			return "", 0, fmt.Errorf("the template is not for %s", d.Name)
		}
	}
	return t.Name, t.Rev, nil
}

// Apply implements bulk.Templates: it compares the device anew, changes what differs and looks whether
// that has helped. stop is heeded only until the first change.
func (s *Service) Apply(ctx, stop context.Context, id string, rev int, d inventory.Device, undo bool, backup func() error, say func(string)) (text, output string, skip bool, err error) {
	s.mu.Lock()
	t := s.find(id)
	if t != nil {
		t = t.clone()
	}
	s.mu.Unlock()
	switch {
	case t == nil:
		return "", "", false, errors.New("the template was removed")
	case t.Rev != rev:
		return "", "", false, ErrChanged
	case !t.covers(d):
		return "The template is not for it any more", "", true, nil
	}
	defer s.lock(d.ID)()
	say("Comparing")
	rctx, cancel := context.WithTimeout(stop, checkLimit)
	defer cancel()
	diff, have, _, _, err := s.compare(rctx, d, t)
	if stop.Err() != nil {
		return "", "", false, stop.Err()
	}
	s.keep(d.ID, t, diff, have, err)
	if err != nil {
		return "", "", false, err
	}
	free := unblocked(diff)
	switch {
	case len(diff.Changes) == 0 && len(have.Errors) > 0:
		return "", "", false, errors.New("not all of the settings could be read")
	case len(diff.Changes) == 0:
		return "Matches already", "", true, nil
	case free == 0:
		return "Nothing can be changed from here: " + diff.Changes[0].Blocked, "", true, nil
	}
	if err := backup(); err != nil {
		if stop.Err() != nil {
			return "", "", false, stop.Err()
		}
		return "", "", false, err
	}
	if stop.Err() != nil {
		return "", "", false, stop.Err()
	}

	// From here on it is finished, whatever happens to the job. The ids must be fresh: a backup takes time.
	say("Changing settings")
	diff, have, wanted, dev, err := s.compare(ctx, d, t)
	if err != nil {
		return "", "", false, err
	}
	var out strings.Builder
	tell := func(steps []snapshots.Step, r snapshots.Restored) {
		failed := map[string]string{}
		for _, f := range r.Failures {
			failed[f.Title] = f.Error
		}
		for i, st := range steps {
			fmt.Fprintf(&out, "%s %s", strings.ToUpper(st.Action[:1])+st.Action[1:], st.Title)
			if st.Note != "" {
				fmt.Fprintf(&out, " (%s)", st.Note)
			}
			if e := failed[st.Title]; e != "" {
				fmt.Fprintf(&out, ": %s", e)
			} else if i >= len(steps)-r.NotDone {
				out.WriteString(": not done")
			}
			out.WriteString("\n")
		}
	}
	quiet := func(int, int) {}
	steps := snapshots.PlanAll(diff)
	// One undo for the new entries and for their order: a rule may cut the device off until it stands in
	// its place.
	var guard driver.Undo
	if undo {
		paths := make([]string, len(wanted))
		for i, w := range wanted {
			paths[i] = w.Path
		}
		if guard, err = driver.Arm(ctx, dev, paths); err != nil {
			return "", "", false, err
		}
	}
	res := snapshots.Apply(ctx, dev, steps, guard, quiet)
	tell(steps, res)

	say("Checking")
	look := func() error { // a change of the network may silence the device for a moment
		for try := 0; ; try++ {
			diff, have, wanted, dev, err = s.compare(ctx, d, t)
			if err == nil || try == 5 || ctx.Err() != nil || !errors.Is(err, driver.ErrUnreachable) {
				return err
			}
			select {
			case <-ctx.Done():
			case <-time.After(s.pause):
			}
		}
	}
	if guard == nil {
		look()
	} else if res.NotDone == 0 {
		release := driver.Hold(ctx, guard)
		look()
		release()
	}
	if err == nil && res.NotDone == 0 {
		var moves []snapshots.Step
		for _, w := range wanted {
			moves = append(moves, snapshots.Moves(have, w)...)
		}
		if len(moves) > 0 {
			m := snapshots.Apply(ctx, dev, moves, guard, quiet)
			tell(moves, m)
			res.Done, res.NotDone = res.Done+m.Done, m.NotDone
			res.Failures = append(res.Failures, m.Failures...)
			if guard == nil {
				look()
			}
		}
	}
	if guard != nil {
		if lost := guard.Keep(ctx); lost != nil {
			return "", strings.TrimSpace(out.String()), false, lost
		}
		look() // over a connection that is known to work
	}
	s.keep(d.ID, t, diff, have, err)
	s.poke()
	output = strings.TrimSpace(out.String())
	left := unblocked(diff)
	switch {
	case len(res.Failures) > 0:
		text := res.Failures[0].Error
		if n := len(res.Failures) - 1; n > 0 {
			text = fmt.Sprintf("%s, and %d more", text, n)
		}
		return "", output, false, errors.New(text)
	case err != nil:
		return "", output, false, fmt.Errorf("the settings were changed, but could not be read again: %w", err)
	case left > 0:
		return "", output, false, fmt.Errorf("the device took the changes, but still differs in %s", places(left))
	}
	text = "Changed in " + places(free)
	if n := len(diff.Changes); n > 0 {
		text += fmt.Sprintf("; %d can only be changed on the device", n)
	}
	return text, output, false, nil
}

func unblocked(d snapshots.Diff) (n int) {
	for i := range d.Changes {
		if d.Changes[i].Blocked == "" {
			n++
		}
	}
	return n
}
