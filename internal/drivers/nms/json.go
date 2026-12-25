// Package nms holds what the drivers of controllers (UniFi, UISP) share: reading answers nobody promised
// the shape of, and keeping one answer for the many devices it is about.
package nms

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Controllers write the same field as a number on one device and as text on another, and a table that is empty
// on one model may be an object on the next. A field nobody can read is left out; it must not cost the
// whole list, so these types never fail.

type Num struct {
	V  float64
	OK bool
}

func (n *Num) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseFloat(strings.TrimSpace(strings.Trim(string(b), `"`)), 64)
	*n = Num{v, err == nil}
	return nil
}

// Ptr is nil when the device does not say.
func (n Num) Ptr() *float64 {
	if !n.OK {
		return nil
	}
	v := n.V
	return &v
}

func (n Num) Count() uint64 {
	if n.V < 0 {
		return 0
	}
	return uint64(n.V)
}

type Flag bool

func (f *Flag) UnmarshalJSON(b []byte) error {
	switch strings.Trim(string(b), `"`) {
	case "true", "1":
		*f = true
	default:
		*f = false
	}
	return nil
}

type Text string

func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = Text(strings.TrimSpace(s))
	} else if len(b) > 0 && b[0] != '{' && b[0] != '[' {
		*t = Text(b)
	}
	return nil
}

// List skips the entries it cannot read.
type List[T any] []T

func (l *List[T]) UnmarshalJSON(b []byte) error {
	*l = nil
	var raw []json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	if raw != nil {
		*l = List[T]{} // empty, and not something else
	}
	for _, r := range raw {
		var v T
		if json.Unmarshal(r, &v) == nil {
			*l = append(*l, v)
		}
	}
	return nil
}

// Object reads nothing when the field is something else.
type Object[T any] struct{ V T }

func (o *Object[T]) UnmarshalJSON(b []byte) error {
	var v T
	if json.Unmarshal(b, &v) == nil {
		o.V = v
	}
	return nil
}
