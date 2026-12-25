package snapshots

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
)

// Wanted is how a settings section has to be. It names only what matters: other fields, and unless Only
// is set other entries, may be anything.
type Wanted struct {
	Path  string      `json:"path"`
	Menu  []string    `json:"menu"`
	Title string      `json:"title"`
	Kind  config.Kind `json:"kind"`
	// Values of single settings.
	Values map[string]any `json:"values,omitempty"`
	// Entries of a list. Key names the fields an entry is known by; without any it is all its values.
	Entries []map[string]any `json:"entries,omitempty"`
	Key     []string         `json:"key,omitempty"`
	Only    bool             `json:"only,omitempty"`    // there are to be no other entries
	Ordered bool             `json:"ordered,omitempty"` // the entries follow each other as they do here
}

// ReadWanted reads only the sections named. One the device does not have is among the missing.
func ReadWanted(ctx context.Context, dev driver.Configurable, wanted []Wanted) (*Snapshot, error) {
	tree, err := dev.ConfigTree(ctx)
	if err != nil {
		return nil, err
	}
	pages := map[string]bool{}
	var walk func(n *config.Node)
	walk = func(n *config.Node) {
		if n.Page {
			pages[config.PathKey(n.Path)] = true
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(&tree.Root)

	c := &collector{dev: dev, snap: &Snapshot{Errors: map[string]string{}}}
	read := map[string]*config.Page{}
	var tasks []task
	for _, w := range wanted {
		menu := config.PathKey(w.Menu)
		if !pages[menu] {
			c.snap.Missing = append(c.snap.Missing, w.Path)
			continue
		}
		p := read[menu]
		if p == nil {
			if p, err = dev.ConfigPage(ctx, w.Menu); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if errors.Is(err, driver.ErrUnreachable) || errors.Is(err, driver.ErrAuth) {
					return nil, err
				}
				c.snap.Errors[w.Path] = driver.Describe(err)
				continue
			}
			read[menu] = p
		}
		i := slices.IndexFunc(p.Sections, func(s config.Section) bool { return s.Path == w.Path && s.Kind == w.Kind && len(s.Params) == 0 })
		if i < 0 || !keeps(p.Sections[i]) {
			c.snap.Missing = append(c.snap.Missing, w.Path)
			continue
		}
		tasks = append(tasks, task{sec: newSection(p.Sections[i], p.Path)})
	}
	c.total = len(tasks)
	if err := c.run(ctx, tasks); err != nil {
		return nil, err
	}
	return c.snap, nil
}

// Against compares a device with what is wanted of it: "before" is what it has to be, "after" what it is.
// guard may name a reason to leave an entry of a list alone.
func Against(have *Snapshot, wanted []Wanted, guard func(path string, entry map[string]any) string) Diff {
	want, now := &Snapshot{}, &Snapshot{}
	var skipped []Skipped
	for _, w := range wanted {
		sec := have.section(w.Path)
		if sec == nil {
			why := "the device does not have it"
			if e := have.Errors[w.Path]; e != "" {
				why = "could not be read: " + e
			}
			skipped = append(skipped, Skipped{w.Menu, w.Title, why})
			continue
		}
		a, b, unread := overlay(*sec, w)
		want.Sections, now.Sections = append(want.Sections, a), append(now.Sections, b)
		for _, what := range unread {
			skipped = append(skipped, Skipped{w.Menu, w.Title, what + ": the device does not show it, so it is not compared"})
		}
	}
	d := Compare(want, now)
	d.Skipped = append(d.Skipped, skipped...)
	for i := range d.Changes {
		c := &d.Changes[i]
		c.Blocked = blocked(c)
		if c.Kind == Reordered && c.toSec != nil && has(c.toSec.ItemMethods, "MOVE") {
			c.Blocked = ""
		}
		if c.itemID != "" && guard != nil {
			for _, e := range entriesOf(c.toSec) {
				if e.id == c.itemID {
					if why := guard(c.Path, e.data); why != "" {
						c.Blocked = why
					}
				}
			}
		}
	}
	return d
}

// PlanAll is Plan for everything that can be changed.
func PlanAll(d Diff) []Step {
	var chosen []int
	for i := range d.Changes {
		if d.Changes[i].Blocked == "" {
			chosen = append(chosen, i)
		}
	}
	return Plan(d, chosen)
}

// overlay gives the section as it has to be and as it is. unread: secrets that cannot be compared.
func overlay(sec Section, w Wanted) (want, now Section, unread []string) {
	want, now = sec, sec
	fill := func(have, values map[string]any, item string) map[string]any {
		out := maps.Clone(have)
		if out == nil {
			out = map[string]any{}
		}
		for k, v := range values {
			if unseen(&sec, k, v, have) {
				unread = append(unread, strings.TrimSpace(item+" "+sec.label(k)))
				continue
			}
			out[k] = v
		}
		return out
	}
	if sec.Kind == config.Single {
		m, _ := sec.Data.(map[string]any)
		want.Data = fill(m, w.Values, "")
		return want, now, unread
	}

	have := ownEntries(&sec)
	at := findEntries(&sec, have, w)
	taken := map[int]int{} // of the device -> wanted
	for i, j := range at {
		if j >= 0 {
			taken[j] = i
		}
	}
	// Wanted entries stand where the device has them; in another order they change places.
	slots := []int{}
	for _, j := range at {
		if j >= 0 {
			slots = append(slots, j)
		}
	}
	if w.Ordered {
		slices.Sort(slots)
		clear(taken)
		n := 0
		for i, j := range at {
			if j >= 0 {
				taken[slots[n]] = i
				n++
			}
		}
	}
	var a, b []any
	for j, e := range have {
		b = append(b, e.data)
		if i, ok := taken[j]; ok {
			src := have[at[i]]
			a = append(a, fill(src.data, w.Entries[i], src.label))
		} else if !w.Only {
			a = append(a, e.data)
		}
	}
	for i, j := range at {
		if j < 0 {
			a = append(a, w.Entries[i])
		}
	}
	want.Data, now.Data = list(a), list(b)
	return want, now, unread
}

func list(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}

// ownEntries leaves out those the device made itself and will make again.
func ownEntries(sec *Section) []entry {
	return slices.DeleteFunc(entriesOf(sec), func(e entry) bool {
		d := text(e.data["dynamic"])
		return d == "true" || d == "yes"
	})
}

// unseen: a password the device does not tell, or tells in stars.
func unseen(sec *Section, key string, want any, have map[string]any) bool {
	v := have[key]
	return sec.secret(key) && !isEmpty(want) && (v == nil || allMask(v))
}

// findEntries: for each wanted entry its place on the device, or -1.
func findEntries(sec *Section, have []entry, w Wanted) []int {
	at := make([]int, len(w.Entries))
	used := make([]bool, len(have))
	fits := func(want, e map[string]any, keys []string) bool {
		for _, k := range keys {
			if !same(want[k], e[k]) && !unseen(sec, k, want[k], e) {
				return false
			}
		}
		return true
	}
	for i := range at {
		at[i] = -1
	}
	look := func(keys func(e map[string]any) []string) {
		for i, e := range w.Entries {
			for j := range have {
				if at[i] < 0 && !used[j] && fits(e, have[j].data, keys(e)) {
					at[i], used[j] = j, true
				}
			}
		}
	}
	// Those that are as they should be come first: two rules may have one comment.
	look(func(e map[string]any) []string { return slices.Collect(maps.Keys(e)) })
	if len(w.Key) > 0 {
		look(func(map[string]any) []string { return w.Key })
	}
	return at
}

// Moves: the requests that bring the wanted entries of a list into their order. Each goes right before
// the next one of them, so the other entries of the list stay where they are.
func Moves(have *Snapshot, w Wanted) []Step {
	sec := have.section(w.Path)
	if sec == nil || !w.Ordered || !has(sec.ItemMethods, "MOVE") {
		return nil
	}
	entries := entriesOf(sec)
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.id
	}
	own := ownEntries(sec)
	var order []entry
	for _, j := range findEntries(sec, own, w) {
		if j >= 0 && own[j].id != "" {
			order = append(order, own[j])
		}
	}
	var out []Step
	for i := len(order) - 2; i >= 0; i-- {
		id, next := order[i].id, order[i+1].id
		from, to := slices.Index(ids, id), slices.Index(ids, next)
		if from < to {
			continue
		}
		ids = slices.Insert(slices.Delete(ids, from, from+1), to, id)
		out = append(out, Step{Title: strings.Join(sec.Menu, " / ") + ": " + order[i].label, Action: "move",
			method: "MOVE", path: itemPath(sec, id), body: map[string]any{"before": next}})
	}
	return out
}

// plain turns what a driver built into what JSON would have made of it, as a saved snapshot has it.
func plain(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if json.Unmarshal(b, &out) != nil {
		return v
	}
	return out
}
