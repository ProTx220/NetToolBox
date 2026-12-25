package snapshots

import (
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"nettoolbox/internal/config"
)

type ChangeKind string

const (
	Added     ChangeKind = "added"
	Removed   ChangeKind = "removed"
	Changed   ChangeKind = "changed"
	Reordered ChangeKind = "reordered"
)

// Change is one difference, from the older side to the newer one.
type Change struct {
	Kind    ChangeKind `json:"kind"`
	Menu    []string   `json:"menu"`
	Path    string     `json:"path"`
	Section string     `json:"section"`
	Item    string     `json:"item,omitempty"`  // entry of a list; "" = single settings
	Field   string     `json:"field,omitempty"` // "dest_port", "ipv4.mtu"; "" = the whole entry or section
	Label   string     `json:"label,omitempty"` // of the field
	Before  string     `json:"before"`
	After   string     `json:"after"`
	Secret  bool       `json:"secret,omitempty"` // the values are not shown
	// Blocked: why it cannot be put back on the device. Only when comparing with the device now.
	Blocked string `json:"blocked,omitempty"`

	itemID  string         // in the newer side
	topKey  string         // field at the top of the entry
	before  any            // the value to put back
	partial bool           // something inside the value is hidden
	entry   map[string]any // the whole entry, when added or removed
	order   int            // position of the entry in its list
	fromSec *Section
	toSec   *Section // nil when the newer side does not have the section
}

// Skipped: a section that could not be compared, so nothing is said about it.
type Skipped struct {
	Menu    []string `json:"menu"`
	Section string   `json:"section"`
	Reason  string   `json:"reason"`
}

type Diff struct {
	Changes []Change  `json:"changes"`
	Skipped []Skipped `json:"skipped"`
}

// Compare tells what changed from a to b.
func Compare(a, b *Snapshot) Diff {
	d := Diff{Changes: []Change{}, Skipped: []Skipped{}}
	type pair struct {
		a, b   *Section
		aError string
		bError string
	}
	pairs := map[string]*pair{}
	var paths []string
	at := func(p string) *pair {
		if pairs[p] == nil {
			pairs[p] = &pair{}
			paths = append(paths, p)
		}
		return pairs[p]
	}
	// Entries can get another id without being other entries (see match). Lists that belong to them have
	// the id in their path, so they are paired through it.
	parents := renamed(a, b)
	for i := range a.Sections {
		sec := &a.Sections[i]
		at(parents.key(sec)).a = sec
	}
	for i := range b.Sections {
		sec := &b.Sections[i]
		p := at(sec.Path)
		p.b, p.aError = sec, a.Errors[parents.before(sec)]
	}
	for _, p := range pairs {
		if p.b == nil {
			p.bError = b.Errors[parents.key(p.a)]
		}
	}
	any := func(p *pair) *Section {
		if p.b != nil {
			return p.b
		}
		return p.a
	}
	sort.SliceStable(paths, func(i, j int) bool {
		x, y := any(pairs[paths[i]]), any(pairs[paths[j]])
		if mx, my := strings.Join(x.Menu, "\x1f"), strings.Join(y.Menu, "\x1f"); mx != my {
			return mx < my
		}
		return x.Path < y.Path
	})
	for _, path := range paths {
		p := pairs[path]
		sec := any(p)
		// Not read is not the same as not there.
		if why := p.aError; p.a == nil && why != "" {
			d.Skipped = append(d.Skipped, Skipped{sec.Menu, sec.Title, "could not be read for the older snapshot: " + why})
			continue
		}
		if why := p.bError; p.b == nil && why != "" {
			d.Skipped = append(d.Skipped, Skipped{sec.Menu, sec.Title, "could not be read for the newer one: " + why})
			continue
		}
		d.Changes = append(d.Changes, compareSections(p.a, p.b)...)
	}
	return d
}

// idMap: source section -> id of an entry in a -> its id in b, and the other way round.
type idMap struct{ toB, toA map[string]map[string]string }

func renamed(a, b *Snapshot) idMap {
	m := idMap{toB: map[string]map[string]string{}, toA: map[string]map[string]string{}}
	for _, sec := range slices.Concat(a.Sections, b.Sections) {
		n := sec.Nested
		if n == nil || m.toB[n.Source] != nil {
			continue
		}
		toB, toA := map[string]string{}, map[string]string{}
		ea, eb := entriesOf(a.section(n.Source)), entriesOf(b.section(n.Source))
		for i, j := range match(ea, eb).toB {
			if j >= 0 {
				toB[ea[i].id], toA[eb[j].id] = eb[j].id, ea[i].id
			}
		}
		m.toB[n.Source], m.toA[n.Source] = toB, toA
	}
	return m
}

// key is the path a section of a has in b.
func (m idMap) key(sec *Section) string {
	n := sec.Nested
	if n == nil {
		return sec.Path
	}
	if id, ok := m.toB[n.Source][n.Entry]; ok {
		return n.path(id)
	}
	return "gone " + sec.Path // another entry may have its id now
}

// before is the path a section of b has in a.
func (m idMap) before(sec *Section) string {
	if n := sec.Nested; n != nil {
		return n.path(m.toA[n.Source][n.Entry])
	}
	return sec.Path
}

func (n *Nested) path(id string) string {
	return paramRe.ReplaceAllLiteralString(n.Template, url.PathEscape(id))
}

func compareSections(a, b *Section) []Change {
	sec := b
	if sec == nil {
		sec = a
	}
	base := Change{Menu: sec.Menu, Path: sec.Path, Section: sec.Title, fromSec: a, toSec: b}
	if sec.Nested != nil {
		base.Section += " of " + sec.Nested.Label
	}
	// A list that is not there is like an empty one; settings that are not there are one change.
	if (a == nil || b == nil) && sec.Kind == config.Single {
		c := base
		c.Kind = Added
		if b == nil {
			c.Kind = Removed
		}
		return []Change{c}
	}

	ea, eb := entriesOf(a), entriesOf(b)
	m := match(ea, eb)
	var out []Change
	for i, e := range ea {
		if m.toB[i] >= 0 {
			continue
		}
		c := base
		c.Kind, c.Item, c.entry, c.order, c.Before = Removed, e.label, e.data, i, summary(a, e.data)
		out = append(out, c)
	}
	last, moved := -1, false
	for i, e := range ea {
		j := m.toB[i]
		if j < 0 {
			continue
		}
		moved = moved || j < last
		last = max(last, j)
		fields := base
		fields.Item, fields.itemID, fields.order = eb[j].label, eb[j].id, j
		if e.label != e.id && e.label != eb[j].label {
			fields.Item = e.label // the name itself is among the changes
		}
		out = append(out, compareFields(fields, a, b, e.data, eb[j].data)...)
	}
	for j, e := range eb {
		if m.toA[j] >= 0 {
			continue
		}
		c := base
		c.Kind, c.Item, c.itemID, c.entry, c.order, c.After = Added, e.label, e.id, e.data, j, summary(b, e.data)
		out = append(out, c)
	}
	if moved {
		c := base
		c.Kind, c.Before, c.After = Reordered, order(ea), order(eb)
		out = append(out, c)
	}
	return out
}

// order is the names, one in a line: a name may have commas in it.
func order(list []entry) string {
	names := make([]string, 0, len(list))
	for _, e := range list {
		names = append(names, e.label)
	}
	return strings.Join(names, "\n")
}

type matches struct{ toA, toB []int }

// UCI names anonymous sections after their position and a hash of what is in them ("cfg0592bd"):
// such a name changes when the entry, or one before it, does.
var unstableID = regexp.MustCompile(`^(cfg[0-9a-f]{6})?$`)

func match(a, b []entry) matches {
	m := matches{toA: make([]int, len(b)), toB: make([]int, len(a))}
	for i := range m.toB {
		m.toB[i] = -1
	}
	for j := range m.toA {
		m.toA[j] = -1
	}
	link := func(i, j int) { m.toB[i], m.toA[j] = j, i }
	each := func(f func(i, j int) bool) {
		for i := range a {
			for j := range b {
				if m.toB[i] < 0 && m.toA[j] < 0 && f(i, j) {
					link(i, j)
				}
			}
		}
	}
	each(func(i, j int) bool {
		return a[i].id == b[j].id && (a[i].id != "" || a[i].data["id"] == nil && len(a) == 1 && len(b) == 1)
	})
	each(func(i, j int) bool { return likeness(a[i].data, b[j].data) == 1 })

	// The same name, when only one entry on each side has it.
	count := func(list []entry, taken []int) map[string]int {
		n := map[string]int{}
		for i, e := range list {
			if taken[i] < 0 && e.label != e.id {
				n[e.label]++
			}
		}
		return n
	}
	na, nb := count(a, m.toB), count(b, m.toA)
	each(func(i, j int) bool { return a[i].label == b[j].label && na[a[i].label] == 1 && nb[b[j].label] == 1 })

	// Changed entries whose id changed with them: the most alike, when they are mostly the same.
	type cand struct {
		i, j int
		like float64
	}
	var cands []cand
	for i := range a {
		for j := range b {
			if m.toB[i] < 0 && m.toA[j] < 0 && unstableID.MatchString(a[i].id) && unstableID.MatchString(b[j].id) {
				if l := likeness(a[i].data, b[j].data); l >= 0.6 {
					cands = append(cands, cand{i, j, l})
				}
			}
		}
	}
	sort.SliceStable(cands, func(x, y int) bool { return cands[x].like > cands[y].like })
	for _, c := range cands {
		if m.toB[c.i] < 0 && m.toA[c.j] < 0 {
			link(c.i, c.j)
		}
	}
	return m
}

// likeness: the share of fields with the same value.
func likeness(a, b map[string]any) float64 {
	eq, n := 0, 0
	for k, v := range a {
		if k == "id" || isEmpty(v) && isEmpty(b[k]) {
			continue
		}
		n++
		if same(v, b[k]) {
			eq++
		}
	}
	for k, v := range b {
		if _, seen := a[k]; !seen && k != "id" && !isEmpty(v) {
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return float64(eq) / float64(n)
}

// compareFields goes into nested objects; a list of values is one value.
func compareFields(base Change, sa, sb *Section, a, b map[string]any) []Change {
	var out []Change
	var walk func(prefix, top string, a, b map[string]any)
	walk = func(prefix, top string, a, b map[string]any) {
		keys := make([]string, 0, len(a)+len(b))
		for k := range a {
			keys = append(keys, k)
		}
		for k := range b {
			if _, dup := a[k]; !dup {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			if prefix == "" && k == "id" || same(a[k], b[k]) {
				continue
			}
			t := top
			if t == "" {
				t = k
			}
			oa, okA := a[k].(map[string]any)
			ob, okB := b[k].(map[string]any)
			if okA && okB && !isHidden(oa) && !isHidden(ob) {
				walk(prefix+k+".", t, oa, ob)
				continue
			}
			c := base
			c.Field, c.topKey, c.before, c.partial = prefix+k, t, a[k], hasHidden(a[k])
			c.Label = sb.label(t)
			if c.Label == t {
				c.Label = sa.label(t)
			}
			if prefix != "" {
				c.Label += " / " + k
			}
			c.Secret = sa.secret(k) || sb.secret(k) || sb.secret(t)
			c.Before, c.After = shown(sa, a[k], c.Secret), shown(sb, b[k], c.Secret)
			switch {
			case isEmpty(a[k]):
				c.Kind = Added
				// Putting back "not set" means clearing the field, the way the settings pages do it.
				if _, list := b[k].([]any); list {
					c.before = []any{}
				} else {
					c.before = ""
				}
			case isEmpty(b[k]):
				c.Kind = Removed
			default:
				c.Kind = Changed
			}
			out = append(out, c)
		}
	}
	walk("", "", a, b)
	return out
}

func shown(s *Section, v any, secret bool) string {
	if isEmpty(v) {
		return ""
	}
	if secret && hides(v) {
		return masked
	}
	return text(redact(v, s.secret, masked))
}

// summary describes a whole entry: "Name: ssh, External port: 22".
func summary(s *Section, e map[string]any) string {
	keys := make([]string, 0, len(e))
	for k, v := range e {
		if k != "id" && !strings.HasPrefix(k, ".") && !isEmpty(v) && !s.readOnly(k) {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		ni, nj := keys[i] == "name", keys[j] == "name"
		if ni != nj {
			return ni
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, s.label(k)+": "+shown(s, e[k], s.secret(k)))
	}
	return strings.Join(parts, ", ")
}
