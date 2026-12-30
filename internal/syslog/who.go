package syslog

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/inventory"
)

// index says which device a message comes from.
type index struct {
	main   map[netip.Addr][]string // the address a device is reached at
	other  map[netip.Addr][]string // the addresses of its interfaces
	mac    map[string][]string
	host   map[string][]string
	name   map[string]string // what each device calls itself
	parent map[string]string
}

// find goes by the MAC when there is one, then by the address, then by the name. Several devices behind
// one address (NAT) are told apart by their names. several: they could not be.
func (x *index) find(m message) (id string, several bool) {
	if l := x.mac[m.mac]; m.mac != "" && len(l) == 1 {
		return l[0], false
	}
	named := x.host[strings.ToLower(m.host)]
	if m.host == "" {
		named = nil
	}
	if len(named) == 0 && strings.Contains(m.rest, " ") && m.header { // a name with spaces
		for h, l := range x.host {
			if strings.Contains(h, " ") && len(m.rest) > len(h) && strings.EqualFold(m.rest[:len(h)], h) && m.rest[len(h)] == ' ' {
				named = append(named, slices.DeleteFunc(slices.Clone(l), func(id string) bool { return slices.Contains(named, id) })...)
			}
		}
	}
	here := x.main[m.from]
	if len(here) == 0 {
		here = x.other[m.from]
	}
	if len(here) == 1 {
		if len(named) == 1 && len(x.main[m.from]) == 1 {
			return named[0], false // behind the router that has this address
		}
		return here[0], false
	}
	if both := slices.DeleteFunc(slices.Clone(named), func(id string) bool { return !slices.Contains(here, id) }); len(both) == 1 {
		return both[0], false
	}
	// A console and the gateway in it have the same address, and the messages are those of the gateway.
	if len(here) == 2 {
		if x.parent[here[0]] == here[1] {
			return here[0], false
		}
		if x.parent[here[1]] == here[0] {
			return here[1], false
		}
	}
	if len(named) == 1 {
		return named[0], false
	}
	return "", len(here) > 1 || len(named) > 1
}

func hostOf(d inventory.Device) string {
	h := d.Host
	if _, after, ok := strings.Cut(h, "://"); ok {
		h, _, _ = strings.Cut(after, "/")
	}
	if a, _, err := net.SplitHostPort(h); err == nil {
		h = a
	}
	return strings.Trim(h, "[]")
}

func bare(mac string) string {
	return strings.ToLower(strings.NewReplacer(":", "", "-", "", ".", "").Replace(mac))
}

// look learns again who has which address and name.
func (s *Service) look() {
	list := s.Store.List()
	x := index{map[netip.Addr][]string{}, map[netip.Addr][]string{}, map[string][]string{}, map[string][]string{}, map[string]string{}, map[string]string{}}
	devices := map[string]inventory.Device{}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range list {
		devices[d.ID], x.parent[d.ID] = d, d.Parent
		put := func(m map[netip.Addr][]string, text string) {
			if p, err := netip.ParsePrefix(text); err == nil {
				text = p.Addr().String()
			}
			if a, err := netip.ParseAddr(text); err == nil && !a.IsUnspecified() {
				if a = a.Unmap().WithZone(""); !slices.Contains(m[a], d.ID) {
					m[a] = append(m[a], d.ID)
				}
			}
		}
		word := func(m map[string][]string, k string) {
			if k != "" && !slices.Contains(m[k], d.ID) {
				m[k] = append(m[k], d.ID)
			}
		}
		sn := s.Monitor.Last(d.ID)
		if d.Parent == "" || sn.Facts == nil || sn.Facts.Address == "" { // Host of a managed one says where it was once
			put(x.main, hostOf(d))
			for _, a := range s.names[hostOf(d)] {
				put(x.main, a.String())
			}
		}
		if f := sn.Facts; f != nil {
			put(x.main, f.Address)
			word(x.mac, bare(f.MAC))
			word(x.host, strings.ToLower(f.Hostname))
			x.name[d.ID] = f.Hostname
		}
		word(x.host, strings.ToLower(d.Name))
		if x.name[d.ID] == "" {
			x.name[d.ID] = d.Name
		}
		for _, i := range sn.Interfaces {
			for _, a := range i.Addrs {
				put(x.other, a)
			}
		}
	}
	s.who, s.devices = x, devices
	for id := range s.heard {
		if _, ok := devices[id]; !ok {
			delete(s.heard, id)
		}
	}
	for _, of := range s.strikes {
		for id := range of {
			if _, ok := devices[id]; !ok {
				delete(of, id)
			}
		}
	}
	for key, o := range s.others { // added by now, or quiet for a day
		a, err := netip.ParseAddr(o.Address)
		if err == nil && o.Why == "" && len(x.main[a]) == 1 || s.now().Sub(o.Last) > 24*time.Hour {
			delete(s.others, key)
		}
	}
}

// resolve asks DNS for the addresses of devices that were added by name.
func (s *Service) resolve(ctx context.Context) {
	next := map[string][]netip.Addr{}
	for _, d := range s.Store.List() {
		h := hostOf(d)
		if _, err := netip.ParseAddr(h); err == nil || h == "" || d.Parent != "" || next[h] != nil {
			continue
		}
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		l, err := net.DefaultResolver.LookupNetIP(c, "ip", h)
		cancel()
		if err != nil {
			s.mu.Lock()
			l = s.names[h] // what was known before
			s.mu.Unlock()
		}
		if l != nil {
			next[h] = l
		}
	}
	s.mu.Lock()
	s.names = next
	s.mu.Unlock()
}
