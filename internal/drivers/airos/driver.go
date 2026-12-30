// Package airos is the driver for Ubiquiti airMAX radios themselves (airOS 8, and airOS 6 and 5), for
// networks without a UISP server: state, radio link, stations, restart and SSH.
package airos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/nms"
	"nettoolbox/internal/model"
)

func init() { driver.Register(Driver{}) }

const freshFor = 2 * time.Second // one answer for everything a poll asks

type Driver struct{}

func (Driver) Info() driver.Info {
	return driver.Info{
		ID:     "airos",
		Vendor: "Ubiquiti",
		Name:   "airOS",
		Port:   443,
		Reach:  "the radio's web port (HTTPS 443 by default)",
		Fields: []driver.Field{
			{Key: "username", Label: "Username", Type: "text", Default: "ubnt", Required: true},
			{Key: "password", Label: "Password", Type: "password", Required: true, Secret: true},
			{Key: "https", Label: "HTTPS", Type: "bool", Default: true,
				Help: "Turn off only for an old radio that does not have it: the password then travels unprotected"},
			{Key: "verifyTLS", Label: "Check the certificate", Type: "bool", Default: false,
				Help: "airOS makes a certificate of its own; turn on when the radio has a trusted one"},
		},
	}
}

func (Driver) Open(t driver.Target) (driver.Session, error) {
	c, err := newClient(t)
	if err != nil {
		return nil, err
	}
	s := &session{c: c}
	s.now.Limit = 45 * time.Second
	return s, nil
}

type session struct {
	c   *client
	now nms.Cached[*status]

	noStations, noCounters atomic.Bool // this radio has no such page
}

var (
	_ driver.InterfaceLister = (*session)(nil)
	_ driver.RadioLister     = (*session)(nil)
	_ driver.ClientLister    = (*session)(nil)
	_ driver.ClientCounter   = (*session)(nil)
	_ driver.NeighborLister  = (*session)(nil)
	_ driver.Rebooter        = (*session)(nil)
	_ driver.Shell           = (*session)(nil)
	_ driver.Lacking         = (*session)(nil)
)

func (s *session) Close() { s.c.logout() }

func (s *session) ShellTarget() driver.ShellTarget {
	return driver.ShellTarget{Host: s.c.base.Hostname(), Port: 22, User: s.c.user, Password: s.c.pass}
}

func (s *session) status(ctx context.Context) (*status, error) {
	return s.now.Get(ctx, freshFor, func(ctx context.Context) (*status, error) {
		var st status
		if err := s.c.get(ctx, "/status.cgi", &st); err != nil {
			return nil, err
		}
		if st.Host.V.Version == "" && st.Host.V.Model == "" {
			return nil, errors.New("this is not an answer of airOS")
		}
		if s.c.isOld() {
			s.more(ctx, &st)
		}
		return &st, nil
	})
}

// more reads what airOS 6 keeps on other pages. Not every version has them, and it goes without.
func (s *session) more(ctx context.Context, st *status) {
	if len(st.Wireless.V.Stations) == 0 && !s.noStations.Load() {
		if err := s.c.get(ctx, "/sta.cgi", &st.Wireless.V.Stations); errors.Is(err, errNotFound) {
			s.noStations.Store(true)
		}
	}
	if s.noCounters.Load() || slices.ContainsFunc(st.Interfaces, iface.counted) {
		return
	}
	var l struct {
		Interfaces list[iface] `json:"interfaces"`
	}
	if err := s.c.get(ctx, "/iflist.cgi", &l); errors.Is(err, errNotFound) {
		s.noCounters.Store(true)
	}
	for _, more := range l.Interfaces {
		for i := range st.Interfaces {
			if st.Interfaces[i].Name == more.Name {
				st.Interfaces[i].Stats = more.Stats
			}
		}
	}
}

func (i iface) counted() bool { return i.Status.V.Rx.OK || i.Stats.V.Rx.OK }

func (s *session) Facts(ctx context.Context) (model.Facts, error) {
	st, err := s.status(ctx)
	if err != nil {
		return model.Facts{}, err
	}
	h, w := st.Host.V, st.Wireless.V
	f := model.Facts{Vendor: "Ubiquiti", Model: string(h.Model), Hostname: string(h.Hostname),
		Firmware: strings.TrimPrefix(string(h.Version), "v"), Extra: map[string]string{}}
	for _, name := range []text{"br0", "eth0", "ath0"} {
		for _, i := range st.Interfaces {
			if i.Name == name && f.MAC == "" {
				f.MAC = mac(i.MAC)
			}
		}
	}
	add := func(k, v string) {
		if v != "" {
			f.Extra[k] = v
		}
	}
	add("Mode", w.modeText())
	add("SSID", string(w.SSID))
	add("Security", string(w.Security))
	add("Network", map[text]string{"bridge": "Bridge", "router": "Router", "soho": "SOHO router"}[h.Role])
	add("Board", string(h.Prefix))
	if w.station() {
		add("Access point", mac(w.APMAC))
	}
	if g := st.GPS.V; g.Fix.V > 0 && g.Lat.OK && g.Lon.OK {
		f.Location = strconv.FormatFloat(g.Lat.V, 'f', 5, 64) + ", " + strconv.FormatFloat(g.Lon.V, 'f', 5, 64)
		add("Location", f.Location)
	}
	return f, nil
}

func (s *session) Health(ctx context.Context) (model.Health, error) {
	st, err := s.status(ctx)
	if err != nil {
		return model.Health{}, err
	}
	d := st.Host.V
	h := model.Health{UptimeSec: int64(d.Uptime.V), CPUPct: d.CPU.Ptr()}
	if d.Total.V > 0 && d.Free.OK {
		used := d.Total.V - d.Free.V
		h.MemPct, h.MemTotalMB, h.MemUsedMB = model.F(100*used/d.Total.V), model.F(d.Total.V/(1<<20)), model.F(used/(1<<20))
	}
	if d.Temp.V != 0 { // 0 stands for no sensor
		h.TempC = d.Temp.Ptr()
	}
	return h, nil
}

func (s *session) Interfaces(ctx context.Context) ([]model.Interface, error) {
	st, err := s.status(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.Interface{}
	for _, p := range st.Interfaces {
		if p.Name == "" || p.Name == "lo" {
			continue
		}
		v := p.Status.V
		i := model.Interface{ID: string(p.Name), Name: string(p.Name), Up: p.Enabled == nil || bool(*p.Enabled),
			RxBytes: v.Rx.Count(), TxBytes: v.Tx.Count(), Uncounted: !p.counted(), MAC: mac(p.MAC)}
		if p.Stats.V.Rx.OK {
			i.RxBytes, i.TxBytes = p.Stats.V.Rx.Count(), p.Stats.V.Tx.Count()
		}
		switch {
		case strings.HasPrefix(i.ID, "eth"):
			i.Type = "Ethernet"
			if i.Up = i.Up && bool(v.Plugged); i.Up { // of the others airOS says that nothing is plugged in
				i.SpeedMbps = int(v.Speed.V)
			}
		case strings.HasPrefix(i.ID, "ath"):
			i.Type = "Wireless"
		case strings.HasPrefix(i.ID, "br"):
			i.Type = "Bridge"
		}
		if v.IP != "" && v.IP != "0.0.0.0" {
			i.Addrs = []string{string(v.IP)}
		}
		out = append(out, i)
	}
	return out, nil
}

func (s *session) Radios(ctx context.Context) ([]model.Radio, error) {
	st, err := s.status(ctx)
	if err != nil {
		return nil, err
	}
	w := st.Wireless.V
	if w.Frequency.V <= 0 {
		return nil, nil
	}
	positive := func(n num, div float64) *float64 {
		if n.V <= 0 {
			return nil
		}
		return model.F(n.V / div)
	}
	r := model.Radio{ID: "radio", Band: band(w.Frequency.V), FrequencyMHz: w.Frequency.V, WidthMHz: int(w.Width.V), TxPowerDBm: w.Power.Ptr(),
		Clients: w.clients(), DownMbps: positive(w.Polling.V.Down, 1000), UpMbps: positive(w.Polling.V.Up, 1000)}
	signal, distance := w.Signal, w.Distance
	if w.single() && len(w.Stations) == 1 {
		if x := w.Stations[0]; x.Signal.V < 0 {
			signal = x.Signal
			if distance.V <= 0 {
				distance = x.Distance
			}
		}
	}
	if w.single() || len(w.Stations) <= 1 {
		if signal.V < 0 && signal.V > -96 { // -96: nobody is heard
			r.SignalDBm = signal.Ptr()
		}
		r.DistanceM = positive(distance, 1)
	}
	if r.DownMbps == nil && w.station() { // airOS 6 knows the rates, not what the link can carry
		r.DownMbps, r.UpMbps, r.Rates = positive(w.RxRate, 1), positive(w.TxRate, 1), true
	}
	r.QualityPct = positive(w.CCQ, 10)
	return []model.Radio{r}, nil
}

func (w wireless) clients() int {
	if w.station() {
		return 0
	}
	return max(len(w.Stations), int(w.Count.V))
}

func (s *session) ClientCount(ctx context.Context) (int, error) {
	st, err := s.status(ctx)
	if err != nil {
		return 0, err
	}
	if st.Wireless.V.station() {
		return 0, driver.ErrUnsupported
	}
	return st.Wireless.V.clients(), nil
}

// Lacks: a station has an access point, no clients.
func (s *session) Lacks(ctx context.Context) []string {
	st, err := s.status(ctx)
	if err != nil {
		return nil
	}
	if st.Wireless.V.station() {
		return []string{"clients"}
	}
	if !st.Wireless.V.single() {
		return []string{"neighbors"} // they are all clients
	}
	return nil
}

func (x station) name() string {
	return cmp.Or(string(x.Remote.V.Hostname), string(x.Name))
}

func (s *session) Clients(ctx context.Context) ([]model.Client, error) {
	st, err := s.status(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.Client{}
	if st.Wireless.V.station() {
		return out, nil
	}
	for _, x := range st.Wireless.V.Stations {
		c := model.Client{Name: x.name(), IP: ip(x.IP), MAC: mac(x.MAC), Vendor: string(x.Remote.V.Platform), Interface: string(st.Wireless.V.SSID),
			State: model.ClientOnline, Sources: []string{"wifi"}}
		if x.Signal.V < 0 {
			c.Signal = x.Signal.Ptr()
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b model.Client) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

func ip(t text) string {
	if t == "0.0.0.0" {
		return ""
	}
	return string(t)
}

// Neighbors: the radio at the other end of the link.
func (s *session) Neighbors(ctx context.Context) ([]model.Neighbor, error) {
	st, err := s.status(ctx)
	if err != nil {
		return nil, err
	}
	w, out := st.Wireless.V, []model.Neighbor{}
	if !w.single() {
		return out, nil
	}
	for _, x := range w.Stations {
		n := model.Neighbor{Interface: "ath0", Address: ip(x.IP), MAC: mac(x.MAC), Identity: x.name(), Platform: "Ubiquiti",
			Board: string(x.Remote.V.Platform), Version: short(string(x.Remote.V.Version)), Protocols: []string{"airmax"}}
		if x.Remote.V.Uptime.V > 0 {
			up := int64(x.Remote.V.Uptime.V)
			n.UptimeSec = &up
		}
		out = append(out, n)
	}
	if ap := mac(w.APMAC); len(out) == 0 && w.station() && ap != "" {
		out = append(out, model.Neighbor{Interface: "ath0", MAC: ap, Platform: "Ubiquiti", Protocols: []string{"airmax"}})
	}
	return out, nil
}

// short: 8.7.17 of WA.ar934x.v8.7.17.48152.250620.2132.
func short(v string) string {
	if _, rest, ok := strings.Cut(v, ".v"); ok {
		if p := strings.Split(rest, "."); len(p) >= 3 {
			return strings.Join(p[:3], ".")
		}
		return rest
	}
	return strings.TrimPrefix(v, "v")
}

func (s *session) Reboot(ctx context.Context) error {
	r, err := s.c.do(ctx, http.MethodPost, "/reboot.cgi", url.Values{"reboot": {"yes"}})
	s.now.Drop()
	if err != nil {
		return err
	}
	var a struct {
		OK *flag `json:"ok"`
	}
	if json.Unmarshal(r.body, &a) == nil && a.OK != nil && !bool(*a.OK) || !s.c.isOld() && a.OK == nil {
		return &config.WriteError{Message: fmt.Sprintf("The radio did not take the restart (%d)", r.status)}
	}
	return nil
}
