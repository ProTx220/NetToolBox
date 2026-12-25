package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Options struct {
	Wait time.Duration // how long to listen; 0 = 3 s
	// Targets are asked too, by unicast: "host" or "host:port". NTB_MNDP_TARGETS and NTB_UBNT_TARGETS
	// add more, comma-separated (a pretend router on another port, a network the broadcast does not reach).
	Targets []string
	// NoBroadcast asks the targets only (tests).
	NoBroadcast bool
}

// protocol is a way of asking a network who is there.
type protocol struct {
	port    int
	listen  bool // answers may go to the port itself, not to the one the probe came from
	probes  [][]byte
	groups  []net.IP // multicast
	targets string   // environment variable with more of them
	decode  func([]byte) (Device, bool)
	each    string // asks each address of the local networks, unless this environment variable is "off": to a broadcast hardly any answers
}

var (
	mndp = protocol{port: Port, listen: true, probes: [][]byte{{0, 0, 0, 0}}, targets: "NTB_MNDP_TARGETS", decode: Decode}
	ubnt = protocol{port: UbiquitiPort, probes: ubntProbes, groups: []net.IP{net.IPv4(233, 89, 188, 1)}, targets: "NTB_UBNT_TARGETS", decode: DecodeUbiquiti}
)

// Scan finds MikroTik routers, ScanUbiquiti Ubiquiti devices, ScanSNMP whatever has SNMP: they send the probe and gather the
// answers until the wait is over, one per device.
func Scan(ctx context.Context, opt Options) ([]Device, error)         { return mndp.scan(ctx, opt) }
func ScanUbiquiti(ctx context.Context, opt Options) ([]Device, error) { return ubnt.scan(ctx, opt) }
func ScanSNMP(ctx context.Context, opt Options) ([]Device, error)     { return snmpd.scan(ctx, opt) }

func (p protocol) scan(ctx context.Context, opt Options) ([]Device, error) {
	if opt.Wait <= 0 {
		opt.Wait = 3 * time.Second
	}
	conns, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()

	var dests []*net.UDPAddr
	if p.each != "" {
		if !opt.NoBroadcast && !strings.EqualFold(os.Getenv(p.each), "off") {
			for _, a := range neighbours() {
				dests = append(dests, &net.UDPAddr{IP: a.AsSlice(), Port: p.port})
			}
		}
	} else if !opt.NoBroadcast {
		dests = append(dests, &net.UDPAddr{IP: net.IPv4bcast, Port: p.port})
		for _, g := range p.groups {
			dests = append(dests, &net.UDPAddr{IP: g, Port: p.port})
		}
		for _, b := range broadcasts() {
			dests = append(dests, &net.UDPAddr{IP: b.AsSlice(), Port: p.port})
		}
	}
	targets := opt.Targets
	if env := os.Getenv(p.targets); env != "" {
		targets = append(slices.Clone(targets), strings.Split(env, ",")...)
	}
	for _, t := range targets {
		if a := resolve(ctx, strings.TrimSpace(t), p.port); a != nil {
			dests = append(dests, a)
		}
	}
	send := func() (sent int) {
		for i, d := range dests {
			if i%64 == 63 {
				time.Sleep(5 * time.Millisecond) // a thousand at once would get lost
			}
			for _, probe := range p.probes {
				for _, c := range conns {
					if _, err := c.WriteTo(probe, d); err == nil {
						sent++
					}
				}
			}
		}
		return sent
	}
	if send() == 0 && len(dests) > 0 {
		return nil, errors.New("could not send the discovery probe on any network")
	}

	deadline := time.Now().Add(opt.Wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	// UDP gets lost: ask once more halfway.
	again := time.AfterFunc(opt.Wait/2, func() { send() })
	defer again.Stop()
	for _, c := range conns {
		c.SetReadDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() {
		for _, c := range conns {
			c.SetReadDeadline(time.Now())
		}
	})
	defer stop()

	type answer struct {
		from net.Addr
		data []byte
	}
	answers := make(chan answer)
	var readers sync.WaitGroup
	for _, c := range conns {
		readers.Go(func() {
			buf := make([]byte, 2048)
			for {
				n, from, err := c.ReadFrom(buf)
				if err == nil {
					answers <- answer{from, slices.Clone(buf[:n])}
					continue
				}
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() || ctx.Err() != nil {
					return
				}
				// e.g. Windows reports an ICMP port unreachable as a read error
			}
		})
	}
	go func() {
		readers.Wait()
		close(answers)
	}()

	found := map[string]int{}
	var out []Device
	for a := range answers {
		from := a.from
		d, ok := p.decode(a.data)
		if !ok {
			continue
		}
		if ua, good := from.(*net.UDPAddr); good {
			d.From = ua.IP.String()
			if ip4 := ua.IP.To4(); ip4 != nil {
				d.From = ip4.String()
			}
		}
		if slices.Contains(strings.Split(d.addrs, ","), d.From) { // of its addresses, the one that is reached from here
			d.IPv4 = d.From
		}
		d.addrs = ""
		if d.IPv4 == "" && strings.Count(d.From, ".") == 3 {
			d.IPv4 = d.From
		}
		key := d.MAC
		if p.each != "" { // several may answer at one address
			if ua, ok := from.(*net.UDPAddr); ok && ua.Port != p.port {
				d.Port = ua.Port
			}
			key = from.String()
		} else if key == "" {
			key = d.From
		}
		if i, seen := found[key]; seen {
			// A router answers once per interface: keep the address the answer came from.
			if d.IPv4 == d.From && out[i].IPv4 != out[i].From {
				out[i], d = d, out[i]
			}
			out[i].fill(d) // another version of the protocol may tell other things
		} else {
			found[key] = len(out)
			out = append(out, d)
		}
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	slices.SortFunc(out, func(a, b Device) int { return compareAddr(a.IPv4, b.IPv4) })
	return out, nil
}

// fill takes over what d does not say yet.
func (d *Device) fill(from Device) {
	for _, f := range []struct{ to, from *string }{{&d.MAC, &from.MAC}, {&d.Identity, &from.Identity}, {&d.Version, &from.Version},
		{&d.Platform, &from.Platform}, {&d.Board, &from.Board}, {&d.SSID, &from.SSID}, {&d.IPv4, &from.IPv4}, {&d.IPv6, &from.IPv6},
		{&d.Image, &from.Image}} {
		if *f.to == "" {
			*f.to = *f.from
		}
	}
	d.UptimeSec = max(d.UptimeSec, from.UptimeSec)
	d.New = d.New || from.New
}

func compareAddr(a, b string) int {
	x, ex := netip.ParseAddr(a)
	y, ey := netip.ParseAddr(b)
	switch {
	case ex != nil && ey != nil:
		return strings.Compare(a, b)
	case ex != nil:
		return 1
	case ey != nil:
		return -1
	}
	return x.Compare(y)
}

// open takes a port of our own, and for MNDP also UDP 5678, next to WinBox and other listeners, to hear the
// routers that answer to the broadcast port. An answer to a shared port reaches only one of the programs
// that have it, so the probes go out from both.
func (p protocol) open(ctx context.Context) ([]net.PacketConn, error) {
	lc := net.ListenConfig{Control: control}
	own, err := lc.ListenPacket(ctx, "udp4", ":0")
	if err != nil {
		return nil, err
	}
	conns := []net.PacketConn{own}
	if p.listen {
		if c, err := lc.ListenPacket(ctx, "udp4", ":"+strconv.Itoa(p.port)); err == nil {
			conns = append(conns, c)
		}
	}
	return conns, nil
}

// neighbours: the other addresses of the IPv4 networks this computer is on, but for the very large ones.
func neighbours() []netip.Addr {
	const most = 1024
	var out []netip.Addr
	seen := map[netip.Addr]bool{}
	for _, n := range networks() {
		if n.Bits() < 32-10 || n.Bits() > 30 {
			continue
		}
		seen[n.Addr()] = true
		last := n.Masked().Addr()
		for a := last.Next(); n.Contains(a.Next()) && len(out) < 4*most; a = a.Next() { // not the broadcast address
			if !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out
}

// broadcasts: the directed broadcast address of each IPv4 network this computer is on.
func broadcasts() []netip.Addr {
	var out []netip.Addr
	for _, n := range networks() {
		b, mask := n.Addr().As4(), net.CIDRMask(n.Bits(), 32)
		for i := range b {
			b[i] |= ^mask[i]
		}
		if bc := netip.AddrFrom4(b); !slices.Contains(out, bc) {
			out = append(out, bc)
		}
	}
	return out
}

// networks: the addresses of this computer with the IPv4 networks they are in.
func networks() []netip.Prefix {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			pn, ok := a.(*net.IPNet)
			if !ok || pn.IP.To4() == nil {
				continue
			}
			ones, size := pn.Mask.Size()
			if size == 128 {
				ones -= 96
			}
			if ones >= 31 || ones <= 0 {
				continue
			}
			out = append(out, netip.PrefixFrom(netip.AddrFrom4([4]byte(pn.IP.To4())), ones))
		}
	}
	return out
}

func resolve(ctx context.Context, t string, port int) *net.UDPAddr {
	if t == "" {
		return nil
	}
	host := t
	if h, p, err := net.SplitHostPort(t); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return nil
		}
		host, port = h, n
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return nil
	}
	return &net.UDPAddr{IP: ips[0].AsSlice(), Port: port}
}
