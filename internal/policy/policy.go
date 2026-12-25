// Package policy compares the devices with the rules somebody set for all of them: which services may be
// open, how old a backup may be, which firmware is too old. It finds out nothing by itself: the other
// parts of the app know, and where they do not, the answer is "cannot tell", never "kept".
package policy

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/backups"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/vulns"
)

const (
	maxRules = 100
	fresh    = 14 * 24 * time.Hour // what was found out before that proves nothing about today
)

var ErrNotFound = errors.New("no such rule")

type Deps struct {
	Store   *inventory.Store
	Monitor interface {
		Last(id string) model.Snapshot
	}
	Exposure interface {
		Overview(func(inventory.Device) bool) exposure.Overview
	}
	Vulns interface {
		Overview(func(inventory.Device) bool) vulns.Overview
	}
	Updates   interface{ Overview() updates.Overview }
	Backups   interface{ Overview() backups.Overview }
	Templates interface{ Overview() templates.Overview }
}

// Keeper has the rules.
type Keeper struct {
	Deps
	path string
	now  func() time.Time

	mu    sync.Mutex
	rules []Rule
}

type saved struct {
	Rules []Rule `json:"rules"`
}

func New(dataDir string, d Deps) (*Keeper, error) {
	k := &Keeper{Deps: d, path: filepath.Join(dataDir, "policy.json"), now: time.Now}
	b, err := os.ReadFile(k.path)
	var x saved
	if err == nil {
		err = json.Unmarshal(b, &x)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", k.path, err)
	}
	k.rules = x.Rules
	return k, nil
}

// keep makes a change once it is in the file. Called with the lock.
func (k *Keeper) keep(next []Rule) error {
	for i := range next { // exceptions of devices that are gone
		next[i].Except = slices.DeleteFunc(slices.Clone(next[i].Except), func(x Exception) bool {
			_, err := k.Store.Get(x.Device)
			return errors.Is(err, inventory.ErrNotFound)
		})
	}
	b, err := json.Marshal(saved{next})
	if err != nil {
		return err
	}
	if err := os.WriteFile(k.path+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := safefile.Rename(k.path+".tmp", k.path); err != nil {
		return err
	}
	k.rules = next
	return nil
}

func (k *Keeper) find(id string) int {
	return slices.IndexFunc(k.rules, func(r Rule) bool { return r.ID == id })
}

// Save adds a rule, or with an id changes one. Its exceptions stay.
func (k *Keeper) Save(in Rule) (Rule, error) {
	in, err := in.check()
	if err != nil {
		return in, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	next := slices.Clone(k.rules)
	if in.ID == "" {
		if len(next) >= maxRules {
			return in, fmt.Errorf("there can be %d rules", maxRules)
		}
		b := make([]byte, 6)
		rand.Read(b)
		in.ID, in.Except = hex.EncodeToString(b), nil
		next = append(next, in)
	} else {
		i := k.find(in.ID)
		if i < 0 {
			return in, ErrNotFound
		}
		in.Except = k.rules[i].Except
		next[i] = in
	}
	return in, k.keep(next)
}

func (k *Keeper) Remove(id string) (Rule, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := k.find(id)
	if i < 0 {
		return Rule{}, ErrNotFound
	}
	r := k.rules[i]
	return r, k.keep(slices.Delete(slices.Clone(k.rules), i, i+1))
}

// Except lets a device break a rule, for a reason; on: false takes that back.
func (k *Keeper) Except(rule string, x Exception, on bool) (Rule, error) {
	x.Note = strings.TrimSpace(x.Note)
	if on && x.Note == "" {
		return Rule{}, errors.New("say why")
	}
	if utf8.RuneCountInString(x.Note) > 500 {
		return Rule{}, errors.New("the note is too long")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	i := k.find(rule)
	if i < 0 {
		return Rule{}, ErrNotFound
	}
	next := slices.Clone(k.rules)
	r := next[i]
	r.Except = slices.DeleteFunc(slices.Clone(r.Except), func(o Exception) bool { return o.Device == x.Device })
	if on {
		x.At = k.now().UTC()
		r.Except = append(r.Except, x)
	}
	next[i] = r
	return r, k.keep(next)
}

// States of a rule on a device, and of a device.
const (
	Kept     = "kept"
	Broken   = "broken"
	Unknown  = "unknown"
	Excepted = "excepted"
	None     = "none" // no rule is about it
)

// Result is a rule on a device, unless it is just kept.
type Result struct {
	Rule   string     `json:"rule"`
	State  string     `json:"state"`
	Text   string     `json:"text"`
	Except *Exception `json:"except,omitempty"`
}

type Device struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Site    string   `json:"site,omitempty"`
	State   string   `json:"state"`
	Kept    int      `json:"kept"` // so many rules
	Results []Result `json:"results"`
}

// With: the results of one state.
func (d Device) With(state string) (out []Result) {
	for _, r := range d.Results {
		if r.State == state {
			out = append(out, r)
		}
	}
	return out
}

type Count struct {
	Kept     int `json:"kept"`
	Broken   int `json:"broken"`
	Unknown  int `json:"unknown"`
	Excepted int `json:"excepted"`
	None     int `json:"none,omitempty"`
}

func (c *Count) add(state string) {
	switch state {
	case Kept:
		c.Kept++
	case Broken:
		c.Broken++
	case Unknown:
		c.Unknown++
	case Excepted:
		c.Excepted++
	case None:
		c.None++
	}
}

// Line is a rule and on how many devices it is kept.
type Line struct {
	Rule
	Title string `json:"title"`
	Count Count  `json:"count"`
}

type Report struct {
	Made    time.Time `json:"made"`
	Sites   []string  `json:"sites"`
	Rules   []Line    `json:"rules"`
	Count   Count     `json:"count"`   // of devices
	Devices []Device  `json:"devices"` // the worst first
}

// In: the devices that stand like this.
func (r *Report) In(state string) (out []Device) {
	for _, d := range r.Devices {
		if d.State == state {
			out = append(out, d)
		}
	}
	return out
}

func (r *Report) having(state string) (out []Device) {
	for _, d := range r.Devices {
		if len(d.With(state)) > 0 {
			out = append(out, d)
		}
	}
	return out
}

// Unclear: the devices with a rule that cannot be told, whatever else they do.
func (r *Report) Unclear() []Device { return r.having(Unknown) }

// Excused: those with an exception.
func (r *Report) Excused() []Device { return r.having(Excepted) }

// Title of a rule by its id.
func (r *Report) Title(rule string) string {
	for _, l := range r.Rules {
		if l.ID == rule {
			return l.Title
		}
	}
	return ""
}

// Query says which devices; Sites empty: all, "" among them: those without a site.
type Query struct {
	Sites []string
	Sees  func(site string) bool
}

// Make compares every device with every rule, by what is known now.
func (k *Keeper) Make(q Query) *Report {
	k.mu.Lock()
	rules := slices.Clone(k.rules)
	k.mu.Unlock()
	now := k.now()
	sees := func(site string) bool { return q.Sees == nil || q.Sees(site) }
	out := &Report{Made: now.UTC(), Sites: append([]string{}, q.Sites...), Rules: []Line{}, Devices: []Device{}}
	seen := map[string]bool{}
	devices := k.Store.List()
	for _, d := range devices {
		seen[d.ID] = sees(d.Site)
	}
	for _, r := range rules {
		if len(r.Sites) > 0 {
			if r.Sites = slices.DeleteFunc(slices.Clone(r.Sites), func(s string) bool { return !sees(s) }); len(r.Sites) == 0 {
				continue
			}
		}
		r.Except = slices.DeleteFunc(slices.Clone(r.Except), func(x Exception) bool { return !seen[x.Device] })
		out.Rules = append(out.Rules, Line{Rule: r, Title: r.Title()})
	}
	f := k.facts(out.Rules)
	for _, d := range devices {
		if !seen[d.ID] || len(q.Sites) > 0 && !slices.Contains(q.Sites, d.Site) {
			continue
		}
		x := Device{ID: d.ID, Name: d.Name, Site: d.Site, State: None, Results: []Result{}}
		for i := range out.Rules {
			l := &out.Rules[i]
			if len(l.Sites) > 0 && !slices.Contains(l.Sites, d.Site) || len(l.Drivers) > 0 && !slices.Contains(l.Drivers, d.Driver) {
				continue
			}
			state, text := f.judge(l.Rule, d, now)
			if state == None {
				continue
			}
			res := Result{Rule: l.ID, State: state, Text: text}
			if j := slices.IndexFunc(l.Except, func(e Exception) bool { return e.Device == d.ID }); j >= 0 && state != Kept {
				e := l.Except[j]
				res.State, res.Except = Excepted, &e
			}
			l.Count.add(res.State)
			if res.State == Kept {
				x.Kept++
			} else {
				x.Results = append(x.Results, res)
			}
			x.State = worse(x.State, res.State)
		}
		slices.SortStableFunc(x.Results, func(a, b Result) int { return cmp.Compare(rank[b.State], rank[a.State]) })
		out.Count.add(x.State)
		out.Devices = append(out.Devices, x)
	}
	slices.SortFunc(out.Devices, func(a, b Device) int {
		return cmp.Or(cmp.Compare(rank[b.State], rank[a.State]), cmp.Compare(len(b.With(Broken)), len(a.With(Broken))),
			alerts.Natural(a.Site, b.Site), alerts.Natural(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// A device that keeps all but for its exceptions keeps the policy.
var rank = map[string]int{None: 0, Kept: 1, Excepted: 1, Unknown: 2, Broken: 3}

func worse(a, b string) string {
	if b == Excepted {
		b = Kept
	}
	if rank[b] > rank[a] {
		return b
	}
	return a
}
