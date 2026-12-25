// Package snmp is the driver for any device that answers SNMP: switches, printers, servers, routers without
// a driver of their own. It reads the common tables (IF-MIB, HOST-RESOURCES, ENTITY, LLDP-MIB, BRIDGE-MIB)
// and of a few vendors what these leave out. It never writes.
package snmp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/nms"
	"nettoolbox/internal/model"
	proto "nettoolbox/internal/snmp"
)

func init() { driver.Register(Driver{}) }

type Driver struct{}

const none = "None"

func (Driver) Info() driver.Info {
	v3 := map[string][]string{"version": {"v3"}}
	signed := map[string][]string{"version": {"v3"}, "auth": proto.AuthNames()}
	sealed := map[string][]string{"version": {"v3"}, "auth": proto.AuthNames(), "priv": proto.PrivNames()}
	return driver.Info{
		ID:      "snmp",
		Generic: true,
		Vendor:  "Any vendor",
		Name:    "SNMP",
		Port:    161,
		Reach: "its SNMP port (UDP 161 by default). SNMP has to be turned on there, for the address of this computer too. " +
			"A device keeps silent when the community or the version is wrong",
		Fields: []driver.Field{
			{Key: "version", Label: "SNMP version", Type: "select", Default: "v2c", Required: true, Options: []string{"v2c", "v3", "v1"},
				Help: "v3 is the only one that hides what it says and asks for a password"},
			{Key: "community", Label: "Community", Type: "password", Required: true, Secret: true, When: map[string][]string{"version": {"v1", "v2c"}},
				Help: "The one for reading: nothing is written to the device"},
			{Key: "username", Label: "Username", Type: "text", Required: true, When: v3},
			{Key: "auth", Label: "Signature", Type: "select", Default: "SHA", Required: true, When: v3, Options: append(proto.AuthNames(), none)},
			{Key: "authPassword", Label: "Signature password", Type: "password", Required: true, Secret: true, When: signed},
			{Key: "priv", Label: "Encryption", Type: "select", Default: "AES", Required: true, When: signed, Options: append(proto.PrivNames(), none)},
			{Key: "privPassword", Label: "Encryption password", Type: "password", Required: true, Secret: true, When: sealed},
		},
	}
}

// Options are how the device is asked, as its form says. Its traps come from the same user of v3.
func Options(t driver.Target) proto.Options {
	host := strings.TrimSpace(t.Host)
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(strings.Trim(host, "[]"), "161")
	}
	o := proto.Options{Address: host, Version: proto.V2c, Community: t.Secrets["community"]}
	switch t.String("version") {
	case "v1":
		o.Version = proto.V1
	case "v3":
		o.Version = proto.V3
		o.Security.User = strings.TrimSpace(t.String("username"))
		if a := t.String("auth"); a != none {
			o.Security.Auth, o.Security.AuthPassword = a, t.Secrets["authPassword"]
			if p := t.String("priv"); p != none {
				o.Security.Priv, o.Security.PrivPassword = p, t.Secrets["privPassword"]
			}
		}
	}
	return o
}

func (Driver) Open(t driver.Target) (driver.Session, error) {
	c, err := proto.New(Options(t))
	if err != nil {
		return nil, err
	}
	s := &session{c: c}
	s.known.Limit, s.ports.Limit, s.lldp.Limit = 45*time.Second, 45*time.Second, 20*time.Second
	return s, nil
}

const (
	knownFor = 10 * time.Minute
	portsFor = 5 * time.Minute
)

type session struct {
	c     *proto.Client
	known nms.Cached[*profile]          // what this device has
	ports nms.Cached[map[string]*port]  // by ifIndex
	lldp  nms.Cached[map[string]string] // local LLDP port to ifIndex

	mu sync.Mutex
	up int64
}

var (
	_ driver.InterfaceLister = (*session)(nil)
	_ driver.ClientLister    = (*session)(nil)
	_ driver.NeighborLister  = (*session)(nil)
	_ driver.Lacking         = (*session)(nil)
)

func (s *session) Close() { go s.c.Close() } // it may wait for an answer

func (s *session) Lacks(ctx context.Context) (out []string) {
	p, err := s.profile(ctx)
	if err != nil {
		return nil
	}
	if !p.lldp && !p.cdp {
		out = append(out, "neighbors")
	}
	if !p.bridge && !p.vbridge && !p.arp {
		out = append(out, "clients")
	}
	return out
}

func wrap(err error) error {
	switch {
	case errors.Is(err, proto.ErrTimeout), errors.Is(err, proto.ErrRefused):
		return fmt.Errorf("%w: %w", driver.ErrUnreachable, err)
	case errors.Is(err, proto.ErrAuth):
		return fmt.Errorf("%w: %s", driver.ErrAuth, strings.TrimPrefix(err.Error(), proto.ErrAuth.Error()+": "))
	}
	return err
}

func (s *session) get(ctx context.Context, oids ...string) (map[string]proto.Value, error) {
	m, err := s.c.Get(ctx, oids...)
	return m, wrap(err)
}

// column reads one column of a table: index to value.
func (s *session) column(ctx context.Context, root string, limit int) (map[string]proto.Value, error) {
	rows, err := s.c.Walk(ctx, root, limit)
	if err != nil {
		return nil, wrap(err)
	}
	out := make(map[string]proto.Value, len(rows))
	for _, r := range rows {
		out[r.Index] = r.Value
	}
	return out, nil
}

func (s *session) has(ctx context.Context, root string) (bool, error) {
	b, ok, err := s.c.Next(ctx, root)
	return ok && strings.HasPrefix(b.OID, root+"."), wrap(err)
}

func number(v proto.Value) *float64 {
	if n, ok := v.Number(); ok {
		return &n
	}
	return nil
}

func percent(v proto.Value) *float64 {
	if n := number(v); n != nil && *n >= 0 && *n <= 100 {
		return n
	}
	return nil
}

func mac(b []byte) string {
	if len(b) != 6 || !slices.ContainsFunc(b, func(c byte) bool { return c != 0 }) {
		return ""
	}
	return net.HardwareAddr(b).String()
}

const mbyte = 1 << 20

const (
	sysDescr    = "1.3.6.1.2.1.1.1.0"
	sysObjectID = "1.3.6.1.2.1.1.2.0"
	sysUpTime   = "1.3.6.1.2.1.1.3.0"
	sysContact  = "1.3.6.1.2.1.1.4.0"
	sysName     = "1.3.6.1.2.1.1.5.0"
	sysLocation = "1.3.6.1.2.1.1.6.0"
	hrUptime    = "1.3.6.1.2.1.25.1.1.0"
	engineTime  = "1.3.6.1.6.3.10.2.1.3.0"

	ucdLoad   = "1.3.6.1.4.1.2021.10.1.3"
	ucdIdle   = "1.3.6.1.4.1.2021.11.11.0"
	ucdTotal  = "1.3.6.1.4.1.2021.4.5.0"
	ucdFree   = "1.3.6.1.4.1.2021.4.6.0"
	ucdBuffer = "1.3.6.1.4.1.2021.4.14.0"
	ucdCached = "1.3.6.1.4.1.2021.4.15.0"
)

func (s *session) Health(ctx context.Context) (model.Health, error) {
	// This one is quick and tells whether the device is there at all.
	first, err := s.get(ctx, sysUpTime, hrUptime, engineTime)
	if err != nil {
		return model.Health{}, err
	}
	if len(first) == 0 {
		if b, ok, err := s.c.Next(ctx, "1.3.6.1"); err != nil || !ok || b.OID == "" {
			return model.Health{}, errors.New("it answers, but shows nothing to this community or user")
		}
	}
	h := model.Health{UptimeSec: uptime(first)}
	s.mu.Lock()
	if h.UptimeSec < s.up { // restarted: its tables may be others now
		s.known.Drop()
		s.ports.Drop()
		s.lldp.Drop()
	}
	s.up = h.UptimeSec
	s.mu.Unlock()

	p, err := s.profile(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return h, wrap(err)
		}
		return h, nil // the rest next time
	}
	if v, err := s.get(ctx, p.health()...); err == nil {
		p.measure(v, &h)
	}
	return h, nil
}

// uptime of the device. sysUpTime counts since SNMP started there, and begins anew after 497 days.
func uptime(v map[string]proto.Value) int64 {
	const round = (1 << 32) / 100
	up := int64(v[sysUpTime].Uint / 100)
	if hr := int64(v[hrUptime].Uint / 100); hr > 0 {
		return hr
	}
	if n := number(v[engineTime]); n != nil && int64(*n) > round {
		// The same moment told by a counter that lasts longer.
		if off := (int64(*n) - up) % round; off < 300 || off > round-300 {
			return int64(*n)
		}
	}
	return up
}
