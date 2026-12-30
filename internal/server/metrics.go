package server

import (
	"bytes"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

// GET /metrics: what the monitor measured last, in the text format of Prometheus. Nothing is asked of the
// devices for it, so it costs them nothing how often it is read.
//
// A device that does not answer has only nettoolbox_device_up 0 and its issues: the values it had before
// would look like the ones it has now. What a device does not report is left out, never 0.

// gauges collects the samples of each metric together, as the format wants them.
type gauges struct {
	order []string
	by    map[string]*bytes.Buffer
}

func (g *gauges) add(name, kind, help string, labels []string, v float64) {
	b := g.by[name]
	if b == nil {
		b = &bytes.Buffer{}
		b.WriteString("# HELP " + name + " " + help + "\n# TYPE " + name + " " + kind + "\n")
		g.by[name] = b
		g.order = append(g.order, name)
	}
	b.WriteString(name)
	for i := 0; i+1 < len(labels); i += 2 {
		b.WriteByte("{,"[min(i, 1)])
		b.WriteString(labels[i] + `="` + labelText.Replace(strings.ToValidUTF8(labels[i+1], "\uFFFD")) + `"`)
	}
	if len(labels) > 1 {
		b.WriteByte('}')
	}
	b.WriteString(" " + strconv.FormatFloat(v, 'g', -1, 64) + "\n")
}

var labelText = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func (g *gauges) gauge(name, help string, labels []string, v float64) {
	g.add("nettoolbox_"+name, "gauge", help, labels, v)
}

// maybe leaves out what the device does not tell. scale turns it into the base unit.
func (g *gauges) maybe(name, help string, labels []string, v *float64, scale float64) {
	if v != nil {
		g.gauge(name, help, labels, *v*scale)
	}
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	g := &gauges{by: map[string]*bytes.Buffer{}}
	g.gauge("build_info", "The version of NetToolBox.", []string{"version", s.opt.Version, "goversion", runtime.Version()}, 1)
	g.gauge("start_time_seconds", "When NetToolBox was started, Unix time.", nil, float64(s.started.Unix()))
	v := who(r)
	for _, d := range s.opt.Store.List() {
		if v.Sees(d.Site) {
			g.device(d, s.opt.Monitor.Last(d.ID))
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	for _, name := range g.order {
		w.Write(g.by[name].Bytes())
	}
}

func (g *gauges) device(d inventory.Device, s model.Snapshot) {
	// The id stays when a device is renamed; the name is there to be read.
	is := func(more ...string) []string {
		return append([]string{"id", d.ID, "device", d.Name, "site", d.Site}, more...)
	}
	base := is()

	var f model.Facts
	if s.Facts != nil {
		f = *s.Facts
	}
	g.gauge("device_info", "What a device is. Always 1.", is("group", d.Group, "driver", d.Driver, "vendor", f.Vendor, "model", f.Model, "firmware", f.Firmware), 1)

	switch s.State {
	case model.StateUnknown, model.StateNoController: // not asked yet, or nobody there to ask: neither up nor down
	case model.StateOnline:
		g.gauge("device_up", "Whether NetToolBox can read the device: 0 also when it refuses the login.", base, 1)
	default:
		g.gauge("device_up", "Whether NetToolBox can read the device: 0 also when it refuses the login.", base, 0)
	}
	if !s.CheckedAt.IsZero() {
		g.gauge("device_checked_timestamp_seconds", "When the device was asked last, Unix time.", base, float64(s.CheckedAt.UnixMilli())/1000)
	}
	var kinds []string
	for _, i := range s.Issues {
		if !slices.Contains(kinds, i.Kind) {
			kinds = append(kinds, i.Kind)
			g.gauge("device_issue", "What needs attention on a device. 1 while it lasts.", is("kind", i.Kind, "level", i.Level), 1)
		}
	}
	if s.State != model.StateOnline {
		return
	}

	if s.LatencyMs > 0 {
		g.gauge("device_response_seconds", "How long the device took to answer.", base, float64(s.LatencyMs)/1000)
	}
	if h := s.Health; h != nil {
		if h.UptimeSec > 0 {
			g.gauge("device_uptime_seconds", "Time since the device started.", base, float64(h.UptimeSec))
		}
		g.maybe("device_cpu_usage_ratio", "How busy the processor is, 0 to 1.", base, h.CPUPct, 0.01)
		g.maybe("device_load1", "Load average over a minute.", base, h.Load1, 1)
		g.maybe("device_memory_usage_ratio", "How much of the memory is used, 0 to 1.", base, h.MemPct, 0.01)
		g.maybe("device_memory_total_bytes", "Memory of the device.", base, h.MemTotalMB, 1<<20)
		g.maybe("device_memory_used_bytes", "Memory in use.", base, h.MemUsedMB, 1<<20)
		g.maybe("device_temperature_celsius", "Temperature of the device.", base, h.TempC, 1)
	}
	if s.Clients != nil {
		g.gauge("device_clients", "Clients connected to the device.", base, float64(*s.Clients))
	}

	names := namer{}
	for _, i := range s.Interfaces {
		l := is("interface", names.of(i.Name, i.ID))
		g.gauge("interface_up", "Whether the interface has a link.", l, flag(i.Up))
		if !i.Uncounted {
			g.add("nettoolbox_interface_receive_bytes_total", "counter", "Bytes received.", l, float64(i.RxBytes))
			g.add("nettoolbox_interface_transmit_bytes_total", "counter", "Bytes sent.", l, float64(i.TxBytes))
		}
		if i.SpeedMbps > 0 {
			g.gauge("interface_speed_bits_per_second", "Speed of the link.", l, float64(i.SpeedMbps)*1e6)
		}
		g.maybe("interface_poe_watts", "Power the port feeds.", l, i.PoEWatts, 1)
	}

	names = namer{}
	for _, m := range s.Modems {
		l := is("modem", names.of(m.Name, m.ID))
		g.gauge("modem_connected", "Whether the modem has a data connection.", l, flag(m.Connected()))
		g.gauge("modem_info", "What the modem is connected to. Always 1.", append(slices.Clone(l), "operator", m.Operator, "network", m.Network, "band", m.Band), 1)
		g.maybe("modem_rsrp_dbm", "Signal power, RSRP.", l, m.RSRP, 1)
		g.maybe("modem_rsrq_db", "Signal quality, RSRQ.", l, m.RSRQ, 1)
		g.maybe("modem_rssi_dbm", "Received power, RSSI.", l, m.RSSI, 1)
		g.maybe("modem_sinr_db", "Signal to noise, SINR.", l, m.SINR, 1)
		g.maybe("modem_temperature_celsius", "Temperature of the modem.", l, m.TempC, 1)
	}

	names = namer{}
	for _, x := range s.Radios {
		l := is("radio", names.of(x.ID, x.Band), "band", x.Band)
		g.gauge("radio_clients", "Clients of the radio.", l, float64(x.Clients))
		g.maybe("radio_signal_dbm", "Signal of the other end of the link.", l, x.SignalDBm, 1)
		g.maybe("radio_busy_ratio", "How much of the time the channel is in use, 0 to 1.", l, x.BusyPct, 0.01)
		g.maybe("radio_downlink_bits_per_second", "What the link can carry down.", l, x.DownMbps, 1e6)
		g.maybe("radio_uplink_bits_per_second", "What the link can carry up.", l, x.UpMbps, 1e6)
	}
}

func flag(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

// namer keeps the names within a device apart: Prometheus refuses the same series twice.
type namer map[string]bool

func (n namer) of(name, other string) string {
	if name == "" {
		name, other = other, name
	}
	if n[name] && other != "" {
		name += " (" + other + ")"
	}
	for base, i := name, 2; n[name]; i++ {
		name = base + " #" + strconv.Itoa(i)
	}
	n[name] = true
	return name
}
