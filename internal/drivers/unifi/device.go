package unifi

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/nms"
	"nettoolbox/internal/model"
)

// managed is one access point, switch or gateway, as its controller tells about it.
type managed struct {
	ctl       *controller
	site, mac string
}

var (
	_ driver.InterfaceLister = (*managed)(nil)
	_ driver.RadioLister     = (*managed)(nil)
	_ driver.ClientLister    = (*managed)(nil)
	_ driver.ClientCounter   = (*managed)(nil)
	_ driver.NeighborLister  = (*managed)(nil)
	_ driver.Rebooter        = (*managed)(nil)
)

func (m *managed) Close() {} // the login is the controller's

func (m *managed) fleet(ctx context.Context) (*fleet, error) {
	f, err := m.ctl.devices(ctx, m.site)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", driver.ErrNoController, err)
	}
	return f, nil
}

func (m *managed) device(ctx context.Context) (*device, error) {
	f, err := m.fleet(ctx)
	if err != nil {
		return nil, err
	}
	d := f.byMAC[m.mac]
	if d == nil {
		return nil, errors.New("the controller does not list this device any more; it was removed there or moved to another site")
	}
	return d, nil
}

func (d *device) title() string {
	if d.Name != "" {
		return string(d.Name)
	}
	return modelName(string(d.Model)) + " " + mac(d.MAC)
}

// check: nil when the controller is in touch with the device.
func (d *device) check(now time.Time) error {
	why := ""
	switch int(d.State.V) {
	case 1, 3, 5: // connected; firmware the controller does not match; being provisioned
		return nil
	case 0:
		why = "its controller has lost it"
		if d.LastSeen.V > 0 {
			why += ", last heard from " + nms.Age(now.Sub(time.Unix(int64(d.LastSeen.V), 0))) + " ago"
		}
	case 4:
		why = "it is installing firmware"
	case 6:
		why = "it missed its last reports to the controller"
	case 11:
		why = "it has no way to the gateway (isolated)"
	case 2, 7:
		return errors.New("not adopted by the controller yet")
	case 8:
		return errors.New("being removed from the controller")
	case 9:
		return errors.New("the controller and the device do not understand each other (inform error)")
	case 10:
		return errors.New("its adoption failed")
	default:
		return fmt.Errorf("the controller gives a state NetToolBox does not know (%d)", int(d.State.V))
	}
	return fmt.Errorf("%w: %s", driver.ErrUnreachable, why)
}

func (m *managed) Facts(ctx context.Context) (model.Facts, error) {
	d, err := m.device(ctx)
	if err != nil {
		return model.Facts{}, err
	}
	f := model.Facts{Vendor: "Ubiquiti", Model: modelName(string(d.Model)), Hostname: string(d.Name), Serial: string(d.Serial), MAC: mac(d.MAC),
		Firmware: string(d.Version), Kernel: string(d.Kernel), Address: d.address(), Extra: map[string]string{"Kind": kind(d.Type)}}
	if d.CanNew && d.NewFW != "" {
		f.Extra["Firmware offered"] = string(d.NewFW)
	}
	if d.Locating != nil {
		on := bool(*d.Locating)
		f.Locating = &on
	}
	if up := d.Uplink.V; up.MAC != "" {
		if fl, err := m.fleet(ctx); err == nil {
			if o := fl.byMAC[mac(up.MAC)]; o != nil {
				f.Extra["Uplink"] = o.title()
				if up.Type == "wireless" {
					f.Extra["Uplink"] += ", wireless"
				} else if up.RemotePort.V > 0 {
					f.Extra["Uplink"] += ", port " + strconv.Itoa(int(up.RemotePort.V))
				}
			}
		}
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
	st, sys := d.Stats.V, d.Sys.V
	h := model.Health{UptimeSec: int64(d.Uptime.V), CPUPct: st.CPU.Ptr(), MemPct: st.Mem.Ptr()}
	if !d.Uptime.OK {
		h.UptimeSec = int64(st.Uptime.V)
	}
	if h.MemPct == nil && sys.MemTotal.V > 0 && sys.MemUsed.OK {
		h.MemPct = model.F(sys.MemUsed.V / sys.MemTotal.V * 100)
	}
	if d.HasTemp {
		h.TempC = d.Temp.Ptr()
	}
	for _, t := range d.Temps {
		if h.TempC == nil || strings.EqualFold(string(t.Name), "CPU") {
			h.TempC = t.Value.Ptr()
		}
	}
	return h, nil
}

func bps(n num) *float64 {
	if !n.OK || n.V < 0 {
		return nil
	}
	return model.F(n.V * 8)
}

func (p port) id() string {
	switch {
	case p.Idx.OK:
		return "Port " + strconv.Itoa(int(p.Idx.V))
	case p.Ifname != "":
		return string(p.Ifname)
	}
	return string(p.Name)
}

func (m *managed) Interfaces(ctx context.Context) ([]model.Interface, error) {
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	at := time.Time{}
	if d.LastSeen.V > 0 {
		at = time.Unix(int64(d.LastSeen.V), 0)
	}
	out := []model.Interface{}
	seen := map[string]bool{}
	add := func(i model.Interface) {
		if i.ID == "" || seen[i.ID] {
			return
		}
		seen[i.ID] = true
		i.CountedAt = at
		out = append(out, i)
	}
	for _, p := range d.Ports {
		i := model.Interface{ID: p.id(), Name: string(p.Name), Type: string(p.Media), Up: bool(p.Up), Uplink: bool(p.Uplink),
			RxBytes: p.Rx.Count(), TxBytes: p.Tx.Count(), RxBps: bps(p.RxRate), TxBps: bps(p.TxRate)}
		if p.Up {
			i.SpeedMbps = int(p.Speed.V)
		}
		if p.HasPoE {
			i.PoEWatts = model.F(p.PoE.V)
			i.PoEMode = d.poeMode(p)
		}
		ip := string(p.IP)
		for _, w := range []struct{ IP, Ifname, Gateway text }{d.WAN1.V, d.WAN2.V} {
			if ip == "" && w.Ifname != "" && w.Ifname == p.Ifname {
				ip = string(w.IP)
			}
		}
		if ip != "" {
			i.Addrs = []string{ip}
		}
		add(i)
	}
	if up := d.Uplink.V; len(d.Ports) == 0 && up.Name != "" { // an access point with one cable
		typ := "Uplink"
		if up.Type == "wireless" {
			typ = "Wireless uplink"
		}
		i := model.Interface{ID: string(up.Name), Name: string(up.Name), Type: typ, Up: bool(up.Up), Uplink: true,
			RxBytes: up.Rx.Count(), TxBytes: up.Tx.Count(), RxBps: bps(up.RxRate), TxBps: bps(up.TxRate)}
		if up.Up {
			i.SpeedMbps = int(up.Speed.V)
		}
		add(i)
	}
	for _, v := range d.SSIDs {
		if v.ESSID == "" { // the hidden network a mesh uses
			continue
		}
		add(model.Interface{ID: string(v.ESSID) + ", " + bandText(v.Band), Name: string(v.Name), Type: "Wi-Fi", Up: bool(v.Up),
			RxBytes: v.Rx.Count(), TxBytes: v.Tx.Count()})
	}
	return out, nil
}

func (m *managed) Radios(ctx context.Context) ([]model.Radio, error) {
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	var out []model.Radio
	for _, r := range d.Radios {
		o := model.Radio{ID: string(r.Name), Band: bandText(r.Band), Channel: int(r.Channel.V), WidthMHz: int(r.Width.V)}
		for _, a := range d.Air {
			if a.Name != r.Name {
				continue
			}
			if a.Channel.V > 0 { // the one in use; the table above may say "auto"
				o.Channel = int(a.Channel.V)
			}
			o.TxPowerDBm, o.BusyPct, o.Clients = a.Power.Ptr(), a.Busy.Ptr(), int(a.NumSta.V)
			if a.Score.V >= 0 {
				o.Satisfaction = a.Score.Ptr()
			}
		}
		out = append(out, o)
	}
	return out, nil
}

func (m *managed) ClientCount(ctx context.Context) (int, error) {
	d, err := m.device(ctx)
	if err != nil {
		return 0, err
	}
	if !d.NumSta.OK {
		return 0, driver.ErrUnsupported
	}
	return int(d.NumSta.V), nil
}

func (m *managed) Clients(ctx context.Context) ([]model.Client, error) {
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	all := kind(d.Type) == "Gateway" // everyone's way out
	out, err := m.ctl.siteClients(ctx, m.site, func(s station) bool {
		if s.Wired {
			return all || mac(s.Switch) == m.mac
		}
		return all || mac(s.AP) == m.mac
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", driver.ErrNoController, err)
	}
	if !all {
		for i := range out { // the page is this device's, so its name goes without saying
			_, out[i].Interface, _ = strings.Cut(out[i].Interface, " · ")
		}
		return m.ctl.withBlocked(ctx, m.site, m.mac, out), nil
	}
	return m.ctl.withBlocked(ctx, m.site, "", out), nil
}

// siteClients: who is connected at a site. Interface says where: "Hall AP · Office, 5 GHz".
func (s *controller) siteClients(ctx context.Context, site string, want func(station) bool) ([]model.Client, error) {
	l, err := s.stations(ctx, site)
	if err != nil {
		return nil, err
	}
	f, err := s.devices(ctx, site)
	if err != nil {
		return nil, err
	}
	out := []model.Client{}
	for _, st := range l {
		if want != nil && !want(st) {
			continue
		}
		c := st.client(model.ClientOnline)
		at, where := st.AP, string(st.ESSID)
		if st.Wired {
			c.Sources = []string{"wired"}
			at, where = st.Switch, ""
			if st.Port.V > 0 {
				where = "Port " + strconv.Itoa(int(st.Port.V))
			}
		} else {
			c.Sources = []string{"wifi"}
			c.Signal = st.Signal.Ptr()
			if b := bandText(st.Band); b != "" {
				where += ", " + b
			}
		}
		name := ""
		if d := f.byMAC[mac(at)]; d != nil {
			name = d.title()
		}
		c.Interface = name + " · " + where
		if name == "" && where == "" {
			c.Interface = ""
		}
		out = append(out, c)
	}
	sortClients(out)
	return out, nil
}

func sortClients(l []model.Client) {
	slices.SortStableFunc(l, func(a, b model.Client) int {
		x, errX := netip.ParseAddr(a.IP)
		y, errY := netip.ParseAddr(b.IP)
		switch {
		case errX != nil && errY != nil:
			return strings.Compare(a.MAC, b.MAC)
		case errX != nil:
			return 1
		case errY != nil:
			return -1
		}
		return x.Compare(y)
	})
}

func (m *managed) Neighbors(ctx context.Context) ([]model.Neighbor, error) {
	f, err := m.fleet(ctx)
	if err != nil {
		return nil, err
	}
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.Neighbor{}
	add := func(n model.Neighbor) {
		if o := f.byMAC[n.MAC]; o != nil { // one of ours: the controller knows more than the cable tells
			n.Identity, n.Address, n.Platform, n.Board, n.Version = o.title(), o.address(), "UniFi", modelName(string(o.Model)), string(o.Version)
			n.Caps = strings.ToLower(kind(o.Type))
		}
		for i, x := range out {
			if x.MAC != "" && x.MAC == n.MAC && (x.Interface == n.Interface || n.Interface == "") {
				out[i].Protocols = append(out[i].Protocols, n.Protocols...)
				if out[i].RemotePort == "" {
					out[i].RemotePort = n.RemotePort
				}
				return
			}
		}
		out = append(out, n)
	}
	for _, l := range d.LLDP {
		n := model.Neighbor{Interface: string(l.LocalName), RemotePort: string(l.Port), Protocols: []string{"lldp"}}
		if l.LocalIdx.OK && l.LocalIdx.V > 0 {
			n.Interface = "Port " + strconv.Itoa(int(l.LocalIdx.V))
		}
		if id := mac(l.Chassis); l.Subtype == "mac" || strings.Count(id, ":") == 5 {
			n.MAC = id
		} else {
			n.Identity = string(l.Chassis)
		}
		add(n)
	}
	if up := d.Uplink.V; up.MAC != "" {
		n := model.Neighbor{MAC: mac(up.MAC), Interface: string(up.Name), Protocols: []string{"uplink"}}
		if up.PortIdx.V > 0 {
			n.Interface = "Port " + strconv.Itoa(int(up.PortIdx.V))
		}
		if up.Type == "wireless" {
			n.Protocols = []string{"mesh"}
		} else if up.RemotePort.V > 0 {
			n.RemotePort = "Port " + strconv.Itoa(int(up.RemotePort.V))
		}
		add(n)
	}
	return out, nil
}

func (m *managed) Reboot(ctx context.Context) error {
	if _, err := m.device(ctx); err != nil {
		return err
	}
	err := m.ctl.command(ctx, m.site, map[string]any{"cmd": "restart", "mac": m.mac, "reboot_type": "soft"})
	m.ctl.siteDevices(m.site).Drop()
	return err
}

// address is where the device is reached from inside.
func (d *device) address() string {
	if d.LanIP != "" {
		return string(d.LanIP)
	}
	return string(d.IP)
}
