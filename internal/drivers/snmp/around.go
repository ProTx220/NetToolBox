package snmp

import (
	"cmp"
	"context"
	"net"
	"slices"
	"strconv"
	"strings"

	"nettoolbox/internal/model"
	proto "nettoolbox/internal/snmp"
)

const (
	bridgePort  = "1.3.6.1.2.1.17.4.3.1.2"     // MAC to bridge port
	bridgeState = "1.3.6.1.2.1.17.4.3.1.3"     // 3: learned
	vlanPort    = "1.3.6.1.2.1.17.7.1.2.2.1.2" // the same for each VLAN
	vlanState   = "1.3.6.1.2.1.17.7.1.2.2.1.3"
	portIndex   = "1.3.6.1.2.1.17.1.4.1.2" // bridge port to ifIndex
	arpMAC      = "1.3.6.1.2.1.4.22.1.2"
	arpKind     = "1.3.6.1.2.1.4.22.1.4" // 2: invalid

	lldpLocal     = "1.0.8802.1.1.2.1.3"
	lldpLocalPort = "1.0.8802.1.1.2.1.3.7.1.3" // with .2 the kind and .4 the description
	lldpRemote    = "1.0.8802.1.1.2.1.4.1.1.5"
	lldpRemotes   = "1.0.8802.1.1.2.1.4.1.1"
	lldpAddress   = "1.0.8802.1.1.2.1.4.2.1.3"
	cdpCache      = "1.3.6.1.4.1.9.9.23.1.2.1.1.6"
	cdpCaches     = "1.3.6.1.4.1.9.9.23.1.2.1.1"

	maxHosts = 10000
)

// Clients: who was heard on which port (the MAC table of a switch), and the addresses the device knows (ARP).
func (s *session) Clients(ctx context.Context) ([]model.Client, error) {
	p, err := s.profile(ctx)
	if err != nil {
		return nil, err
	}
	ports, err := s.portList(ctx)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, x := range ports {
		own[x.mac] = true
	}
	name := func(ifIndex string) string {
		if x := ports[ifIndex]; x != nil {
			return x.id
		}
		return ""
	}

	var out []*model.Client
	byMAC := map[string]*model.Client{}
	if p.bridge || p.vbridge {
		toIf, err := s.column(ctx, portIndex, maxPorts)
		if err != nil {
			return nil, err
		}
		tables := [][2]string{{vlanPort, vlanState}}
		if !p.vbridge {
			tables = [][2]string{{bridgePort, bridgeState}}
		}
		for _, t := range tables {
			at, err := s.column(ctx, t[0], maxHosts)
			if err != nil {
				return nil, err
			}
			state, err := s.column(ctx, t[1], maxHosts)
			if err != nil {
				return nil, err
			}
			for _, i := range sorted(at) {
				parts := strings.Split(i, ".")
				if len(parts) < 6 || at[i].Int == 0 {
					continue
				}
				if st := state[i]; st.Exists() && st.Int != 3 {
					continue
				}
				m := mac(octets(parts[len(parts)-6:]))
				if m == "" || own[m] || byMAC[m] != nil {
					continue
				}
				n := strconv.FormatInt(at[i].Int, 10)
				iface := name(n) // some number the ports as the interfaces and do not say so
				if x, ok := toIf[n]; ok {
					iface = name(strconv.FormatInt(x.Int, 10))
				}
				c := &model.Client{MAC: m, Interface: iface, State: model.ClientOnline, Sources: []string{"bridge"}}
				byMAC[m] = c
				out = append(out, c)
			}
		}
	}
	if p.arp {
		macs, err := s.column(ctx, arpMAC, maxHosts)
		if err != nil {
			return nil, err
		}
		kind, err := s.column(ctx, arpKind, maxHosts)
		if err != nil {
			return nil, err
		}
		for _, i := range sorted(macs) {
			index, a, _ := strings.Cut(i, ".")
			m := mac(macs[i].Bytes)
			ip := net.ParseIP(a)
			if m == "" || own[m] || ip == nil || ip.IsMulticast() || macs[i].Bytes[0]&1 != 0 || kind[i].Int == 2 {
				continue
			}
			c := byMAC[m]
			if c != nil && c.IP == "" {
				c.IP = a
				c.Sources = append(c.Sources, "arp")
				continue
			}
			c2 := &model.Client{MAC: m, IP: a, Interface: name(index), State: model.ClientUnknown, Sources: []string{"arp"}}
			if c != nil { // another address of the same one
				c2.Interface, c2.State = c.Interface, c.State
			}
			byMAC[m] = cmp.Or(c, c2)
			out = append(out, c2)
		}
	}
	list := make([]model.Client, len(out))
	for i, c := range out {
		list[i] = *c
	}
	return list, nil
}

var lldpCaps = []string{"other", "repeater", "bridge", "wlan-ap", "router", "telephone", "docsis", "station"}

func (s *session) Neighbors(ctx context.Context) ([]model.Neighbor, error) {
	p, err := s.profile(ctx)
	if err != nil {
		return nil, err
	}
	ports, err := s.portList(ctx)
	if err != nil {
		return nil, err
	}
	name := func(i string) string {
		if x := ports[i]; x != nil {
			return x.id
		}
		return ""
	}
	var out []model.Neighbor
	if p.lldp {
		if out, err = s.heardLLDP(ctx, name); err != nil {
			return nil, err
		}
	}
	if p.cdp {
		more, err := s.heardCDP(ctx, name)
		if err != nil {
			return nil, err
		}
		short := func(n string) string {
			n, _, _ = strings.Cut(strings.ToLower(n), ".")
			n, _, _ = strings.Cut(n, "(")
			return n
		}
		for _, c := range more {
			i := slices.IndexFunc(out, func(n model.Neighbor) bool {
				return n.Interface == c.Interface && short(n.Identity) == short(c.Identity) && !slices.Contains(n.Protocols, "cdp")
			})
			if i < 0 {
				out = append(out, c)
				continue
			}
			n := &out[i]
			n.Protocols = append(n.Protocols, "cdp")
			n.Address, n.Platform, n.Version = cmp.Or(n.Address, c.Address), cmp.Or(n.Platform, c.Platform), cmp.Or(n.Version, c.Version)
			n.RemotePort = cmp.Or(n.RemotePort, c.RemotePort)
		}
	}
	return out, nil
}

func (s *session) heardLLDP(ctx context.Context, name func(string) string) ([]model.Neighbor, error) {
	const kindChassis, chassis, kindPort, port, portText, sysname, about, caps = ".4", ".5", ".6", ".7", ".8", ".9", ".10", ".12"
	col := map[string]map[string]proto.Value{}
	for _, c := range []string{kindChassis, chassis, kindPort, port, portText, sysname, about, caps} {
		var err error
		if col[c], err = s.column(ctx, lldpRemotes+c, maxPorts); err != nil {
			return nil, err
		}
	}
	addrs, err := s.column(ctx, lldpAddress, maxPorts)
	if err != nil {
		return nil, err
	}
	local, err := s.lldpPorts(ctx)
	if err != nil {
		return nil, err
	}
	var out []model.Neighbor
	for _, i := range sorted(col[chassis]) {
		at := strings.Split(i, ".") // when, local port, number
		if len(at) != 3 {
			continue
		}
		n := model.Neighbor{Interface: cmp.Or(name(local[at[1]]), "port "+at[1]), Identity: col[sysname][i].Text(),
			Description: col[about][i].Text(), Protocols: []string{"lldp"}}
		if m := col[chassis][i]; col[kindChassis][i].Int == 4 {
			n.MAC = strings.ToUpper(mac(m.Bytes))
		} else if n.Identity == "" {
			n.Identity = m.Text()
		}
		n.RemotePort = col[port][i].Text()
		if col[kindPort][i].Int == 3 { // a MAC: its name says more, and a phone without a chassis address has it here
			m := mac(col[port][i].Bytes)
			n.RemotePort = cmp.Or(col[portText][i].Text(), m)
			n.MAC = cmp.Or(n.MAC, strings.ToUpper(m))
		} else if t := col[portText][i].Text(); col[kindPort][i].Int == 7 && t != "" { // a number
			n.RemotePort = t
		}
		if b := col[caps][i].Bytes; len(b) > 0 {
			var have []string
			for bit, c := range lldpCaps {
				if b[0]&(0x80>>bit) != 0 && c != "other" {
					have = append(have, c)
				}
			}
			n.Caps = strings.Join(have, ",")
		}
		for _, a := range sorted(addrs) {
			if rest, ok := strings.CutPrefix(a, i+"."); ok {
				if ip := address(rest); strings.Contains(ip, ":") {
					n.Address6 = cmp.Or(n.Address6, ip)
				} else {
					n.Address = cmp.Or(n.Address, ip)
				}
			}
		}
		out = append(out, n)
	}
	return out, nil
}

// lldpPorts tells which interface is behind a port number of LLDP: the standard does not, and vendors differ.
func (s *session) lldpPorts(ctx context.Context) (map[string]string, error) {
	return s.lldp.Get(ctx, portsFor, func(ctx context.Context) (map[string]string, error) {
		ports, err := s.portList(ctx)
		if err != nil {
			return nil, err
		}
		const root = "1.0.8802.1.1.2.1.3.7.1"
		kind, err := s.column(ctx, root+".2", maxPorts)
		if err != nil {
			return nil, err
		}
		id, err := s.column(ctx, root+".3", maxPorts)
		if err != nil {
			return nil, err
		}
		text, err := s.column(ctx, root+".4", maxPorts)
		if err != nil {
			return nil, err
		}
		bridge, err := s.column(ctx, portIndex, maxPorts)
		if err != nil {
			return nil, err
		}
		descr, err := s.column(ctx, ifTable+".2", maxPorts)
		if err != nil {
			return nil, err
		}
		byName, byMAC := map[string]string{}, map[string][]string{}
		for _, i := range sorted(ports) {
			x := ports[i]
			for _, n := range []string{x.id, x.name, descr[i].Text()} {
				if n = strings.ToLower(n); n != "" && byName[n] == "" {
					byName[n] = i
				}
			}
			byMAC[x.mac] = append(byMAC[x.mac], i)
		}
		out := map[string]string{}
		for p, v := range id {
			const isMAC = 3
			if kind[p].Int == isMAC {
				if l := byMAC[mac(v.Bytes)]; len(l) == 1 && mac(v.Bytes) != "" {
					out[p] = l[0]
					continue
				}
			} else if i := byName[strings.ToLower(v.Text())]; i != "" {
				out[p] = i
				continue
			}
			if i := byName[strings.ToLower(text[p].Text())]; i != "" {
				out[p] = i
			} else if b, ok := bridge[p]; ok {
				out[p] = strconv.FormatInt(b.Int, 10)
			} else if ports[p] != nil {
				out[p] = p
			}
		}
		return out, nil
	})
}

func (s *session) heardCDP(ctx context.Context, name func(string) string) ([]model.Neighbor, error) {
	const addr, version, id, port, platform = ".4", ".5", ".6", ".7", ".8"
	col := map[string]map[string]proto.Value{}
	for _, c := range []string{addr, version, id, port, platform} {
		var err error
		if col[c], err = s.column(ctx, cdpCaches+c, maxPorts); err != nil {
			return nil, err
		}
	}
	var out []model.Neighbor
	for _, i := range sorted(col[id]) {
		index, _, _ := strings.Cut(i, ".")
		about := col[version][i].Text()
		out = append(out, model.Neighbor{Interface: cmp.Or(name(index), "port "+index), Identity: col[id][i].Text(), RemotePort: col[port][i].Text(),
			Address: ip4(col[addr][i].Bytes), Platform: col[platform][i].Text(), Version: proto.VersionIn(about), Description: about, Protocols: []string{"cdp"}})
	}
	return out, nil
}
