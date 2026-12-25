// Package unifi is the driver for Ubiquiti UniFi: a session to a console or a Network Server, which knows
// its access points, switches and gateways, and sessions to those through it.
//
// The controller hears from its devices every few seconds and answers for all of them at once, so one
// answer serves every device of a site for a moment.
package unifi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

func init() { driver.Register(Driver{}) }

const (
	freshFor = 2 * time.Second // devices someone looks at are polled every 3 s
	sitesFor = 5 * time.Minute
)

type Driver struct{}

func (Driver) Info() driver.Info {
	return driver.Info{
		ID:         "unifi",
		Vendor:     "Ubiquiti",
		Name:       "UniFi Network (console or server)",
		Port:       443,
		Reach:      "the UniFi console (port 443; a Network Server on a computer uses 8443: add :8443 to the address)",
		Restore:    "UniFi takes a backup back only on its own pages: Settings, System, Backups. The file fits this version of UniFi Network and newer ones.",
		Controller: true,
		Fields: []driver.Field{
			{Key: "username", Label: "Username", Type: "text",
				Help: "A local account of the console, without a second factor. Not needed with an API key"},
			{Key: "password", Label: "Password", Type: "password", Secret: true},
			{Key: "apiKey", Label: "API key", Type: "password", Secret: true,
				Help: "Instead of an account. UniFi makes one in its Integrations settings"},
			{Key: "verifyTLS", Label: "Check the certificate", Type: "bool", Default: false,
				Help: "Turn on when the console's certificate is signed by an authority this computer trusts"},
		},
	}
}

func (Driver) Open(t driver.Target) (driver.Session, error) {
	c, err := newClient(t)
	if err != nil {
		return nil, err
	}
	return &controller{c: c, bySite: map[string]*siteDevices{}}, nil
}

type controller struct {
	c *client

	info  cached[sysinfo]
	sites cached[[]site]

	mu      sync.Mutex
	bySite  map[string]*siteDevices
	refused map[string]*cached[[]station] // blocked clients by site
	groups  map[string]bool               // categories seen in the log
	asked   time.Time                     // about new firmware

	noLogV2 atomic.Bool
	writing sync.Mutex // port settings are read, changed and written back as a whole
}

type siteDevices struct{ cached[*fleet] }

// fleet is one answer about the devices of a site.
type fleet struct {
	list  []*device
	byMAC map[string]*device
}

var (
	_ driver.ControllerSession = (*controller)(nil)
	_ driver.ClientLister      = (*controller)(nil)
)

func (s *controller) Close() { s.c.logout() }

func (s *controller) allSites(ctx context.Context) ([]site, error) {
	return s.sites.Get(ctx, sitesFor, func(ctx context.Context) ([]site, error) {
		var l list[site]
		if err := s.c.get(ctx, "/api/self/sites", &l); err != nil {
			return nil, err
		}
		if len(l) == 0 {
			return nil, errors.New("the UniFi account sees no sites")
		}
		sort.SliceStable(l, func(i, j int) bool { return strings.ToLower(l[i].title()) < strings.ToLower(l[j].title()) })
		return l, nil
	})
}

func siteAPI(site, rest string) string { return "/api/s/" + url.PathEscape(site) + "/" + rest }

func (s *controller) siteDevices(name string) *siteDevices {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bySite[name]
	if d == nil {
		d = &siteDevices{}
		s.bySite[name] = d
	}
	return d
}

func (s *controller) devices(ctx context.Context, site string) (*fleet, error) {
	return s.siteDevices(site).Get(ctx, freshFor, func(ctx context.Context) (*fleet, error) {
		var l list[*device]
		if err := s.c.get(ctx, siteAPI(site, "stat/device"), &l); err != nil {
			return nil, err
		}
		f := &fleet{byMAC: map[string]*device{}}
		for _, d := range l {
			if d == nil || d.MAC == "" {
				continue
			}
			f.list = append(f.list, d)
			f.byMAC[mac(d.MAC)] = d
		}
		return f, nil
	})
}

func (s *controller) stations(ctx context.Context, site string) ([]station, error) {
	var l list[station]
	err := s.c.get(ctx, siteAPI(site, "stat/sta"), &l)
	return l, err
}

func (s *controller) sysinfo(ctx context.Context) (sysinfo, error) {
	return s.info.Get(ctx, freshFor, func(ctx context.Context) (sysinfo, error) {
		sites, err := s.allSites(ctx)
		if err != nil {
			return sysinfo{}, err
		}
		var l list[sysinfo]
		if err := s.c.get(ctx, siteAPI(string(sites[0].Name), "stat/sysinfo"), &l); err != nil || len(l) == 0 {
			return sysinfo{}, err
		}
		return l[0], nil
	})
}

func (s *controller) Facts(ctx context.Context) (model.Facts, error) {
	i, err := s.sysinfo(ctx)
	if err != nil {
		return model.Facts{}, err
	}
	f := model.Facts{Vendor: "Ubiquiti", Model: "UniFi Network Server", Firmware: string(i.Version), Hostname: string(i.Hostname), Extra: map[string]string{}}
	if i.Hardware != "" {
		f.Model = modelName(string(i.Hardware))
	}
	if f.Hostname == "" {
		f.Hostname = string(i.Name)
	}
	if i.Console != "" {
		f.Extra["UniFi OS"] = string(i.Console)
	}
	if i.Timezone != "" {
		f.Extra["Time zone"] = string(i.Timezone)
	}
	if sites, err := s.allSites(ctx); err == nil && len(sites) > 1 {
		f.Extra["UniFi sites"] = strconv.Itoa(len(sites))
	}
	return f, nil
}

func (s *controller) Health(ctx context.Context) (model.Health, error) {
	i, err := s.sysinfo(ctx)
	return model.Health{UptimeSec: int64(i.Uptime.V)}, err
}

// each asks about every site, a few at a time, and gives the answers in the order of the sites.
func each[T any](ctx context.Context, sites []site, ask func(context.Context, site) (T, error)) ([]T, error) {
	out, errs := make([]T, len(sites)), make([]error, len(sites))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, st := range sites {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i], errs[i] = ask(ctx, st)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			if len(sites) > 1 {
				err = fmt.Errorf("%s: %w", sites[i].title(), err)
			}
			return nil, err
		}
	}
	return out, nil
}

func (s *controller) Managed(ctx context.Context) ([]driver.ManagedDevice, error) {
	sites, err := s.allSites(ctx)
	if err != nil {
		return nil, err
	}
	fleets, err := each(ctx, sites, func(ctx context.Context, st site) (*fleet, error) { return s.devices(ctx, string(st.Name)) })
	if err != nil {
		return nil, err
	}
	out := []driver.ManagedDevice{}
	for i, f := range fleets {
		for _, d := range f.list {
			if !d.Adopted {
				continue
			}
			m := driver.ManagedDevice{Ref: string(sites[i].Name) + "/" + mac(d.MAC), Name: d.title(), Site: sites[i].title(), Kind: kind(d.Type),
				Model: modelName(string(d.Model)), MAC: mac(d.MAC), Address: d.address(), Firmware: string(d.Version), State: model.StateOnline}
			if err := d.check(time.Now()); err != nil {
				m.State, m.Note = driver.Classify(err), driver.Describe(err)
			}
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *controller) OpenManaged(ref string) (driver.Session, error) {
	st, m, ok := strings.Cut(ref, "/")
	if !ok || st == "" || m == "" {
		return nil, fmt.Errorf("bad device reference %q", ref)
	}
	return &managed{ctl: s, site: st, mac: m}, nil
}

// ClientCount is everybody at every site.
func (s *controller) ClientCount(ctx context.Context) (int, error) {
	sites, err := s.allSites(ctx)
	if err != nil {
		return 0, err
	}
	lists, err := each(ctx, sites, func(ctx context.Context, st site) ([]station, error) { return s.stations(ctx, string(st.Name)) })
	n := 0
	for _, l := range lists {
		n += len(l)
	}
	return n, err
}

func (s *controller) Clients(ctx context.Context) ([]model.Client, error) {
	sites, err := s.allSites(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := each(ctx, sites, func(ctx context.Context, st site) ([]model.Client, error) {
		l, err := s.siteClients(ctx, string(st.Name), nil)
		if err != nil {
			return nil, err
		}
		return s.withBlocked(ctx, string(st.Name), "", l), nil
	})
	if err != nil {
		return nil, err
	}
	out := []model.Client{}
	for _, l := range lists {
		out = append(out, l...)
	}
	sortClients(out)
	return out, nil
}

func (s *controller) command(ctx context.Context, site string, body map[string]any) error {
	return s.c.call(ctx, http.MethodPost, siteAPI(site, "cmd/devmgr"), body, nil)
}
