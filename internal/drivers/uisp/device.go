package uisp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

// managed is one device, as UISP tells about it.
type managed struct {
	ctl *controller
	id  string
}

var (
	_ driver.InterfaceLister = (*managed)(nil)
	_ driver.RadioLister     = (*managed)(nil)
	_ driver.ClientLister    = (*managed)(nil)
	_ driver.ClientCounter   = (*managed)(nil)
	_ driver.NeighborLister  = (*managed)(nil)
	_ driver.Rebooter        = (*managed)(nil)
	_ driver.LogReader       = (*managed)(nil)
	_ driver.Lacking         = (*managed)(nil)
)

func (m *managed) Close() {} // the login is the controller's

func (m *managed) network(ctx context.Context) (*network, error) {
	n, err := m.ctl.network(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", driver.ErrNoController, err)
	}
	return n, nil
}

func (m *managed) device(ctx context.Context) (*device, error) {
	n, err := m.network(ctx)
	if err != nil {
		return nil, err
	}
	d := n.byID[m.id]
	if d == nil {
		return nil, errors.New("UISP does not list this device any more; it was removed there")
	}
	return d, nil
}

// Lacks: only access points have clients, and of a device UISP merely pings nothing is known.
func (m *managed) Lacks(ctx context.Context) []string {
	d, err := m.device(ctx)
	if err != nil {
		return nil
	}
	var l []string
	if d.blackBox() {
		l = append(l, "reboot")
	}
	if len(d.Interfaces) == 0 {
		l = append(l, "interfaces")
	}
	if _, err := m.ClientCount(ctx); err != nil && d.Ident.V.Role != "ap" {
		l = append(l, "clients")
	}
	return l
}

func plain(n num) string { return strconv.FormatFloat(n.V, 'f', -1, 64) }

func (m *managed) Facts(ctx context.Context) (model.Facts, error) {
	d, err := m.device(ctx)
	if err != nil {
		return model.Facts{}, err
	}
	i, o, a := d.Ident.V, d.Overview.V, d.Attributes.V
	f := model.Facts{Vendor: "Ubiquiti", Model: d.model(), Hostname: string(i.Hostname), Serial: string(i.Serial), MAC: mac(i.MAC),
		Firmware: first(i.Firmware, d.Firmware.V.Current), Address: address(d.IP), Extra: map[string]string{"Kind": d.kind()}}
	if d.blackBox() {
		f.Vendor = "Other"
	}
	if l := d.Firmware.V.Latest; l != "" && string(l) != f.Firmware && l != d.Firmware.V.Current {
		f.Extra["Firmware offered"] = string(l)
	}
	if d.customer() {
		f.Extra["Customer"] = string(i.Site.V.Name)
	}
	if s := d.site(); s != "" {
		f.Extra["UISP site"] = s
	}
	if a.SSID != "" {
		f.Extra["SSID"] = string(a.SSID)
	}
	if a.AP.V.Name != "" {
		f.Extra["Access point"] = string(a.AP.V.Name)
	}
	if o.Voltage.V > 0 {
		f.Extra["Voltage"] = plain(o.Voltage) + " V"
	}
	if o.Battery.V > 0 {
		f.Extra["Battery"] = plain(o.Battery) + "%"
		if o.OnBatt {
			f.Extra["Battery"] += ", in use"
		}
	}
	if d.Meta.V.Maintenance {
		f.Extra["Maintenance"] = "set in UISP"
	}
	return f, nil
}

func (m *managed) Health(ctx context.Context) (model.Health, error) {
	d, err := m.device(ctx)
	if err != nil {
		return model.Health{}, err
	}
	if err := d.check(time.Now()); err != nil {
		return model.Health{}, err
	}
	o := d.Overview.V
	h := model.Health{UptimeSec: int64(o.Uptime.V), CPUPct: o.CPU.Ptr(), MemPct: o.RAM.Ptr()}
	if o.Temp.V != 0 { // 0 stands for no sensor
		h.TempC = o.Temp.Ptr()
	}
	return h, nil
}

func (m *managed) Interfaces(ctx context.Context) ([]model.Interface, error) {
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	l := slices.Clone(d.Interfaces)
	slices.SortStableFunc(l, func(a, b iface) int { return cmp.Compare(a.Ident.V.Position.V, b.Ident.V.Position.V) })
	out, seen := []model.Interface{}, map[string]bool{}
	for _, p := range l {
		n, st := p.Ident.V, p.Status.V
		id := first(n.Name, n.Display)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		i := model.Interface{ID: id, Name: first(n.About, n.Display, n.Name), Type: typeText(string(n.Type)),
			Up:     (p.Enabled == nil || bool(*p.Enabled)) && (bool(st.Plugged) || st.Status == "active"),
			Uplink: n.Name != "" && n.Name == d.Ident.V.WAN, RxBytes: p.Stats.V.Rx.Count(), TxBytes: p.Stats.V.Tx.Count(),
			PoEWatts: p.Stats.V.PoE.Ptr(), CountedAt: d.counted}
		if i.Up {
			i.SpeedMbps = p.mbps()
		}
		for _, a := range p.Addrs {
			if a.CIDR != "" {
				i.Addrs = append(i.Addrs, string(a.CIDR))
			}
		}
		out = append(out, i)
	}
	return out, nil
}

func typeText(t string) string {
	switch t {
	case "eth", "ethernet":
		return "Ethernet"
	case "wlan":
		return "Wireless"
	case "sfp", "vlan", "pppoe", "lag", "pon":
		return strings.ToUpper(t)
	}
	return t
}

func (m *managed) Radios(ctx context.Context) ([]model.Radio, error) {
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	o := d.Overview.V
	if o.Frequency.V <= 0 {
		return nil, nil
	}
	positive := func(n num, div float64) *float64 {
		if n.V <= 0 {
			return nil
		}
		return model.F(n.V / div)
	}
	r := model.Radio{ID: "radio", Band: band(o.Frequency.V), FrequencyMHz: o.Frequency.V, WidthMHz: int(o.Width.V), TxPowerDBm: o.Power.Ptr(),
		DownMbps: positive(o.Down, 1e6), UpMbps: positive(o.Up, 1e6), DistanceM: positive(o.Distance, 1)}
	if n, err := m.ClientCount(ctx); err == nil {
		r.Clients = n
	}
	if o.Signal.V < 0 { // 0: nobody is heard
		r.SignalDBm = o.Signal.Ptr()
	}
	return []model.Radio{r}, nil
}

func (m *managed) ClientCount(ctx context.Context) (int, error) {
	d, err := m.device(ctx)
	if err != nil {
		return 0, err
	}
	if d.Ident.V.Role == "station" || !d.Overview.V.Stations.OK {
		return 0, driver.ErrUnsupported
	}
	return int(d.Overview.V.Stations.V), nil
}

// Clients of an access point are the stations at the other end of its links. The access point lists
// them, and those UISP manages name their access point.
func (m *managed) Clients(ctx context.Context) ([]model.Client, error) {
	n, err := m.network(ctx)
	if err != nil {
		return nil, err
	}
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	out, seen := []model.Client{}, map[string]bool{}
	add := func(c model.Client, signal num) {
		if seen[c.MAC] && c.MAC != "" {
			return
		}
		seen[c.MAC] = true
		if signal.V < 0 {
			c.Signal = signal.Ptr()
		}
		c.Sources = []string{"wifi"}
		out = append(out, c)
	}
	known := func(o *device) model.Client {
		c := model.Client{Name: o.title(), IP: address(o.IP), MAC: mac(o.Ident.V.MAC), Vendor: o.model(),
			Interface: string(d.Attributes.V.SSID), State: model.ClientOnline}
		if o.check(time.Now()) != nil {
			c.State = model.ClientOffline
		}
		return c
	}
	for _, i := range d.Interfaces {
		for _, st := range i.Stations {
			if o := n.byMAC[mac(st.MAC)]; o != nil && st.MAC != "" {
				add(known(o), st.Signal)
				continue
			}
			c := model.Client{Name: string(st.Name), IP: address(st.IP), MAC: mac(st.MAC), Vendor: string(st.Model),
				Interface: first(d.Attributes.V.SSID, i.Ident.V.Name), State: model.ClientOnline}
			if st.Connected != nil && !bool(*st.Connected) {
				c.State = model.ClientOffline
			}
			add(c, st.Signal)
		}
	}
	for _, o := range n.list {
		if string(o.Attributes.V.AP.V.ID) == m.id && o.adopted() {
			add(known(o), o.Overview.V.Signal)
		}
	}
	slices.SortStableFunc(out, func(a, b model.Client) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// Neighbors are the other ends of the links UISP draws on its map.
func (m *managed) Neighbors(ctx context.Context) ([]model.Neighbor, error) {
	n, err := m.network(ctx)
	if err != nil {
		return nil, err
	}
	links, err := m.ctl.links.Get(ctx, linksFor, func(ctx context.Context) ([]dataLink, error) {
		var l list[dataLink]
		err := m.ctl.c.get(ctx, "/data-links", &l)
		return l, err
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", driver.ErrNoController, err)
	}
	out := []model.Neighbor{}
	for _, l := range links {
		here, there := l.From.V, l.To.V
		if string(there.Device.V.Ident.V.ID) == m.id {
			here, there = there, here
		}
		id := string(there.Device.V.Ident.V.ID)
		if string(here.Device.V.Ident.V.ID) != m.id || id == m.id {
			continue
		}
		x := model.Neighbor{Interface: string(here.Port.V.Ident.V.Name), RemotePort: string(there.Port.V.Ident.V.Name),
			Identity: first(there.Device.V.Ident.V.Name, there.Site.V.Ident.V.Name), Protocols: []string{"uisp"}}
		if o := n.byID[id]; o != nil {
			x.Identity, x.Address, x.MAC, x.Platform, x.Board = o.title(), address(o.IP), mac(o.Ident.V.MAC), "Ubiquiti", o.model()
			x.Version, x.Caps = first(o.Ident.V.Firmware, o.Firmware.V.Current), strings.ToLower(o.kind())
		}
		if x.Identity != "" {
			out = append(out, x)
		}
	}
	return out, nil
}

func (m *managed) Reboot(ctx context.Context) error {
	d, err := m.device(ctx)
	if err != nil {
		return err
	}
	if err := d.check(time.Now()); err != nil {
		return err
	}
	if d.blackBox() {
		return &config.WriteError{Message: "UISP only watches this device and cannot restart it"}
	}
	err = m.ctl.c.call(ctx, http.MethodPost, "/devices/"+url.PathEscape(m.id)+"/restart", nil, nil)
	m.ctl.all.Drop()
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return &config.WriteError{Message: "This version of UISP does not restart the device on request. Do it on UISP's own pages"}
	}
	return err
}
