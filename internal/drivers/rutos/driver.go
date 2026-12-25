// Package rutos is the driver for Teltonika routers on RutOS 7.x (RUT, RUTX, RUTM, TRB, TCR ...),
// ported from TeltoBox's RutosClient and Fleet parsing.
package rutos

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

const (
	epDevice     = "/api/system/device/status"
	epUsage      = "/api/system/device/usage/status"
	epModems     = "/api/modems/status"
	epInterfaces = "/api/interfaces/status"
	epReboot     = "/api/system/actions/reboot"
)

func init() { driver.Register(Driver{}) }

type Driver struct{}

func (Driver) Info() driver.Info {
	return driver.Info{
		ID:     "rutos",
		Vendor: "Teltonika",
		Name:   "RutOS",
		Port:   443,
		Reach:  "the device's web port (HTTPS 443 by default)",
		Fields: []driver.Field{
			{Key: "username", Label: "Username", Type: "text", Default: "admin", Required: true},
			{Key: "password", Label: "Password", Type: "password", Required: true, Secret: true},
			{Key: "https", Label: "HTTPS", Type: "bool", Default: true,
				Help: "RutOS 7 answers on HTTPS by default"},
			{Key: "verifyTLS", Label: "Check the certificate", Type: "bool", Default: false,
				Help: "RutOS ships a self-signed certificate; turn on when the router has a trusted one"},
		},
	}
}

func (Driver) Open(t driver.Target) (driver.Session, error) {
	c, err := newClient(t)
	if err != nil {
		return nil, err
	}
	return &session{c: c}, nil
}

type session struct {
	c  *client
	st specState

	scan scanState
}

var (
	_ driver.InterfaceLister = (*session)(nil)
	_ driver.ModemLister     = (*session)(nil)
	_ driver.Rebooter        = (*session)(nil)
)

func (s *session) Close() { s.c.logout() }

func (s *session) Facts(ctx context.Context) (model.Facts, error) {
	f, err := s.readFacts(ctx)
	// TryLock: when the specification is being downloaded right now, it is for this firmware anyway,
	// and polling must not wait for it.
	if err == nil && s.st.mu.TryLock() {
		if s.st.spec != nil && (s.st.firmware != f.Firmware || s.st.model != f.Model) {
			s.st.spec, s.st.tree = nil, nil // another firmware: its settings pages are other ones
		}
		s.st.mu.Unlock()
	}
	return f, err
}

func (s *session) readFacts(ctx context.Context) (model.Facts, error) {
	var d any
	if err := s.c.do(ctx, http.MethodGet, epDevice, nil, &d); err != nil {
		return model.Facts{}, err
	}
	return parseFacts(d), nil
}

func (s *session) Health(ctx context.Context) (model.Health, error) {
	var u any
	if err := s.c.do(ctx, http.MethodGet, epUsage, nil, &u); err != nil {
		return model.Health{}, err
	}
	return parseHealth(u), nil
}

func (s *session) Interfaces(ctx context.Context) ([]model.Interface, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epInterfaces, nil, &v); err != nil {
		return nil, unsupported(err)
	}
	return parseInterfaces(v), nil
}

func (s *session) Modems(ctx context.Context) ([]model.Modem, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epModems, nil, &v); err != nil {
		return nil, unsupported(err)
	}
	return parseModems(v), nil
}

func (s *session) Reboot(ctx context.Context) error {
	return s.c.do(ctx, http.MethodPost, epReboot, map[string]any{}, nil)
}

// A router without the package / hardware answers "not implemented": the page is simply not there.
func unsupported(err error) error {
	var ae *APIError
	if errors.As(err, &ae) && ae.notImplemented() {
		return driver.ErrUnsupported
	}
	return err
}

// --- parsing (shared with tests) ---

var productRe = regexp.MustCompile(`(?i)^[A-Z]{2,}[A-Z0-9-]*\d[A-Z0-9-]*$`)

// productModel: static.device_name is the product ("RUT260"), static.model may be the board ("Teltonika RUT2M").
func productModel(d any) string {
	if name := text(at(d, "static.device_name")); productRe.MatchString(name) {
		return name
	}
	m := text(firstOf(d, "static.model", "board.model.name"))
	if strings.HasPrefix(strings.ToLower(m), "teltonika ") {
		m = strings.TrimSpace(m[len("teltonika "):])
	}
	return m
}

func parseFacts(d any) model.Facts {
	f := model.Facts{
		Vendor:   "Teltonika",
		Model:    productModel(d),
		Hostname: text(firstOf(d, "static.hostname", "hostname")),
		Serial:   text(firstOf(d, "mnfinfo.serial", "serial")),
		MAC:      text(firstOf(d, "mnfinfo.mac", "mnfinfo.macEth", "mac")),
		Firmware: text(firstOf(d, "static.fw_version", "fw_version", "firmware")),
		Kernel:   text(at(d, "static.kernel")),
		Extra:    map[string]string{},
	}
	if n, ok := num(at(d, "static.cpu_count")); ok {
		f.CPUCount = int(n)
	}
	for label, path := range map[string]string{
		"Platform":       "board.model.platform",
		"Processor":      "static.system",
		"Firmware built": "static.fw_build_date",
		"Hardware":       "mnfinfo.hwver",
		"Batch":          "mnfinfo.batch",
		"Bootloader":     "mnfinfo.blver",
		"Product code":   "mnfinfo.name",
		"Ethernet MAC":   "mnfinfo.macEth",
	} {
		if v := text(at(d, path)); v != "" {
			f.Extra[label] = v
		}
	}
	return f
}

func parseHealth(u any) model.Health {
	h := model.Health{
		Load1:  numPtr(firstOf(u, "load.min1", "loadavg")),
		Load5:  numPtr(at(u, "load.min5")),
		Load15: numPtr(at(u, "load.min15")),
	}
	if up, ok := num(at(u, "uptime_seconds")); ok {
		h.UptimeSec = int64(up)
	}
	total := numPtr(at(u, "memory.ram_total"))
	used := numPtr(at(u, "memory.ram_used"))
	h.MemTotalMB, h.MemUsedMB = total, used
	if pct := numPtr(at(u, "memory.ram_percentage")); pct != nil {
		h.MemPct = pct
	} else if total != nil && used != nil && *total > 0 {
		h.MemPct = model.F(*used * 100 / *total)
	}
	return h
}

func parseInterfaces(v any) []model.Interface {
	list, _ := v.([]any)
	out := make([]model.Interface, 0, len(list))
	for _, e := range list {
		it := model.Interface{
			ID:    text(firstOf(e, "id", "name")),
			Name:  text(firstOf(e, "ifname", "device", "l3_device")),
			Type:  text(firstOf(e, "typename", "type")),
			Proto: text(at(e, "proto")),
			MAC:   normMAC(text(firstOf(e, "mac", "macaddr"))),
			Addrs: strList(at(e, "ipaddrs")),
		}
		if up, ok := firstOf(e, "is_up", "up").(bool); ok {
			it.Up = up
		}
		if n, ok := num(firstOf(e, "rx_bytes", "statistics.rx_bytes", "rx")); ok && n >= 0 {
			it.RxBytes = uint64(n)
		}
		if n, ok := num(firstOf(e, "tx_bytes", "statistics.tx_bytes", "tx")); ok && n >= 0 {
			it.TxBytes = uint64(n)
		}
		if n, ok := num(at(e, "uptime")); ok {
			it.UptimeSec = int64(n)
		}
		out = append(out, it)
	}
	return out
}

func parseModems(v any) []model.Modem {
	list, ok := v.([]any)
	if !ok && v != nil {
		list = []any{v}
	}
	out := make([]model.Modem, 0, len(list))
	for _, e := range list {
		m := model.Modem{
			ID:       text(firstOf(e, "id", "usb_id")),
			Name:     text(at(e, "name")),
			Model:    text(at(e, "model")),
			State:    text(at(e, "state")),
			Operator: meaningful(text(firstOf(e, "operator", "oper", "provider"))),
			Network:  meaningful(text(firstOf(e, "conntype", "ntype", "net_mode", "network_type"))),
			Band:     meaningful(text(at(e, "band"))),
			CellID:   meaningful(text(firstOf(e, "cellid", "cell_id"))),
			SIMState: text(firstOf(e, "simstate", "pinstate")),
			IMEI:     meaningful(text(at(e, "imei"))),
			ICCID:    meaningful(text(at(e, "iccid"))),
			RSRP:     numPtr(at(e, "rsrp")),
			RSRQ:     numPtr(at(e, "rsrq")),
			RSSI:     numPtr(firstOf(e, "rssi", "signal")),
			SINR:     numPtr(at(e, "sinr")),
		}
		if n, ok := num(at(e, "sim")); ok {
			m.SIM = int(n)
		}
		if t, ok := num(firstOf(e, "temperature", "temp")); ok {
			if t > 150 { // reported in tenths of a degree
				t /= 10
			}
			m.TempC = &t
		}
		if strings.Contains(strings.ToLower(m.SIMState), "not inserted") {
			m.Network = "no SIM"
		}
		out = append(out, m)
	}
	return out
}
