package inventory

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// What a command or a template may hold in place of something a device has of its own: {{name}}, or the name of
// a field of the administrator. RouterOS uses single braces itself.
var fieldRe = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

var known = map[string]func(Device) string{
	"name":  func(d Device) string { return d.Name },
	"site":  func(d Device) string { return d.Site },
	"group": func(d Device) string { return d.Group },
	"host":  func(d Device) string { return d.Host },
}

// Filler puts what is known of a device into texts.
type Filler struct{ fields []Field }

func (s *Store) Filler() Filler { return Filler{s.Fields()} }

func (x Filler) get(name string) func(Device) string {
	if f := known[strings.ToLower(name)]; f != nil {
		return f
	}
	i := slices.IndexFunc(x.fields, func(f Field) bool { return strings.EqualFold(f.Name, name) })
	if i < 0 {
		return nil
	}
	return func(d Device) string { return d.Fields[x.fields[i].ID] }
}

func (x Filler) unknown(name string) error {
	all := []string{"{{name}}", "{{site}}", "{{group}}", "{{host}}"}
	for _, f := range x.fields {
		all = append(all, "{{"+f.Name+"}}")
	}
	n := len(all) - 1
	return fmt.Errorf("there is no field {{%s}}; use %s or %s", name, strings.Join(all[:n], ", "), all[n])
}

// Check refuses a text with a field nobody knows.
func (x Filler) Check(text string) error {
	for _, m := range fieldRe.FindAllStringSubmatch(text, -1) {
		if x.get(m[1]) == nil {
			return x.unknown(m[1])
		}
	}
	return nil
}

// Fill puts what is known of the device in place of the fields. check may refuse a value.
func (x Filler) Fill(d Device, text string, check func(field, value string) error) (string, error) {
	var err error
	out := fieldRe.ReplaceAllStringFunc(text, func(m string) string {
		name := fieldRe.FindStringSubmatch(m)[1]
		if low := strings.ToLower(name); known[low] != nil {
			name = low
		}
		f := x.get(name)
		if f == nil { // renamed or removed since the text was written
			err = x.unknown(name)
			return m
		}
		v := f(d)
		if v == "" {
			err = fmt.Errorf("the device has no %s to put in place of {{%s}}", name, name)
		} else if check != nil {
			if e := check(name, v); e != nil {
				err = e
			}
		}
		return v
	})
	return out, err
}
