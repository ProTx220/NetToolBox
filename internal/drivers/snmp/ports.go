package snmp

import (
	"cmp"
	"context"
	"math/bits"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
	proto "nettoolbox/internal/snmp"
)

const (
	ifTable  = "1.3.6.1.2.1.2.2.1"    // 2 descr, 3 type, 5 speed, 6 MAC, 7 admin, 8 oper, 10 in, 16 out
	ifXTable = "1.3.6.1.2.1.31.1.1.1" // 1 name, 6 in, 10 out, 15 speed, 18 alias
	ipAddr   = "1.3.6.1.2.1.4.20.1"   // 2 ifIndex, 3 mask
	ipAddr2  = "1.3.6.1.2.1.4.34.1"   // 3 ifIndex, 5 prefix
	maxPorts = 4096
)

// port is what seldom changes of an interface.
type port struct {
	id, name, kind, mac string
	addrs               []string
	hidden              bool
}

var kinds = map[int64]string{6: "ether", 23: "ppp", 24: "loopback", 26: "ether", 53: "virtual", 62: "ether", 69: "ether", 71: "wlan",
	117: "ether", 131: "tunnel", 135: "vlan", 136: "vlan", 150: "tunnel", 161: "bonding", 209: "bridge", 243: "lte", 244: "lte"}

// Windows lists each filter of a network card as a card.
var filters = regexp.MustCompile(`-\d{4}$|^WAN Miniport`)

func (s *session) portList(ctx context.Context) (map[string]*port, error) {
	return s.ports.Get(ctx, portsFor, func(ctx context.Context) (map[string]*port, error) {
		col := map[string]map[string]proto.Value{}
		for _, c := range []string{ifTable + ".2", ifTable + ".3", ifTable + ".6", ifXTable + ".1", ifXTable + ".18", ipAddr + ".2", ipAddr + ".3", ipAddr2 + ".3", ipAddr2 + ".5"} {
			var err error
			if col[c], err = s.column(ctx, c, maxPorts); err != nil {
				return nil, err
			}
		}
		p, err := s.profile(ctx)
		if err != nil {
			return nil, err
		}
		win := p.enterprise == 311
		out, taken := map[string]*port{}, map[string]bool{}
		for _, i := range sorted(col[ifTable+".3"]) {
			descr, alias := col[ifTable+".2"][i].Text(), col[ifXTable+".18"][i].Text()
			x := &port{id: cmp.Or(col[ifXTable+".1"][i].Text(), descr), kind: kinds[col[ifTable+".3"][i].Int], mac: mac(col[ifTable+".6"][i].Bytes)}
			if win {
				x.id = cmp.Or(alias, descr)
				x.hidden = filters.MatchString(x.id) || filters.MatchString(descr)
			}
			if x.id = cmp.Or(x.id, "port "+i); taken[x.id] {
				x.id += " #" + i
			}
			taken[x.id] = true
			if x.name = cmp.Or(alias, x.id); win {
				x.name = cmp.Or(descr, x.id)
			}
			out[i] = x
		}
		for a, v := range col[ipAddr+".2"] {
			if x := out[strconv.FormatInt(v.Int, 10)]; x != nil {
				ones := 32
				if m := col[ipAddr+".3"][a].Bytes; len(m) == 4 {
					ones = 0
					for _, b := range m {
						ones += bits.OnesCount8(b)
					}
				}
				x.add(a, ones)
			}
		}
		for i, v := range col[ipAddr2+".3"] {
			x, a := out[strconv.FormatInt(v.Int, 10)], address(i)
			if x == nil || a == "" {
				continue
			}
			// The prefix is a pointer to a row whose name ends with its length.
			to := col[ipAddr2+".5"][i].OID
			ones, err := strconv.Atoi(to[strings.LastIndexByte(to, '.')+1:])
			if err != nil || ones == 0 {
				ones = map[bool]int{true: 128, false: 32}[strings.Contains(a, ":")]
			}
			x.add(a, ones)
		}
		for _, x := range out {
			slices.Sort(x.addrs)
		}
		return out, nil
	})
}

func (x *port) add(a string, ones int) {
	ip, err := netip.ParseAddr(a)
	if err != nil || ip.IsUnspecified() || ip.IsLoopback() || slices.ContainsFunc(x.addrs, func(h string) bool { return strings.HasPrefix(h, a+"/") }) {
		return
	}
	x.addrs = append(x.addrs, a+"/"+strconv.Itoa(ones))
}

// address reads "1.4.192.0.2.1" and "2.16.32.1.13.184...", as addresses stand in the names of rows.
func address(index string) string {
	parts := strings.Split(index, ".")
	if len(parts) < 2 {
		return ""
	}
	b := octets(parts[2:])
	if b == nil || strconv.Itoa(len(b)) != parts[1] || !(parts[0] == "1" && len(b) == 4 || parts[0] == "2" && len(b) == 16) {
		return ""
	}
	return net.IP(b).String()
}

func octets(parts []string) []byte {
	out := make([]byte, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 8)
		if err != nil {
			return nil
		}
		out[i] = byte(n)
	}
	return out
}

func ip4(b []byte) string {
	if len(b) != 4 || b[0] == 0 {
		return ""
	}
	return net.IP(b).String()
}

func (s *session) Interfaces(ctx context.Context) ([]model.Interface, error) {
	oper, err := s.column(ctx, ifTable+".8", maxPorts)
	if err != nil {
		return nil, err
	}
	if len(oper) == 0 {
		return nil, driver.ErrUnsupported
	}
	ports, err := s.portList(ctx)
	if err != nil {
		return nil, err
	}
	for i := range oper {
		if ports[i] == nil { // something was plugged in
			s.ports.Drop()
			if ports, err = s.portList(ctx); err != nil {
				return nil, err
			}
			break
		}
	}
	col := map[string]map[string]proto.Value{}
	read := func(cols ...string) error {
		for _, c := range cols {
			if col[c], err = s.column(ctx, c, maxPorts); err != nil {
				return err
			}
		}
		return nil
	}
	const in, out, in32, out32, fast, speed = ifXTable + ".6", ifXTable + ".10", ifTable + ".10", ifTable + ".16", ifXTable + ".15", ifTable + ".5"
	if err := read(ifTable+".7", in, out, fast); err != nil {
		return nil, err
	}
	if len(col[in]) < len(oper) { // no 64-bit counters, or not for every port
		if err := read(in32, out32); err != nil {
			return nil, err
		}
	}
	if len(col[fast]) < len(oper) {
		if err := read(speed); err != nil {
			return nil, err
		}
	}
	list := make([]model.Interface, 0, len(oper))
	for _, i := range sorted(oper) {
		p := ports[i]
		if p == nil || p.hidden {
			continue
		}
		x := model.Interface{ID: p.id, Name: p.name, Type: p.kind, MAC: p.mac, Addrs: p.addrs, Up: oper[i].Int == 1}
		x.Index, _ = strconv.Atoi(i)
		if col[ifTable+".7"][i].Int == 2 {
			x.Proto = "disabled"
		}
		if x.Up && !slices.Contains([]string{"virtual", "loopback", "vlan", "bridge", "tunnel"}, p.kind) {
			if n := number(col[fast][i]); n != nil && *n > 0 {
				x.SpeedMbps = int(*n)
			} else if n := number(col[speed][i]); n != nil && *n < 1<<32-1 {
				x.SpeedMbps = int(*n / 1e6)
			}
		}
		rx, big := col[in][i]
		tx := col[out][i]
		if !big {
			rx, tx = col[in32][i], col[out32][i]
		}
		x.RxBytes, x.TxBytes = rx.Uint, tx.Uint
		// A 32-bit counter of a fast port begins anew before it is read again: what it says is worth nothing.
		x.Uncounted = !rx.Exists() || !tx.Exists() || !big && x.SpeedMbps > 1000
		if x.Uncounted {
			x.RxBytes, x.TxBytes = 0, 0
		}
		list = append(list, x)
	}
	return list, nil
}
