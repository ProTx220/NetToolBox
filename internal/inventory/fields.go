package inventory

import (
	"fmt"
	"regexp"
	"strings"
)

// Fields a command or a template may hold: {{name}}. RouterOS uses single braces itself.
var fieldRe = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

var fields = map[string]func(Device) string{
	"name": func(d Device) string { return d.Name },
	"site": func(d Device) string { return d.Site },
	"host": func(d Device) string { return d.Host },
}

// CheckFields refuses a text with a field nobody knows.
func CheckFields(text string) error {
	for _, m := range fieldRe.FindAllStringSubmatch(text, -1) {
		if fields[strings.ToLower(m[1])] == nil {
			return fmt.Errorf("there is no field {{%s}}; use {{name}}, {{site}} or {{host}}", m[1])
		}
	}
	return nil
}

// Fill puts what is known of the device in place of the fields. check may refuse a value.
func (d Device) Fill(text string, check func(field, value string) error) (string, error) {
	var err error
	out := fieldRe.ReplaceAllStringFunc(text, func(m string) string {
		name := strings.ToLower(fieldRe.FindStringSubmatch(m)[1])
		f := fields[name]
		if f == nil {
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
