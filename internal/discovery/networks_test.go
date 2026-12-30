package discovery

import (
	"slices"
	"testing"
)

func TestAddresses(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want []string
	}{
		{nil, nil},
		{[]string{"10.1.2.3/30"}, []string{"10.1.2.1", "10.1.2.2"}},
		{[]string{"10.1.2.2/31", " 10.1.2.9 ", "10.1.2.3"}, []string{"10.1.2.2", "10.1.2.3", "10.1.2.9"}},
		{[]string{"255.255.255.255/32"}, []string{"255.255.255.255"}},
	} {
		if got, err := Addresses(c.in); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%q: %q %v", c.in, got, err)
		}
	}
	for in, n := range map[string]int{"10.0.4.0/22": 1022, "10.0.0.0/24": 254, "255.255.255.0/24": 254} {
		if got, err := Addresses([]string{in}); err != nil || len(got) != n {
			t.Errorf("%s: %d %v", in, len(got), err)
		}
	}
	for _, bad := range [][]string{{"10.0.0.0/21"}, {"router.lan"}, {"fd00::/64"}, {"fd00::1"}, {""},
		{"10.0.0.0/22", "10.0.4.0/22", "10.0.8.0/22", "10.0.12.0/22", "10.0.16.0/24"}} {
		if got, err := Addresses(bad); err == nil {
			t.Errorf("%q: %d addresses", bad, len(got))
		}
	}
	// The same network twice counts once.
	if _, err := Addresses([]string{"10.0.0.0/22", "10.0.0.0/22", "10.0.4.0/22", "10.0.8.0/22", "10.0.12.0/22"}); err != nil {
		t.Error(err)
	}
}
