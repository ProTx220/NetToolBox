// Package uisp is the driver for Ubiquiti UISP (formerly UNMS): a session to the server, which knows a
// provider's routers, switches, radios and fibre, and sessions to those through it.
//
// UISP gives the whole network in one answer, so that one serves every device for a while.
package uisp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/nms"
	"nettoolbox/internal/model"
)

func init() { driver.Register(Driver{}) }

const (
	freshFor   = 10 * time.Second // UISP itself hears from its devices more seldom
	fetchLimit = 30 * time.Second
	linksFor   = time.Minute
	stillFor   = 2 * time.Minute // counters that long without a move: nothing passes indeed
)

type Driver struct{}

func (Driver) Info() driver.Info {
	return driver.Info{
		ID:         "uisp",
		Vendor:     "Ubiquiti",
		Name:       "UISP",
		Port:       443,
		Reach:      "the UISP server (port 443; for UISP in the cloud the address is the name ending in .uisp.com)",
		Controller: true,
		Fields: []driver.Field{
			{Key: "apiKey", Label: "API token", Type: "password", Secret: true,
				Help: "UISP makes one in Settings, Users, API tokens. One that may only read is enough for watching"},
			{Key: "username", Label: "Username", Type: "text",
				Help: "Instead of a token: an account of the UISP server without a second factor"},
			{Key: "password", Label: "Password", Type: "password", Secret: true},
			{Key: "verifyTLS", Label: "Check the certificate", Type: "bool", Default: false,
				Help: "Turn on when the server's certificate is signed by an authority this computer trusts"},
		},
	}
}

func (Driver) Open(t driver.Target) (driver.Session, error) {
	c, err := newClient(t)
	if err != nil {
		return nil, err
	}
	s := &controller{c: c, moved: map[string]counts{}}
	s.all.Limit, s.links.Limit = fetchLimit, fetchLimit
	return s, nil
}

type controller struct {
	c     *client
	ver   nms.Cached[string]
	all   nms.Cached[*network]
	links nms.Cached[[]dataLink]

	mu    sync.Mutex
	took  time.Duration     // the last answer about all devices
	moved map[string]counts // by device
}

type counts struct {
	sum float64
	at  time.Time
}

// network is one answer about all devices.
type network struct {
	list  []*device
	byID  map[string]*device
	byMAC map[string]*device
}

var (
	_ driver.ControllerSession = (*controller)(nil)
	_ driver.LogReader         = (*controller)(nil)
)

func (s *controller) Close() { s.c.logout() }

func (s *controller) network(ctx context.Context) (*network, error) {
	s.mu.Lock()
	keep := max(freshFor, 10*s.took) // a large network costs the server some work
	s.mu.Unlock()
	return s.all.Get(ctx, keep, func(ctx context.Context) (*network, error) {
		begun := time.Now()
		var l list[*device]
		if err := s.c.get(ctx, "/devices?withInterfaces=true", &l); err != nil {
			return nil, err
		}
		if l == nil { // it was not a list
			return nil, errors.New("this is not an answer of UISP")
		}
		n := &network{byID: map[string]*device{}, byMAC: map[string]*device{}}
		for _, d := range l {
			if d == nil || d.Ident.V.ID == "" {
				continue
			}
			n.list = append(n.list, d)
			n.byID[string(d.Ident.V.ID)] = d
			if d.Ident.V.MAC != "" {
				n.byMAC[mac(d.Ident.V.MAC)] = d
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.took = time.Since(begun)
		s.count(n, time.Now())
		return n, nil
	})
}

// count notes when the counters of a device moved. UISP does not say when it heard them, and sources
// disagree on the unit of the rates it gives; the counters are bytes for certain, so rates come from them.
func (s *controller) count(n *network, now time.Time) {
	next := make(map[string]counts, len(n.list))
	for id, d := range n.byID {
		sum := 0.0
		for _, i := range d.Interfaces {
			sum += i.Stats.V.Rx.V + i.Stats.V.Tx.V
		}
		c, known := s.moved[id]
		if !known || c.sum != sum || now.Sub(c.at) > stillFor {
			c = counts{sum, now}
		}
		next[id], d.counted = c, c.at
	}
	s.moved = next
}

func (s *controller) version(ctx context.Context) (string, error) {
	return s.ver.Get(ctx, freshFor, func(ctx context.Context) (string, error) {
		var v version
		err := s.c.get(ctx, "/nms/version", &v)
		return string(v.Version), err
	})
}

func (s *controller) Facts(ctx context.Context) (model.Facts, error) {
	v, err := s.version(ctx)
	if err != nil {
		return model.Facts{}, err
	}
	return model.Facts{Vendor: "Ubiquiti", Model: "UISP", Firmware: v}, nil
}

// Health: UISP does not tell how long it has been running.
func (s *controller) Health(ctx context.Context) (model.Health, error) {
	_, err := s.version(ctx)
	return model.Health{}, err
}

func (d *device) status() text {
	if s := d.Overview.V.Status; s != "" {
		return s
	}
	return d.Ident.V.Status
}

// adopted: UISP also lists devices it has only seen or been told of.
func (d *device) adopted() bool {
	if a := d.Ident.V.Authorized; a != nil && !bool(*a) {
		return false
	}
	return !slices.Contains([]text{"unauthorized", "discovered", "proposed", "unplaced"}, d.status())
}

// check: nil when UISP is in touch with the device.
func (d *device) check(now time.Time) error {
	why := ""
	switch s := d.status(); s {
	case "active":
		return nil
	case "disconnected", "inactive":
		why = "UISP has lost it"
		if t, err := time.Parse(time.RFC3339, string(d.Overview.V.LastSeen)); err == nil {
			why += ", last heard from " + nms.Age(now.Sub(t)) + " ago"
		}
	case "connecting":
		why = "it is connecting to UISP"
	case "disabled":
		return errors.New("switched off in UISP")
	case "", "unknown":
		return errors.New("UISP does not know how it is")
	default:
		if !d.adopted() {
			return errors.New("not taken over by UISP yet")
		}
		return fmt.Errorf("UISP gives a state NetToolBox does not know (%s)", s)
	}
	return fmt.Errorf("%w: %s", driver.ErrUnreachable, why)
}

func (s *controller) Managed(ctx context.Context) ([]driver.ManagedDevice, error) {
	n, err := s.network(ctx)
	if err != nil {
		return nil, err
	}
	out := []driver.ManagedDevice{}
	for _, d := range n.list {
		if !d.adopted() {
			continue
		}
		i := d.Ident.V
		m := driver.ManagedDevice{Ref: string(i.ID), Name: d.title(), Site: d.site(), Kind: d.kind(), Model: d.model(), MAC: mac(i.MAC),
			Address: address(d.IP), Firmware: first(i.Firmware, d.Firmware.V.Current), State: model.StateOnline}
		if d.customer() {
			m.Customer = first(i.Site.V.Name, "a customer")
		}
		if err := d.check(time.Now()); err != nil {
			m.State, m.Note = driver.Classify(err), driver.Describe(err)
		}
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b driver.ManagedDevice) int {
		return strings.Compare(strings.ToLower(a.Site), strings.ToLower(b.Site))
	})
	return out, nil
}

func (s *controller) OpenManaged(ref string) (driver.Session, error) {
	if ref == "" || strings.ContainsAny(ref, "/?#") {
		return nil, fmt.Errorf("bad device reference %q", ref)
	}
	return &managed{ctl: s, id: ref}, nil
}
