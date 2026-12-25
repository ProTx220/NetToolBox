package rutos

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

const (
	epLeases     = "/api/dhcp/leases/ipv4/status"
	epNeighbors  = "/api/ip_neighbors/ipv4/status"
	epTopology   = "/api/topology/status"
	epScanStatus = "/api/topology/scan/status"
	epScanStart  = "/api/topology/actions/start_scan"
	epWake       = "/api/wol/actions/wake_device"
	epLog        = "/api/events_log/config"
	epMessages   = "/api/messages/status"
	epStorage    = "/api/messages/storage/status"
	epSmsSend    = "/api/messages/actions/send"
	epSmsDelete  = "/api/messages/actions/remove_messages"

	scanCounts = 15 * time.Minute // how long a finished scan says something about who is there
)

var (
	_ driver.ClientLister  = (*session)(nil)
	_ driver.ClientScanner = (*session)(nil)
	_ driver.Waker         = (*session)(nil)
	_ driver.LogReader     = (*session)(nil)
	_ driver.Messenger     = (*session)(nil)
)

// --- clients ---

type scanState struct {
	mu      sync.Mutex
	results []any
	at      time.Time
}

func (s *session) Clients(ctx context.Context) ([]model.Client, error) {
	var leases, neighbors any
	var lerr, nerr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); lerr = settingsError(s.c.do(ctx, http.MethodGet, epLeases, nil, &leases)) }()
	go func() {
		defer wg.Done()
		nerr = settingsError(s.c.do(ctx, http.MethodGet, epNeighbors, nil, &neighbors))
	}()
	wg.Wait()
	// A router without one of the two still has the other; a failed read must not look like an empty network.
	missing := func(err error) bool { return errors.Is(err, config.ErrNotInstalled) }
	switch {
	case lerr != nil && !missing(lerr):
		return nil, lerr
	case nerr != nil && !missing(nerr):
		return nil, nerr
	case lerr != nil && nerr != nil:
		return nil, lerr
	}
	s.scan.mu.Lock()
	var scan []any
	if time.Since(s.scan.at) < scanCounts {
		scan = s.scan.results
	}
	s.scan.mu.Unlock()
	return mergeClients(leases, neighbors, scan), nil
}

var notHex = regexp.MustCompile(`[^0-9a-f]`)

func normMAC(mac string) string {
	h := notHex.ReplaceAllString(strings.ToLower(mac), "")
	if len(h) != 12 || h == "000000000000" {
		return ""
	}
	return h[0:2] + ":" + h[2:4] + ":" + h[4:6] + ":" + h[6:8] + ":" + h[8:10] + ":" + h[10:12]
}

func flag(v any, keys ...string) bool {
	for _, k := range keys {
		switch strings.ToLower(text(at(v, k))) {
		case "1", "true", "yes":
			return true
		}
	}
	return false
}

func named(v any, keys ...string) string {
	for _, k := range keys {
		if s := text(at(v, k)); s != "" && s != "*" && s != "-" && s != "?" {
			return s
		}
	}
	return ""
}

// mergeClients joins DHCP leases, the ARP table and a network scan by MAC, else by address.
func mergeClients(leases, neighbors any, scan []any) []model.Client {
	var out []*model.Client
	byMAC, byIP := map[string]*model.Client{}, map[string]*model.Client{}
	find := func(mac, ip, source string) *model.Client {
		c := byMAC[mac]
		if mac == "" {
			c = nil
		}
		if c == nil && ip != "" {
			c = byIP[ip]
			if c != nil && mac != "" && c.MAC != "" && c.MAC != mac {
				c = nil // another device took the address
			}
		}
		if c == nil {
			c = &model.Client{State: model.ClientUnknown}
			out = append(out, c)
		}
		if c.MAC == "" {
			c.MAC = mac
		}
		if c.IP == "" {
			c.IP = ip
		}
		if c.MAC != "" {
			byMAC[c.MAC] = c
		}
		if c.IP != "" {
			byIP[c.IP] = c
		}
		if !slices.Contains(c.Sources, source) {
			c.Sources = append(c.Sources, source)
		}
		return c
	}
	first := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}

	for _, e := range anyList(leases) {
		ip, mac := named(e, "ipaddr", "ip"), normMAC(named(e, "macaddr", "mac"))
		if ip == "" && mac == "" {
			continue
		}
		c := find(mac, ip, "dhcp")
		first(&c.Name, named(e, "hostname", "name"))
		first(&c.Interface, named(e, "interface"))
		if n, ok := num(at(e, "expires")); ok {
			sec := int64(n)
			c.LeaseSec = &sec
		}
	}
	for _, e := range anyList(neighbors) {
		ip, mac := named(e, "dest", "ip"), normMAC(named(e, "mac", "lladdr"))
		if ip == "" || flag(e, "incomplete") || (mac == "" && !flag(e, "failed")) {
			continue
		}
		c := find(mac, ip, "arp")
		first(&c.Interface, named(e, "dev"))
		// A device with several addresses is there when one of them answers.
		switch {
		case flag(e, "reachable", "permanent", "delay", "probe"):
			c.State = model.ClientOnline
		case c.State == model.ClientOnline:
		case flag(e, "stale"):
			c.State = model.ClientIdle
		case flag(e, "failed") && c.State != model.ClientIdle:
			c.State = model.ClientOffline
		}
	}
	for _, e := range scan {
		ip, mac := named(e, "ip"), normMAC(named(e, "mac"))
		if ip == "" && mac == "" {
			continue
		}
		c := find(mac, ip, "scan")
		if c.State != model.ClientOffline { // the ARP table is newer than the scan
			c.State = model.ClientOnline
		}
		first(&c.Name, named(e, "hostname"))
		first(&c.Vendor, named(e, "vendor"))
		first(&c.Interface, named(e, "interface", "name"))
	}

	list := make([]model.Client, len(out))
	for i, c := range out {
		list[i] = *c
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, aerr := netip.ParseAddr(list[i].IP)
		b, berr := netip.ParseAddr(list[j].IP)
		if aerr != nil || berr != nil {
			return aerr == nil && berr != nil // without an address last
		}
		return a.Less(b)
	})
	return list
}

func (s *session) ScanStart(ctx context.Context) error {
	// Only the LAN side: a scan of the operator's network would be rude at best.
	var t any
	_ = s.c.do(ctx, http.MethodGet, epTopology, nil, &t)
	devices := []string{}
	for _, e := range anyList(at(t, "interfaces")) {
		if d := text(at(e, "device")); text(at(e, "type")) == "lan" && d != "" && !slices.Contains(devices, d) {
			devices = append(devices, d)
		}
	}
	if len(devices) == 0 {
		devices = append(devices, "br-lan")
	}
	return settingsError(s.c.do(ctx, http.MethodPost, epScanStart,
		map[string]any{"data": map[string]any{"device": devices}}, nil))
}

func (s *session) ScanStatus(ctx context.Context) (driver.ScanStatus, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epScanStatus, nil, &v); err != nil {
		return driver.ScanStatus{}, settingsError(err)
	}
	scans := anyList(v)
	if len(scans) == 0 {
		return driver.ScanStatus{}, nil
	}
	last := scans[len(scans)-1]
	results := anyList(at(last, "results"))
	st := driver.ScanStatus{Found: len(results)}
	if stop := text(at(last, "stop")); stop == "" || stop == "0" {
		st.Running = true
		return st, nil
	}
	s.scan.mu.Lock()
	s.scan.results, s.scan.at = results, time.Now()
	s.scan.mu.Unlock()
	return st, nil
}

func (s *session) Wake(ctx context.Context, mac, name string) error {
	m := normMAC(mac)
	if m == "" {
		return &config.WriteError{Message: "Not a MAC address"}
	}
	if name == "" {
		name = m
	}
	return settingsError(s.c.do(ctx, http.MethodPost, epWake,
		map[string]any{"data": map[string]string{"name": name, "mac": strings.ToUpper(m)}}, nil))
}

// --- events log ---

var logGroups = []string{"system", "events", "connections", "network"}

func (s *session) LogGroups() []string { return logGroups }

func (s *session) Log(ctx context.Context, q driver.LogQuery) ([]model.LogEntry, error) {
	p := epLog
	if q.Group != "" {
		if !slices.Contains(logGroups, q.Group) {
			return nil, &config.WriteError{Message: "No such log"}
		}
		p += "/" + q.Group
	}
	args := url.Values{"limit": {strconv.Itoa(q.Limit)}, "sortby": {"id"}, "orderby": {"desc"}}
	if q.Search != "" {
		args.Set("search", q.Search)
	}
	var v any
	// Spaces as %20: the router does not read "+" as a space.
	if err := s.c.do(ctx, http.MethodGet, p+"?"+strings.ReplaceAll(args.Encode(), "+", "%20"), nil, &v); err != nil {
		return nil, settingsError(err)
	}
	out := make([]model.LogEntry, 0, len(anyList(v)))
	for _, e := range anyList(v) {
		le := model.LogEntry{
			ID:     text(at(e, "id")),
			Time:   text(at(e, "date")),
			Group:  text(at(e, "group")),
			Sender: text(at(e, "event_type")),
			Text:   text(at(e, "event")),
		}
		if le.Group == "" {
			le.Group = q.Group
		}
		le.Level = logLevel(text(at(e, "type")), le.Text)
		out = append(out, le)
	}
	return out, nil
}

var (
	logBad  = regexp.MustCompile(`(?i)\b(err|errors?|fail|failed|failure|crit|critical|alert|emerg|fatal|lost|denied|refused)\b`)
	logWarn = regexp.MustCompile(`(?i)\b(warn|warning|disconnected|down|unreachable|timeout|timed out|bad|blocked|reboot|rebooting|high)\b`)
)

// RutOS marks almost everything "info", so the text decides when the type does not.
func logLevel(typ, txt string) string {
	for _, s := range []string{typ, txt} {
		if logBad.MatchString(s) {
			return "error"
		}
		if logWarn.MatchString(s) {
			return "warning"
		}
	}
	return "info"
}

// --- SMS ---

func (s *session) Messages(ctx context.Context) (model.Inbox, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epMessages, nil, &v); err != nil {
		return model.Inbox{}, settingsError(err)
	}
	box := parseMessages(v)
	var st any
	if err := s.c.do(ctx, http.MethodGet, epStorage, nil, &st); err == nil { // nice to have
		for _, e := range anyList(st) {
			total, _ := num(at(e, "total"))
			used, _ := num(at(e, "used"))
			if total > 0 {
				box.Storage = append(box.Storage, model.MessageStorage{Modem: text(at(e, "modem_id")), Used: int(used), Total: int(total)})
			}
		}
	}
	return box, nil
}

func parseMessages(v any) model.Inbox {
	box := model.Inbox{Messages: []model.Message{}, Storage: []model.MessageStorage{}}
	for _, e := range anyList(v) {
		status := strings.ToLower(text(at(e, "status")))
		box.Messages = append(box.Messages, model.Message{
			MessageRef: model.MessageRef{Modem: text(at(e, "modem_id")), ID: text(at(e, "id"))},
			Time:       text(at(e, "date")),
			Sender:     text(at(e, "sender")),
			Text:       text(at(e, "message")),
			Unread:     strings.Contains(status, "unread") || strings.Contains(status, "not read") || status == "new",
		})
	}
	sort.SliceStable(box.Messages, func(i, j int) bool { return box.Messages[i].Time > box.Messages[j].Time })
	return box
}

// MessageRead: opening a message through the API marks it read, as in the router's WebUI.
func (s *session) MessageRead(ctx context.Context, m model.MessageRef) error {
	return settingsError(s.c.do(ctx, http.MethodGet,
		"/api/messages/modem/"+url.PathEscape(m.Modem)+"/sms/"+url.PathEscape(m.ID)+"/status", nil, nil))
}

func (s *session) MessageSend(ctx context.Context, modem, number, txt string) (int, error) {
	var v any
	err := s.c.do(ctx, http.MethodPost, epSmsSend,
		map[string]any{"data": map[string]string{"modem": modem, "number": number, "message": txt}}, &v)
	if err != nil {
		return 0, settingsError(err)
	}
	n, _ := num(at(v, "sms_used"))
	return max(1, int(n)), nil
}

func (s *session) MessagesDelete(ctx context.Context, list []model.MessageRef) error {
	byModem := map[string][]string{}
	for _, m := range list {
		byModem[m.Modem] = append(byModem[m.Modem], m.ID)
	}
	var errs []error
	for modem, ids := range byModem {
		errs = append(errs, settingsError(s.c.do(ctx, http.MethodPost, epSmsDelete,
			map[string]any{"data": map[string]any{"modem_id": modem, "sms_id": ids}}, nil)))
	}
	return errors.Join(errs...)
}
