package server

import "testing"

func TestCleanHost(t *testing.T) {
	for in, want := range map[string]string{
		" 8.8.8.8 ": "8.8.8.8", "example.com": "example.com", "https://example.com:8443/a?b": "example.com",
		"[2001:db8::1]": "2001:db8::1", "::1": "::1", "router_1.lan": "router_1.lan", "http://[2001:db8::1]/": "2001:db8::1",
	} {
		if got, ok := cleanHost(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "-f", "--help", "a b", "a;reboot", "$(reboot)", "a|b", "a\nb", "`x`", "https://", "a/b"} {
		if got, ok := cleanHost(in); ok {
			t.Errorf("%q is taken as %q", in, got)
		}
	}
}

func TestPackageID(t *testing.T) {
	for _, id := range []string{"iperf3", "tlt_custom_pkg_wireguard", "libstdcpp6", "g++", "hs_theme_bus", "a.b-c"} {
		if !packageID.MatchString(id) {
			t.Errorf("%q is refused", id)
		}
	}
	for _, id := range []string{"", "../x", "-rf", "a b", "a;b", "a/b"} {
		if packageID.MatchString(id) {
			t.Errorf("%q is taken", id)
		}
	}
}
