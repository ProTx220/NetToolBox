package discovery

import (
	"fmt"
	"net/netip"
	"strings"
)

const (
	biggest = 22   // the largest network asked address by address: 1022 of them
	mostOf  = 4096 // addresses in one search
)

// Addresses writes networks out address by address, for those the broadcast does not reach. An entry is a
// network ("10.20.0.0/24") or one address.
func Addresses(networks []string) ([]string, error) {
	var out []string
	seen := map[netip.Addr]bool{}
	add := func(a netip.Addr) {
		if !seen[a] {
			seen[a] = true
			out = append(out, a.String())
		}
	}
	for _, n := range networks {
		n = strings.TrimSpace(n)
		if a, err := netip.ParseAddr(n); err == nil && a.Is4() {
			add(a)
			continue
		}
		p, err := netip.ParsePrefix(n)
		if err != nil || !p.Addr().Is4() {
			return nil, fmt.Errorf("%q is not an IPv4 network like 10.20.0.0/24", n)
		}
		if p.Bits() < biggest {
			return nil, fmt.Errorf("%s is too large: up to /%d at once", n, biggest)
		}
		p = p.Masked()
		for a := p.Addr(); p.Contains(a); a = a.Next() {
			if p.Bits() < 31 && (a == p.Addr() || !p.Contains(a.Next())) {
				continue // of the network itself and the broadcast
			}
			add(a)
		}
	}
	if len(out) > mostOf {
		return nil, fmt.Errorf("these are %d addresses, and a search asks at most %d", len(out), mostOf)
	}
	return out, nil
}
