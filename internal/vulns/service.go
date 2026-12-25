// Package vulns compares the firmware of devices with the vulnerabilities the world knows of (NVD), and
// says which update takes them away. It goes by versions only: whether a weak service is switched on is
// for people to know, who can say that a vulnerability does not concern them.
package vulns

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/updates"
)

const (
	every     = 24 * time.Hour
	whole     = 7 * 24 * time.Hour // what changed is asked for in between
	retry     = time.Hour
	overlap   = 2 * time.Hour
	byHand    = 10 * time.Minute // NVD does not like to be asked all the time
	lookAgain = 30 * time.Second
	format    = 1 // of the kept records; another one makes them be fetched anew
)

var ErrNotFound = errors.New("no such vulnerability")

type Deps struct {
	Store   *inventory.Store
	Monitor interface {
		Last(id string) model.Snapshot
	}
	Updates interface{ Overview() updates.Overview }
	Alerts  interface {
		Trouble(deviceID, kind, text string, since time.Time)
		Renew(deviceID, kind string)
		Limit(kind string) float64
	}
}

// seen is the software of a device as it was last told, kept for when it does not answer.
type seen struct {
	Driver   string `json:"driver"`
	Model    string `json:"model"`
	Firmware string `json:"firmware"`
	Channel  string `json:"channel,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

func (s seen) target() (target, bool) {
	return targetOf(s.Driver, model.Facts{Model: s.Model, Firmware: s.Firmware, Extra: map[string]string{"Channel": s.Channel, "Kind": s.Kind}})
}

// Accepted: somebody looked at a vulnerability and says it does not matter, on one device or on all.
type Accepted struct {
	ID     string    `json:"id"`
	Device string    `json:"device,omitempty"`
	Note   string    `json:"note,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

type warned struct {
	Since time.Time `json:"since"`
	IDs   []string  `json:"ids"`
}

type state struct {
	Off      bool               `json:"off,omitempty"`
	Accepted []Accepted         `json:"accepted,omitempty"`
	Devices  map[string]seen    `json:"devices,omitempty"`
	Warned   map[string]*warned `json:"warned,omitempty"`
}

// feed is what is known about the software of one vendor.
type feed struct {
	Fetched time.Time `json:"fetched,omitzero"`
	Whole   time.Time `json:"whole,omitzero"`
	Tried   time.Time `json:"tried,omitzero"`
	Error   string    `json:"error,omitempty"`
	Records []*record `json:"records"`
}

type Service struct {
	Deps
	path, cache string
	nvd         *nvd
	now         func() time.Time

	fetching sync.Mutex // one conversation with NVD at a time

	mu    sync.Mutex
	st    state
	feeds map[string]*feed
	sets  map[string]*Set // by target, until the records change
	busy  bool
	asked map[string]bool // by hand, whatever the time
	wake  chan struct{}
}

type cached struct {
	Format int              `json:"format"`
	Feeds  map[string]*feed `json:"feeds"`
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, path: filepath.Join(dataDir, "vulns.json"), cache: filepath.Join(dataDir, "vulns-nvd.json"),
		nvd: newNVD(), now: time.Now, feeds: map[string]*feed{}, sets: map[string]*Set{}, asked: map[string]bool{}, wake: make(chan struct{}, 1)}
	b, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(b, &s.st)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", s.path, err) // people's decisions: not to be written over
	}
	if s.st.Devices == nil {
		s.st.Devices = map[string]seen{}
	}
	if s.st.Warned == nil {
		s.st.Warned = map[string]*warned{}
	}
	var c cached // can always be fetched again
	if b, err := os.ReadFile(s.cache); err == nil && json.Unmarshal(b, &c) == nil && c.Format == format && c.Feeds != nil {
		s.feeds = c.Feeds
	}
	return s, nil
}

func write(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(path+".tmp", path)
}

// Set is what one version of one software has. Many devices share it.
type Set struct {
	Software string   `json:"software"`
	Version  string   `json:"version"`
	Hits     []Hit    `json:"hits"`            // the worst first
	Vague    []string `json:"vague,omitempty"` // records that do not say which versions
	vendor   string
}

// Row says which set a device has, and which one it would have with the firmware its vendor offers.
type Row struct {
	ID     string `json:"id"`
	Set    string `json:"set,omitempty"` // empty: nothing to compare
	Next   string `json:"next,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Vuln is a vulnerability for people.
type Vuln struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	Published string   `json:"published,omitempty"`
	Score     float64  `json:"score,omitempty"`
	Exploited string   `json:"exploited,omitempty"`
	Claimed   bool     `json:"claimed,omitempty"`
	Links     []string `json:"links,omitempty"`
}

type Source struct {
	Name    string    `json:"name"`
	Fetched time.Time `json:"fetched,omitzero"`
	Error   string    `json:"error,omitempty"`
	Records int       `json:"records"`
}

type Overview struct {
	On       bool            `json:"on"`
	Busy     bool            `json:"busy,omitempty"`
	Sources  []Source        `json:"sources"`
	Devices  []Row           `json:"devices"`
	Sets     map[string]*Set `json:"sets"`
	Vulns    map[string]Vuln `json:"vulns"`
	Accepted []Accepted      `json:"accepted"`
}

// set compares, once for each version. Called with the lock.
func (s *Service) set(t target) *Set {
	key := t.key()
	if x := s.sets[key]; x != nil {
		return x
	}
	f := s.feeds[t.Vendor]
	if f == nil || f.Whole.IsZero() {
		return nil
	}
	x := &Set{Software: t.Software, Version: t.Version, Hits: []Hit{}, vendor: t.Vendor}
	by := map[string]*record{}
	for _, r := range f.Records {
		by[r.ID] = r
		if len(r.In) == 0 {
			x.Vague = append(x.Vague, r.ID)
			continue
		}
		switch h, v := r.judge(t); v {
		case yes:
			x.Hits = append(x.Hits, h)
		case vague:
			x.Vague = append(x.Vague, r.ID)
		}
	}
	worst := func(a, b string) int { // used in attacks, then by the score, then the newest
		p, q := by[a], by[b]
		if (p.Exploited != "") != (q.Exploited != "") {
			if p.Exploited != "" {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(q.Score, p.Score), strings.Compare(q.Published, p.Published), strings.Compare(b, a))
	}
	slices.SortFunc(x.Hits, func(a, b Hit) int { return worst(a.ID, b.ID) })
	slices.SortFunc(x.Vague, worst)
	s.sets[key] = x
	return x
}

func (s *Service) record(vendor, id string) *record {
	if f := s.feeds[vendor]; f != nil {
		if i, ok := slices.BinarySearchFunc(f.Records, id, func(r *record, id string) int { return strings.Compare(r.ID, id) }); ok {
			return f.Records[i]
		}
	}
	return nil
}

// Overview is about the devices that may be seen.
func (s *Service) Overview(sees func(inventory.Device) bool) Overview {
	list, latest := s.Store.List(), s.latest()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look(list)
	out := Overview{On: !s.st.Off, Busy: s.busy, Sources: []Source{}, Devices: []Row{}, Sets: map[string]*Set{}, Vulns: map[string]Vuln{}, Accepted: []Accepted{}}
	names, vendors, shown := map[*Set]string{}, map[string]bool{}, map[string]bool{}
	name := func(t target) string {
		x := s.set(t)
		if x == nil {
			return ""
		}
		if names[x] == "" {
			names[x] = fmt.Sprintf("s%d", len(names)+1)
			out.Sets[names[x]] = x
			for _, h := range x.Hits {
				out.Vulns[h.ID] = s.record(x.vendor, h.ID).vuln()
			}
			for _, id := range x.Vague {
				out.Vulns[id] = s.record(x.vendor, id).vuln()
			}
		}
		return names[x]
	}
	for _, d := range list {
		if !sees(d) {
			continue
		}
		shown[d.ID] = true
		r := Row{ID: d.ID}
		sn, known := s.st.Devices[d.ID]
		t, ok := sn.target()
		switch {
		case !known:
			r.Reason = "It has not told its version yet"
		case !ok:
			r.Reason = "Nothing to compare its firmware with"
		default:
			vendors[t.Vendor] = true
			if r.Set = name(t); r.Set == "" {
				r.Reason = "The list of vulnerabilities is not here yet"
				break
			}
			if u := latest[d.ID]; u.State == updates.Available {
				next := sn
				next.Firmware = u.Latest
				if u.Channel != "" {
					next.Channel = u.Channel
				}
				if t, ok := next.target(); ok {
					r.Next = name(t)
				}
			}
		}
		out.Devices = append(out.Devices, r)
	}
	for _, v := range slices.Sorted(maps.Keys(vendors)) {
		x := Source{Name: sources[v].name}
		if f := s.feeds[v]; f != nil {
			x.Fetched, x.Error, x.Records = f.Fetched, f.Error, len(f.Records)
		}
		out.Sources = append(out.Sources, x)
	}
	for _, a := range s.st.Accepted {
		if a.Device == "" || shown[a.Device] {
			out.Accepted = append(out.Accepted, a)
		}
	}
	return out
}

func (r *record) vuln() Vuln {
	return Vuln{ID: r.ID, Text: r.Text, Published: r.Published, Score: r.Score, Exploited: r.Exploited, Claimed: r.Claimed, Links: r.Links}
}

func (s *Service) latest() map[string]updates.Row {
	out := map[string]updates.Row{}
	for _, r := range s.Updates.Overview().Devices {
		out[r.ID] = r
	}
	return out
}

// look takes over what the devices say of themselves. Called with the lock.
func (s *Service) look(list []inventory.Device) {
	next := map[string]seen{}
	for _, d := range list {
		x, ok := s.st.Devices[d.ID]
		if ok && x.Driver != d.Driver {
			ok = false
		}
		if f := s.Monitor.Last(d.ID).Facts; f != nil && f.Firmware != "" {
			x, ok = seen{Driver: d.Driver, Model: f.Model, Firmware: f.Firmware, Channel: f.Extra["Channel"], Kind: f.Extra["Kind"]}, true
		}
		if ok {
			next[d.ID] = x
		}
	}
	if !maps.Equal(next, s.st.Devices) {
		st := s.st
		st.Devices = next
		s.log(s.keep(st))
	}
}

// keep makes a change once it is in the file. Called with the lock.
func (s *Service) keep(st state) error {
	if err := write(s.path, st); err != nil {
		return err
	}
	s.st = st
	return nil
}

func (s *Service) log(err error) {
	if err != nil {
		log.Printf("vulnerabilities: %v", err)
	}
}

func (s *Service) SetOn(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st
	st.Off = !on
	defer s.poke()
	return s.keep(st)
}

// Refresh asks NVD now.
func (s *Service) Refresh() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return nil
	}
	vendors := s.vendors()
	if len(vendors) == 0 {
		return errors.New("there is no device to compare yet")
	}
	for v := range vendors {
		if f := s.feeds[v]; f == nil || s.now().Sub(f.Tried) >= byHand {
			s.asked[v] = true
		}
	}
	if len(s.asked) == 0 {
		return errors.New("NVD was asked a few minutes ago")
	}
	s.poke()
	return nil
}

var cveID = regexp.MustCompile(`^CVE-\d{4}-\d{4,}$`)

// Accept says that a vulnerability does not matter; on: false takes that back.
func (s *Service) Accept(a Accepted, on bool) error {
	a.Note = strings.TrimSpace(a.Note)
	if !cveID.MatchString(a.ID) {
		return ErrNotFound
	}
	if utf8.RuneCountInString(a.Note) > 500 {
		return errors.New("the note is too long")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	same := func(x Accepted) bool { return x.ID == a.ID && x.Device == a.Device }
	st := s.st
	st.Accepted = slices.DeleteFunc(slices.Clone(s.st.Accepted), same)
	if on {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(s.feeds)), func(v string) bool { return s.record(v, a.ID) != nil }) {
			return ErrNotFound
		}
		a.At = s.now().UTC()
		st.Accepted = append(st.Accepted, a)
	} else if len(st.Accepted) == len(s.st.Accepted) {
		return ErrNotFound
	}
	if err := s.keep(st); err != nil {
		return err
	}
	s.poke()
	return nil
}

func (s *Service) accepted(id, device string) bool {
	return slices.ContainsFunc(s.st.Accepted, func(a Accepted) bool { return a.ID == id && (a.Device == "" || a.Device == device) })
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run keeps the list fresh and warns, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	t := time.NewTicker(lookAgain)
	defer t.Stop()
	for {
		s.warn()
		wg.Go(func() { s.refresh(ctx) })
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// vendors of the devices there are. Called with the lock.
func (s *Service) vendors() map[string]bool {
	out := map[string]bool{}
	for _, d := range s.st.Devices {
		if t, ok := d.target(); ok {
			out[t.Vendor] = true
		}
	}
	return out
}

func (s *Service) due(v string, now time.Time) bool {
	f := s.feeds[v]
	switch {
	case s.asked[v]:
		return true
	case s.st.Off:
		return false
	case f == nil:
		return true
	case f.Error != "":
		return now.Sub(f.Tried) >= retry
	}
	return now.Sub(f.Fetched) >= every
}

func (s *Service) refresh(ctx context.Context) {
	if !s.fetching.TryLock() {
		return
	}
	defer s.fetching.Unlock()
	s.mu.Lock()
	vendors := slices.Sorted(maps.Keys(s.vendors()))
	s.mu.Unlock()
	for _, v := range vendors {
		s.mu.Lock()
		now, due := s.now(), s.due(v, s.now())
		since, full := time.Time{}, true
		if f := s.feeds[v]; f != nil && now.Sub(f.Whole) < whole {
			since, full = f.Fetched.Add(-overlap), false
		}
		s.busy = due
		s.mu.Unlock()
		if !due {
			continue
		}
		list, err := s.nvd.fetch(ctx, sources[v], since, now)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		s.take(v, list, err, now, full)
		s.busy = false
		s.mu.Unlock()
		s.warn()
	}
}

// take keeps what was fetched. After a failure what was known stays. Called with the lock.
func (s *Service) take(v string, list []*record, err error, now time.Time, full bool) {
	old := s.feeds[v]
	if old == nil {
		old = &feed{}
	}
	delete(s.asked, v)
	f := *old
	f.Tried, f.Error = now.UTC(), ""
	if err != nil {
		f.Error = err.Error()
		log.Printf("vulnerabilities, %s: %v", sources[v].name, err)
	} else {
		by := map[string]*record{}
		if !full {
			for _, r := range old.Records {
				by[r.ID] = r
			}
		}
		for _, r := range list {
			if delete(by, r.ID); r.Text != "" {
				by[r.ID] = r
			}
		}
		f.Records = slices.SortedFunc(maps.Values(by), func(a, b *record) int { return strings.Compare(a.ID, b.ID) })
		f.Fetched = f.Tried
		if full {
			f.Whole = f.Tried
		}
		clear(s.sets)
	}
	s.feeds[v] = &f
	s.log(write(s.cache, cached{format, s.feeds}))
}

// warn makes a trouble of what is used in attacks, or rated as high as the rule says.
func (s *Service) warn() {
	list := s.Store.List()
	limit := s.Alerts.Limit(alerts.KindVulnerable)
	type say struct {
		device, text string
		since        time.Time
		again        bool
	}
	var out []say
	s.mu.Lock()
	s.look(list)
	next, changed := map[string]*warned{}, false
	for _, d := range list {
		old := s.st.Warned[d.ID]
		t, ok := s.st.Devices[d.ID].target()
		if !ok {
			continue
		}
		x := s.set(t)
		if x == nil { // not known now, which is no reason to say it is over
			if old != nil {
				next[d.ID] = old
			}
			continue
		}
		var bad []Hit
		attacked := 0
		for _, h := range x.Hits {
			r := s.record(t.Vendor, h.ID)
			if s.accepted(h.ID, d.ID) || r.Exploited == "" && (r.Score == 0 || r.Score < limit) {
				continue
			}
			if r.Exploited != "" {
				attacked++
			}
			bad = append(bad, h)
		}
		if len(bad) == 0 {
			out = append(out, say{device: d.ID})
			continue
		}
		w := &warned{Since: s.now().UTC()}
		if old != nil {
			w.Since = old.Since
		}
		for _, h := range bad {
			w.IDs = append(w.IDs, h.ID)
		}
		slices.Sort(w.IDs)
		again := old != nil && slices.ContainsFunc(w.IDs, func(id string) bool { return !slices.Contains(old.IDs, id) })
		if old == nil || !slices.Equal(old.IDs, w.IDs) {
			changed = true
		}
		next[d.ID] = w
		out = append(out, say{d.ID, sentence(t, bad, attacked), w.Since, again})
	}
	if changed || len(next) != len(s.st.Warned) {
		st := s.st
		st.Warned = next
		s.log(s.keep(st))
	}
	s.mu.Unlock()
	for _, x := range out {
		s.Alerts.Trouble(x.device, alerts.KindVulnerable, x.text, x.since)
		if x.again {
			s.Alerts.Renew(x.device, alerts.KindVulnerable)
		}
	}
}

// "Firmware 7.16.1 has 6 serious vulnerabilities, 2 used in attacks: CVE-…, CVE-… and 4 more"
func sentence(t target, bad []Hit, attacked int) string {
	b := &strings.Builder{}
	fmt.Fprintf(b, "Firmware %s has ", t.Version)
	if len(bad) == 1 {
		b.WriteString("a serious vulnerability")
		if attacked == 1 {
			b.WriteString(" that is used in attacks")
		}
	} else {
		fmt.Fprintf(b, "%d serious vulnerabilities", len(bad))
		if attacked > 0 {
			fmt.Fprintf(b, ", %d used in attacks", attacked)
		}
	}
	names := []string{}
	for _, h := range bad[:min(3, len(bad))] {
		names = append(names, h.ID)
	}
	b.WriteString(": " + strings.Join(names, ", "))
	if n := len(bad) - len(names); n > 0 {
		fmt.Fprintf(b, " and %d more", n)
	}
	return b.String()
}
