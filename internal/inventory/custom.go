package inventory

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nettoolbox/internal/driver"
)

// Group is a part of a site: a floor, a rack, the customers of a mast. Two sites may have one of the same
// name, and they are not the same group.
type Group struct {
	Site string `json:"site"`
	Name string `json:"name"`
}

func (d Device) in(groups []Group) bool {
	return d.Group != "" && slices.Contains(groups, Group{d.Site, d.Group})
}

// At: the device belongs to one of these sites or groups.
func (d Device) At(sites []string, groups []Group) bool {
	return slices.Contains(sites, d.Site) || d.in(groups)
}

// Field is something people want to know about every device that no device tells: a contract, a phone number,
// the day the warranty ends. The values are kept with the devices, by the id of the field.
type Field struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"` // text, number, date, choice, yes, link
	Options []string `json:"options,omitempty"`
	Column  bool     `json:"column,omitempty"` // shown in the list of devices
}

const (
	maxFields    = 50
	maxFieldName = 40
	maxOptions   = 100
	maxValue     = 500
)

var ErrNoField = errors.New("there is no such field any more")

var numberRe = regexp.MustCompile(`^[+-]?\d+([.,]\d+)?$`)

// clean puts a value into the one form it is kept in, or tells what is wrong with it. "" is no value.
func (f Field) clean(v string) (string, error) {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, v))
	if v == "" {
		return "", nil
	}
	if utf8.RuneCountInString(v) > maxValue {
		return "", fmt.Errorf("%s: longer than %d characters", f.Name, maxValue)
	}
	switch f.Type {
	case "number":
		if !numberRe.MatchString(v) {
			return "", fmt.Errorf("%s: “%s” is not a number", f.Name, v)
		}
		return strings.TrimPrefix(strings.Replace(v, ",", ".", 1), "+"), nil
	case "date":
		for _, form := range []string{time.DateOnly, "2.1.2006"} { // the second is how a spreadsheet here writes it back
			if t, err := time.Parse(form, v); err == nil {
				return t.Format(time.DateOnly), nil
			}
		}
		return "", fmt.Errorf("%s: “%s” is not a date like 2027-01-31", f.Name, v)
	case "choice":
		if i := slices.IndexFunc(f.Options, func(o string) bool { return strings.EqualFold(o, v) }); i >= 0 {
			return f.Options[i], nil
		}
		return "", fmt.Errorf("%s: “%s” is not one of %s", f.Name, v, strings.Join(f.Options, ", "))
	case "yes":
		on, ok := parseBool(v)
		if !ok {
			return "", fmt.Errorf("%s: “%s” is neither yes nor no", f.Name, v)
		}
		if on {
			return "yes", nil
		}
		return "no", nil
	case "link":
		// Only pages: the browser would run a javascript: link.
		if u, err := url.Parse(v); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return "", fmt.Errorf("%s: “%s” is not an address that begins with http:// or https://", f.Name, v)
		}
	}
	return v, nil
}

// Names a field cannot have: a table of devices has a column of that name already.
var takenNames = []string{"State", "Model", "Firmware", "Serial", "MAC", "Host name", "Operator", "IMEI", "ICCID"}

func (f *Field) check() error {
	f.Name = strings.Join(strings.Fields(f.Name), " ")
	key := strings.ToLower(f.Name)
	_, known := columnNames[key]
	known = known || slices.ContainsFunc(takenNames, func(n string) bool { return strings.EqualFold(n, key) })
	for _, info := range driver.All() {
		for _, x := range info.Fields {
			known = known || strings.EqualFold(x.Key, key) || strings.EqualFold(x.Label, key)
		}
	}
	switch {
	case f.Name == "":
		return errors.New("give the field a name")
	case utf8.RuneCountInString(f.Name) > maxFieldName:
		return fmt.Errorf("the name is longer than %d characters", maxFieldName)
	case strings.ContainsAny(f.Name, "{}"):
		return errors.New("the name cannot have braces in it")
	case known:
		return fmt.Errorf("every device has “%s” already; choose another name", f.Name)
	}
	if f.Type != "choice" {
		f.Options = nil
	}
	switch f.Type {
	case "text", "number", "date", "yes", "link":
	case "choice":
		var out []string
		for _, o := range f.Options {
			o = strings.Join(strings.Fields(o), " ")
			if o != "" && !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, o) }) {
				out = append(out, o)
			}
			if utf8.RuneCountInString(o) > maxValue {
				return fmt.Errorf("a choice is longer than %d characters", maxValue)
			}
		}
		if len(out) == 0 {
			return errors.New("write down what there is to choose from")
		}
		if len(out) > maxOptions {
			return fmt.Errorf("more than %d choices", maxOptions)
		}
		f.Options = out
	default:
		return errors.New("choose what kind of field it is")
	}
	return nil
}

// Fields are those of the administrator, in the order they are shown in.
func (s *Store) Fields() []Field {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Field{}, s.fields...)
}

// FieldUse counts the devices that have a value, by the id of the field.
func (s *Store) FieldUse() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]int{}
	for _, d := range s.devices {
		for id := range d.Fields {
			out[id]++
		}
	}
	return out
}

// SaveField adds a field, or with an id changes one. The values there are have to fit what it becomes.
func (s *Store) SaveField(f Field) (Field, error) {
	if err := f.check(); err != nil {
		return f, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.fields, func(o Field) bool { return o.ID != f.ID && strings.EqualFold(o.Name, f.Name) }) {
		return f, fmt.Errorf("there is a field “%s” already", f.Name)
	}
	fields, devices := slices.Clone(s.fields), s.devices
	if f.ID == "" {
		if len(fields) >= maxFields {
			return f, fmt.Errorf("more than %d fields", maxFields)
		}
		id, err := newID()
		if err != nil {
			return f, err
		}
		f.ID = id
		fields = append(fields, f)
	} else {
		at := slices.IndexFunc(fields, func(o Field) bool { return o.ID == f.ID })
		if at < 0 {
			return f, ErrNoField
		}
		fields[at] = f
		devices = slices.Clone(devices)
		var bad []string
		var why error
		for i, d := range devices {
			v, ok := d.Fields[f.ID]
			if !ok {
				continue
			}
			now, err := f.clean(v)
			if err != nil {
				bad, why = append(bad, d.Name), cmp.Or(why, err)
			} else if now != v {
				devices[i].Fields = maps.Clone(d.Fields)
				devices[i].Fields[f.ID] = now
			}
		}
		if len(bad) == 1 {
			return f, fmt.Errorf("the value on %s does not fit: %w", bad[0], why)
		} else if len(bad) > 1 {
			return f, fmt.Errorf("the values on %d devices do not fit. The first is on %s: %w", len(bad), bad[0], why)
		}
	}
	return f, s.commitAll(devices, fields, s.places)
}

// DeleteField removes a field with all its values.
func (s *Store) DeleteField(id string) (Field, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.fields, func(o Field) bool { return o.ID == id })
	if at < 0 {
		return Field{}, ErrNoField
	}
	f := s.fields[at]
	devices := slices.Clone(s.devices)
	for i, d := range devices {
		if _, ok := d.Fields[id]; ok {
			devices[i].Fields = maps.Clone(d.Fields)
			delete(devices[i].Fields, id)
		}
	}
	return f, s.commitAll(devices, slices.Delete(slices.Clone(s.fields), at, at+1), s.places)
}

// OrderFields puts the fields in the order of these ids. Fields it does not name come after them.
func (s *Store) OrderFields(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	place := func(f Field) int {
		if i := slices.Index(ids, f.ID); i >= 0 {
			return i
		}
		return len(ids)
	}
	fields := slices.Clone(s.fields)
	slices.SortStableFunc(fields, func(a, b Field) int { return cmp.Compare(place(a), place(b)) })
	return s.commitAll(s.devices, fields, s.places)
}

// setFields changes the values given in in and leaves the others; "" takes one away.
func (s *Store) setFields(d *Device, in map[string]string) error {
	if len(in) == 0 {
		return nil
	}
	next := maps.Clone(d.Fields)
	if next == nil {
		next = map[string]string{}
	}
	for id := range in {
		if !slices.ContainsFunc(s.fields, func(f Field) bool { return f.ID == id }) {
			return ErrNoField
		}
	}
	for _, f := range s.fields { // in their order, so the same mistake is told every time
		v, ok := in[f.ID]
		if !ok {
			continue
		}
		v, err := f.clean(v)
		if err != nil {
			return err
		}
		if v == "" {
			delete(next, f.ID)
		} else {
			next[f.ID] = v
		}
	}
	d.Fields = next
	return nil
}
