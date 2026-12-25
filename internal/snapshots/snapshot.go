// Package snapshots keeps copies of a device's whole configuration and tells what changed between two
// of them, or between one and the device now; chosen differences can be put back.
//
// It only needs driver.Configurable, so it works for every device whose settings have generated pages.
// "Snapshot" here is always a configuration snapshot; model.Snapshot is what the monitor saw last.
package snapshots

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"nettoolbox/internal/config"
)

// Section is one settings section as it was read, with what is needed to show and compare it later
// without the device.
type Section struct {
	Path        string            `json:"path"`             // as read; params filled in
	Nested      *Nested           `json:"nested,omitempty"` // it belongs to an entry of another section
	Menu        []string          `json:"menu"`
	Title       string            `json:"title"`
	Kind        config.Kind       `json:"kind"`
	Methods     []string          `json:"methods,omitempty"`
	ItemPath    string            `json:"itemPath,omitempty"`
	ItemMethods []string          `json:"itemMethods,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`   // field -> label
	ReadOnly    []string          `json:"readOnly,omitempty"` // fields the device sets itself
	Secret      []string          `json:"secret,omitempty"`   // fields that hold passwords or keys
	Data        any               `json:"data"`
}

// Nested: the peers of a tunnel, the requests of a Modbus server.
type Nested struct {
	Template string `json:"template"` // "/wireguard/{id}/peers/config"
	Source   string `json:"source"`   // "/wireguard/config"
	Entry    string `json:"entry"`    // id of the entry there
	Label    string `json:"label"`
}

// Meta is what the list of snapshots shows.
type Meta struct {
	ID         string    `json:"id"`
	Taken      time.Time `json:"taken"`
	Device     string    `json:"device,omitempty"`
	Address    string    `json:"address,omitempty"`
	Model      string    `json:"model,omitempty"`
	Firmware   string    `json:"firmware,omitempty"`
	Note       string    `json:"note,omitempty"`
	Imported   bool      `json:"imported,omitempty"`
	Sections   int       `json:"sections"`
	Unreadable int       `json:"unreadable,omitempty"`
	// Changes since the snapshot before this one (Prev) when it was saved.
	Prev    string `json:"prev,omitempty"`
	Changes *int   `json:"changes,omitempty"`
	Auto    bool   `json:"auto,omitempty"` // kept by the schedule, which also removes old ones
}

type Snapshot struct {
	Meta     Meta              `json:"meta"`
	Sections []Section         `json:"sections"`
	Missing  []string          `json:"missing,omitempty"` // paths of packages the device does not have
	Errors   map[string]string `json:"errors,omitempty"`  // path -> why it could not be read
}

func (s *Snapshot) section(path string) *Section {
	for i := range s.Sections {
		if s.Sections[i].Path == path {
			return &s.Sections[i]
		}
	}
	return nil
}

// --- secrets ---

var (
	secretKey = regexp.MustCompile(`(?i)pass(word|wd|phrase)?([_\d]|$)|pwd|secret|psk|token|community|pincode|pukcode|auth_?code|priv_?key|private_?key|(^|_|app)key$`)
	// Named after a secret, but not one.
	notSecretKey = regexp.MustCompile(`(?i)pub(lic)?_?key|^text_|(:set|:file_size|_set|_length|_lifetime|_history|_size|_path|_identity|_type|_mode|_enabled|_group)$`)
)

func isSecretKey(key string) bool {
	return secretKey.MatchString(key) && !notSecretKey.MatchString(key)
}

const masked = "•••"

// hides: nothing is given away by whether a password is used.
func hides(v any) bool {
	switch x := v.(type) {
	case bool:
		return false
	case string:
		return x != "" && x != "0" && x != "1"
	}
	return !isEmpty(v)
}

// An exported file has this in place of every password and key.
const hiddenKey = "$hidden"

func hidden() any { return map[string]any{hiddenKey: true} }

func isHidden(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) == 1 && m[hiddenKey] == true
}

func hasHidden(v any) bool {
	if isHidden(v) {
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		for _, e := range x {
			if hasHidden(e) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if hasHidden(e) {
				return true
			}
		}
	}
	return false
}

// redact replaces secret values at any depth.
func redact(v any, secret func(key string) bool, with any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if secret(k) && hides(e) {
				out[k] = with
			} else {
				out[k] = redact(e, secret, with)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = redact(e, secret, with)
		}
		return out
	}
	return v
}

func (s *Section) secret(key string) bool {
	if isSecretKey(key) {
		return true
	}
	for _, k := range s.Secret {
		if k == key {
			return true
		}
	}
	return false
}

func (s *Section) readOnly(key string) bool {
	for _, k := range s.ReadOnly {
		if k == key {
			return true
		}
	}
	return key == "id" || strings.Contains(key, ":") // "cafile:file_size": about another field
}

func (s *Section) label(key string) string {
	if l := s.Labels[key]; l != "" {
		return l
	}
	return key
}

// --- files ---

const fileFormat = 1

type file struct {
	Format   int               `json:"nettoolbox-snapshot"`
	Meta     Meta              `json:"meta"`
	Sections []Section         `json:"sections"`
	Missing  []string          `json:"missing,omitempty"`
	Errors   map[string]string `json:"errors,omitempty"`
}

// Export gives a readable file without passwords and keys.
func (s *Snapshot) Export() ([]byte, error) {
	f := file{Format: fileFormat, Meta: s.Meta, Missing: s.Missing, Errors: s.Errors}
	f.Meta.ID, f.Meta.Prev, f.Meta.Changes = "", "", nil
	for _, sec := range s.Sections {
		sec.Data = redact(sec.Data, sec.secret, hidden())
		f.Sections = append(f.Sections, sec)
	}
	return json.MarshalIndent(f, "", " ")
}

// Import reads a file made by Export, or a snapshot of TeltoBox.
func Import(b []byte) (*Snapshot, error) {
	var f struct {
		file
		TeltoBox int    `json:"teltobox-snapshot"`
		Name     string `json:"name"`
		Address  string `json:"address"`
		Model    string `json:"model"`
		Firmware string `json:"firmware"`
		Taken    string `json:"taken"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, errors.New("this is not a snapshot file")
	}
	s := &Snapshot{Meta: f.Meta, Sections: f.Sections, Missing: f.Missing, Errors: f.Errors}
	switch {
	case f.Format == fileFormat:
	case f.Format > fileFormat:
		return nil, errors.New("this snapshot was made by a newer version of NetToolBox")
	case f.TeltoBox == 1:
		s.Meta = Meta{Device: f.Name, Address: f.Address, Model: f.Model, Firmware: f.Firmware}
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} { // TeltoBox writes local time
			if t, err := time.ParseInLocation(layout, f.Taken, time.Local); err == nil {
				s.Meta.Taken = t.UTC()
				break
			}
		}
		for i := range s.Sections {
			sec := &s.Sections[i]
			sec.Kind = config.Single
			if _, list := sec.Data.([]any); list {
				sec.Kind = config.Collection
			}
		}
	default:
		return nil, errors.New("this is not a snapshot file")
	}
	if s.Meta.Taken.IsZero() || len(s.Sections) == 0 {
		return nil, errors.New("the snapshot file is damaged or empty")
	}
	for _, sec := range s.Sections {
		if sec.Path == "" {
			return nil, errors.New("the snapshot file is damaged")
		}
	}
	s.Meta.ID, s.Meta.Prev, s.Meta.Changes, s.Meta.Imported = "", "", nil, true
	s.count()
	return s, nil
}

func (s *Snapshot) count() {
	s.Meta.Sections, s.Meta.Unreadable = len(s.Sections), len(s.Errors)
}

func (s *Snapshot) sort() {
	sort.Slice(s.Sections, func(i, j int) bool {
		a, b := &s.Sections[i], &s.Sections[j]
		if ka, kb := strings.Join(a.Menu, "\x1f"), strings.Join(b.Menu, "\x1f"); ka != kb {
			return ka < kb
		}
		return a.Path < b.Path
	})
}

// --- values ---

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = text(e)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		if isHidden(x) {
			return masked
		}
		b, _ := json.Marshal(x)
		return string(b)
	case float64:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return fmt.Sprint(v)
}

// same compares two values as the device means them: 1 and "1" are the same, a value that is not there
// and an empty one too, and what an exported file hides may be anything.
func same(a, b any) bool {
	if isHidden(a) || isHidden(b) {
		return true
	}
	if isEmpty(a) || isEmpty(b) {
		return isEmpty(a) && isEmpty(b)
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			return false
		}
		for k := range x {
			if !same(x[k], y[k]) {
				return false
			}
		}
		for k := range y {
			if _, seen := x[k]; !seen && !same(nil, y[k]) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !same(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case map[string]any, []any:
		return false
	}
	return text(a) == text(b)
}
