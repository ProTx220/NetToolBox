// Package templates holds how the settings of devices have to be, tells which devices differ from it
// (drift), and brings them back to it.
//
// A template names only what matters: some fields of settings pages and some entries of lists. It is for
// devices of one type, chosen by site, by tag or one by one. The comparing and the changing are those of
// package snapshots.
package templates

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/snapshots"
)

const (
	maxSections = 100
	maxEntries  = 1000
	maxName     = 60
)

type Section struct {
	snapshots.Wanted
	// Fields describe the values, as the device the template was made from does: it is edited without one.
	Fields []config.Field `json:"fields"`
}

// Scope is which devices a template is for: all of its type, or those of these sites and groups, with
// these tags, and these ones.
type Scope struct {
	All     bool              `json:"all,omitempty"`
	Sites   []string          `json:"sites,omitempty"`
	Groups  []inventory.Group `json:"groups,omitempty"`
	Tags    []string          `json:"tags,omitempty"`
	Devices []string          `json:"devices,omitempty"`
}

type Template struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Scope
	Watch    bool      `json:"watch"` // checked by the schedule, and a difference is an alert
	Sections []Section `json:"sections"`
	Rev      int       `json:"rev"` // grows with every change
	By       string    `json:"by,omitempty"`
	Changed  time.Time `json:"changed"`
}

func (t *Template) covers(d inventory.Device) bool {
	if d.Driver != t.Driver {
		return false
	}
	return t.All || d.Site != "" && slices.Contains(t.Sites, d.Site) || d.At(nil, t.Groups) || slices.Contains(t.Devices, d.ID) ||
		slices.ContainsFunc(t.Tags, func(tag string) bool {
			return slices.ContainsFunc(d.Tags, func(x string) bool { return strings.EqualFold(x, tag) })
		})
}

func (t *Template) clone() *Template {
	c := *t
	return &c // the sections are never changed in place
}

// check puts a template in order, or tells what is wrong with it.
func (t *Template) check(own inventory.Filler) error {
	t.Name = strings.Join(strings.Fields(t.Name), " ")
	switch {
	case t.Name == "":
		return errors.New("give the template a name")
	case utf8.RuneCountInString(t.Name) > maxName:
		return fmt.Errorf("the name is longer than %d characters", maxName)
	case !slices.ContainsFunc(driver.All(), func(i driver.Info) bool { return i.ID == t.Driver }):
		return errors.New("choose what devices it is for")
	case len(t.Sections) == 0:
		return errors.New("add the settings the template is about")
	case len(t.Sections) > maxSections:
		return errors.New("the template has too many sections")
	case !t.All && len(t.Sites)+len(t.Groups)+len(t.Tags)+len(t.Devices) == 0:
		return errors.New("choose which devices the template is for")
	}
	if t.All {
		t.Scope = Scope{All: true}
	}
	seen := map[string]bool{}
	for i := range t.Sections {
		s := &t.Sections[i]
		fail := func(format string, a ...any) error {
			return fmt.Errorf("%s: %s", strings.Join(append(slices.Clone(s.Menu), s.Title), " / "), fmt.Sprintf(format, a...))
		}
		if !strings.HasPrefix(s.Path, "/") || strings.ContainsAny(s.Path, "{}?#") || strings.Contains(s.Path, "..") || len(s.Menu) == 0 {
			return errors.New("the template is damaged")
		}
		if seen[s.Path] {
			return fail("it is in the template twice")
		}
		seen[s.Path] = true
		var all []map[string]any
		switch s.Kind {
		case config.Single:
			s.Entries, s.Key, s.Only, s.Ordered = nil, nil, false, false
			if len(s.Values) == 0 {
				return fail("choose what the template says about it")
			}
			all = append(all, s.Values)
		case config.Collection:
			s.Values = nil
			if len(s.Entries) == 0 && !s.Only { // "no entries at all" is something to say
				return fail("add an entry")
			}
			if len(s.Entries) > maxEntries {
				return fail("too many entries")
			}
			known := map[string]bool{}
			for _, e := range s.Entries {
				delete(e, "id") // every device has its own
				if len(e) == 0 {
					return fail("an entry is empty")
				}
				var key []any
				for _, k := range s.Key {
					if e[k] == nil || e[k] == "" {
						return fail("an entry has no %s, by which it is known", s.label(k))
					}
					key = append(key, e[k])
				}
				if len(key) > 0 {
					b, _ := json.Marshal(key)
					if known[string(b)] {
						return fail("two entries have the same %s", s.label(s.Key[0]))
					}
					known[string(b)] = true
				}
			}
			all = append(all, s.Entries...)
		default:
			return errors.New("the template is damaged")
		}
		for _, m := range all {
			if err := eachText(m, own.Check); err != nil {
				return fail("%s", err)
			}
		}
	}
	return nil
}

func (s *Section) label(key string) string {
	for _, f := range s.Fields {
		if f.Key == key && f.Label != "" {
			return strings.ToLower(f.Label)
		}
	}
	return key
}

func eachText(v any, f func(string) error) error {
	switch x := v.(type) {
	case string:
		return f(x)
	case []any:
		for _, e := range x {
			if err := eachText(e, f); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, e := range x {
			if err := eachText(e, f); err != nil {
				return err
			}
		}
	}
	return nil
}

func fill(own inventory.Filler, v any, d inventory.Device) (any, error) {
	switch x := v.(type) {
	case string:
		return own.Fill(d, x, nil)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			var err error
			if out[i], err = fill(own, e, d); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			var err error
			if out[k], err = fill(own, e, d); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}

// wanted is what the template asks of this very device.
func (t *Template) wanted(own inventory.Filler, d inventory.Device) ([]snapshots.Wanted, error) {
	out := make([]snapshots.Wanted, 0, len(t.Sections))
	for i := range t.Sections {
		w := t.Sections[i].Wanted
		if w.Values != nil {
			v, err := fill(own, w.Values, d)
			if err != nil {
				return nil, err
			}
			w.Values = v.(map[string]any)
		}
		entries := make([]map[string]any, 0, len(w.Entries))
		for _, e := range w.Entries {
			v, err := fill(own, e, d)
			if err != nil {
				return nil, err
			}
			entries = append(entries, v.(map[string]any))
		}
		w.Entries = entries
		out = append(out, w)
	}
	return out, nil
}

// login keeps the account NetToolBox itself uses from being changed or removed: it would be locked out.
func login(d inventory.Device) func(path string, entry map[string]any) string {
	name, _ := d.Config["username"].(string)
	if name == "" {
		name = "admin" // what the drivers take then
	}
	return func(path string, entry map[string]any) string {
		accounts := slices.ContainsFunc(strings.Split(path, "/"), func(p string) bool { return p == "user" || p == "users" })
		if !accounts || entry["name"] != name && entry["username"] != name {
			return ""
		}
		return "NetToolBox signs in with it; change it on the device"
	}
}
