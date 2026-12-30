package desktop

import (
	"testing"
	"time"
)

func TestAim(t *testing.T) {
	now := time.Now()
	old, just := now.Add(-time.Hour), now.Add(-3*time.Second)
	for want, list := range map[string][]shown{
		"/alerts":    {{"/devices/a", old}, {"/devices/b", old}},
		"/devices/b": {{"/devices/a", old}, {"/devices/b", just}},
		"/devices/a": {{"/devices/a", old}, {"/devices/a", old}},
	} {
		if got := aim(list, now); got != want {
			t.Errorf("%v: %s", list, got)
		}
	}
	if got := aim(nil, now); got != "/alerts" {
		t.Error(got)
	}
}

func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"abc", 3, "abc"}, {"abcd", 3, "ab…"}, {"привет", 6, "привет"}, {"привет", 5, "прив…"}, {"a🙂b", 4, "a🙂b"}, {"a🙂bc", 4, "a🙂…"}, {"ab🙂c", 4, "ab…"}, {"", 3, ""}} {
		if got := cut(c.in, c.n); got != c.want {
			t.Errorf("%q to %d: %q", c.in, c.n, got)
		}
	}
}

func TestVariant(t *testing.T) {
	for in, want := range map[string]string{
		"Office":           `'Office'`,
		`a'b\c`:            `'a\'b\\c'`,
		"one\ntwo\x00\x07": `'one\ntwo\u0007'`,
		"Київ \"x\"":       `'Київ "x"'`,
	} {
		if got := quoted(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	for in, want := range map[string]uint64{"(uint32 7, 'default')": 7, "(uint32 4294967295,)": 4294967295, "('uint32',)": 0, "": 0} {
		if got := number(in); got != want {
			t.Errorf("%s: %d", in, got)
		}
	}
}
