// Package alerts turns what the monitor sees into alerts: a trouble with a beginning and an end, kept in
// a journal and told through channels (this computer, Telegram, e-mail, webhook, ntfy).
//
// The monitor says what is wrong right now (model.Issue). An alert is raised when that lasts as long as
// its rule says, and is over when the trouble has stayed away for a minute, so a link that flaps gives
// one alert and not twenty. Messages wait in an outbox until they are delivered, across restarts too.
package alerts

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

const (
	keepAlerts = 2000
	calm       = time.Minute      // a trouble is over after it stayed away this long
	expectFor  = 10 * time.Minute // a restart we asked for may take this long
)

// Alert is one trouble of one device. A restart begins and ends at the same moment.
type Alert struct {
	ID       int64     `json:"id"`
	Kind     string    `json:"kind"`
	Level    string    `json:"level"`
	DeviceID string    `json:"deviceId"`
	Device   string    `json:"device"` // names as they were
	Host     string    `json:"host,omitempty"`
	Site     string    `json:"site,omitempty"`
	Text     string    `json:"text"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end,omitzero"`
	Told     bool      `json:"told"` // passed on to the channels (not muted)
}

func (a *Alert) open() bool { return a.End.IsZero() }

// Rule says when a kind of trouble becomes an alert. Limit is also what "needs attention" goes by.
type Rule struct {
	Kind  string   `json:"kind"`
	On    bool     `json:"on"`
	After int      `json:"after"`           // minutes it has to last
	Limit *float64 `json:"limit,omitempty"` // for measured values
}

const kindRestart = "restart"

// Kinds other parts of the app report (package backups).
const (
	KindBackup = "backup" // a trouble: Trouble
	KindChange = "change" // an event: Event
	KindDrift  = "drift"  // a trouble: the settings are not as a template says
	KindJob    = "job"    // an event: a bulk job failed on the device
	// A trouble: its firmware has vulnerabilities used in attacks, or rated as high as the limit.
	KindVulnerable = "vulnerable"
	KindExposed    = "exposed" // a trouble: anybody on the internet can reach a service that is not safe there
	KindPort       = "port"    // a trouble: a port to another device went down, as the device said in a trap
	KindLog        = "log"     // an event: the device sent a message with a text somebody waits for
	KindFound      = "found"   // an event: a device that is not in the list was found on the network
)

// An event has no length: it is over as it happens.
func isEvent(kind string) bool {
	return kind == kindRestart || kind == KindChange || kind == KindJob || kind == KindLog || kind == KindFound
}

func DefaultRules() []Rule {
	l := monitor.DefaultLimits()
	return []Rule{
		{Kind: "offline", On: true, After: 2},
		{Kind: "login", On: true, After: 2},
		{Kind: "error", On: true, After: 5},
		{Kind: kindRestart, On: true},
		{Kind: KindBackup, On: true, After: 180},
		{Kind: KindChange, On: true},
		{Kind: KindDrift, On: true},
		{Kind: KindJob, On: true},
		{Kind: KindLog, On: true},
		{Kind: KindFound, On: true},
		{Kind: KindPort, On: true},
		{Kind: KindVulnerable, On: true, Limit: model.F(9)},
		{Kind: KindExposed, On: true},
		{Kind: "signal", On: true, After: 5, Limit: model.F(l.RSRP)},
		{Kind: "cpu", After: 10, Limit: model.F(l.CPU)},
		{Kind: "load", After: 10, Limit: model.F(l.Load)},
		{Kind: "memory", After: 10, Limit: model.F(l.Memory)},
	}
}

var limitRange = map[string][2]float64{"signal": {-140, -60}, "cpu": {20, 100}, "load": {0.5, 100}, "memory": {10, 100}, KindVulnerable: {0, 10}}

// Mute keeps the channels quiet about a device, a site or everything until a moment. Alerts are still
// recorded, and one that is open when the mute ends is told then.
type Mute struct {
	ID       string    `json:"id"`
	Scope    string    `json:"scope"` // all, site, device
	Site     string    `json:"site,omitempty"`
	DeviceID string    `json:"deviceId,omitempty"`
	Until    time.Time `json:"until"`
	Note     string    `json:"note,omitempty"`
}

func (m Mute) covers(d inventory.Device, now time.Time) bool {
	if !now.Before(m.Until) {
		return false
	}
	switch m.Scope {
	case "all":
		return true
	case "site":
		return m.Site == d.Site
	}
	return m.DeviceID == d.ID
}

type Service struct {
	// Quiet: maintenance is going on at this site, nobody has to be told. May be nil; set before Run.
	Quiet func(site string, now time.Time) bool

	dir   string
	box   *secrets.Box
	store *inventory.Store
	mon   *monitor.Manager

	mu       sync.Mutex
	rules    []Rule
	channels []Channel
	mutes    []Mute
	alerts   []*Alert // oldest first
	nextID   int64
	outbox   []*delivery
	dirty    bool

	active   map[string][]*Alert // the open ones of a device
	looks    map[string]look
	reported map[string][]model.Issue // troubles other parts of the app see
	gone     map[int64]time.Time      // open alerts whose trouble is away, since when
	uptime   map[string]int64
	expected map[string]time.Time // devices we restart ourselves, until when
	busy     map[string]bool      // channels with a message on its way
	health   map[string]Health
	popup    func(title, text, path string) error // shows it on this computer; nil: not the desktop app
	desktop  bool                                 // its channel was made once, and may have been removed since
}

func New(dataDir string, box *secrets.Box, store *inventory.Store, mon *monitor.Manager) (*Service, error) {
	s := &Service{dir: dataDir, box: box, store: store, mon: mon, rules: DefaultRules(), nextID: 1,
		active: map[string][]*Alert{}, looks: map[string]look{}, reported: map[string][]model.Issue{}, gone: map[int64]time.Time{}, uptime: map[string]int64{}, expected: map[string]time.Time{},
		busy: map[string]bool{}, health: map[string]Health{}}
	var conf struct {
		Rules    []Rule    `json:"rules"`
		Channels []Channel `json:"channels"`
		Mutes    []Mute    `json:"mutes"`
		Desktop  bool      `json:"desktop"`
	}
	if err := readFile(s.confPath(), &conf); err != nil {
		return nil, err
	}
	for i, r := range s.rules { // a kind added in a newer version starts with its default
		if j := slices.IndexFunc(conf.Rules, func(c Rule) bool { return c.Kind == r.Kind }); j >= 0 {
			s.rules[i].On, s.rules[i].After = conf.Rules[j].On, conf.Rules[j].After
			if r.Limit != nil && conf.Rules[j].Limit != nil {
				s.rules[i].Limit = conf.Rules[j].Limit
			}
		}
	}
	s.channels, s.mutes, s.desktop = conf.Channels, conf.Mutes, conf.Desktop
	var journal struct {
		Alerts []*Alert    `json:"alerts"`
		Outbox []*delivery `json:"outbox"`
	}
	if err := readFile(s.logPath(), &journal); err != nil {
		return nil, err
	}
	s.alerts, s.outbox = journal.Alerts, journal.Outbox
	for _, a := range s.alerts {
		s.nextID = max(s.nextID, a.ID+1)
		if a.open() {
			s.active[a.DeviceID] = append(s.active[a.DeviceID], a)
		}
	}
	mon.SetLimits(limitsOf(s.rules))
	return s, nil
}

func (s *Service) confPath() string { return filepath.Join(s.dir, "alerts.json") }
func (s *Service) logPath() string  { return filepath.Join(s.dir, "alerts-log.json") }

func readFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(path+".tmp", path)
}

func (s *Service) saveConf() error {
	return writeFile(s.confPath(), map[string]any{"rules": s.rules, "channels": s.channels, "mutes": s.mutes, "desktop": s.desktop})
}

// Flush writes the journal and the outbox when they changed.
func (s *Service) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return
	}
	if err := writeFile(s.logPath(), map[string]any{"alerts": s.alerts, "outbox": s.outbox}); err != nil {
		log.Printf("alerts: %v", err)
		return
	}
	s.dirty = false
}

// List gives the newest alerts first; open ones are always there.
func (s *Service) List(limit int) []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Alert{}
	for i := len(s.alerts) - 1; i >= 0; i-- {
		if a := s.alerts[i]; len(out) < limit || a.open() {
			out = append(out, *a)
		}
	}
	return out
}

// Journal gives all alerts there are, the newest first. from is set when older ones had to go: what was
// before it is not known.
func (s *Service) Journal() (list []Alert, from time.Time) {
	list = s.List(keepAlerts * 2)
	if len(list) >= keepAlerts {
		from = list[0].Start
		for _, a := range list {
			if !a.open() && a.Start.Before(from) {
				from = a.Start
			}
		}
	}
	return list, from
}

func (s *Service) Rules() []Rule {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.rules)
	for i, r := range out {
		if r.Limit != nil {
			out[i].Limit = model.F(*r.Limit)
		}
	}
	return out
}

func (s *Service) SetRules(in []Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.rules)
	for _, r := range in {
		i := slices.IndexFunc(next, func(n Rule) bool { return n.Kind == r.Kind })
		if i < 0 {
			return fmt.Errorf("no such rule: %s", r.Kind)
		}
		if r.After < 0 || r.After > 24*60 {
			return errors.New("the time has to be between 0 minutes and a day")
		}
		next[i].On, next[i].After = r.On, r.After
		if rg, ok := limitRange[r.Kind]; ok && r.Limit != nil {
			if *r.Limit < rg[0] || *r.Limit > rg[1] {
				return fmt.Errorf("the limit has to be between %g and %g", rg[0], rg[1])
			}
			next[i].Limit = model.F(*r.Limit)
		}
	}
	old := s.rules
	s.rules = next
	if err := s.saveConf(); err != nil {
		s.rules = old
		return err
	}
	s.mon.SetLimits(limitsOf(next))
	return nil
}

func limitsOf(rules []Rule) monitor.Limits {
	l := monitor.DefaultLimits()
	for _, r := range rules {
		if r.Limit == nil {
			continue
		}
		switch r.Kind {
		case "signal":
			l.RSRP = *r.Limit
		case "cpu":
			l.CPU = *r.Limit
		case "load":
			l.Load = *r.Limit
		case "memory":
			l.Memory = *r.Limit
		}
	}
	return l
}

func (s *Service) Mutes() []Mute {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	out := []Mute{}
	for _, m := range s.mutes {
		if now.Before(m.Until) {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until.Before(out[j].Until) })
	return out
}

func (s *Service) AddMute(m Mute) (Mute, error) {
	now := time.Now()
	m.Note, m.Until = strings.TrimSpace(m.Note), m.Until.UTC()
	switch m.Scope {
	case "all":
		m.Site, m.DeviceID = "", ""
	case "site":
		m.DeviceID = ""
	case "device":
		m.Site = ""
		if _, err := s.store.Get(m.DeviceID); err != nil {
			return m, err
		}
	default:
		return m, errors.New("choose what to mute")
	}
	if !m.Until.After(now) || m.Until.After(now.AddDate(0, 1, 1)) {
		return m, errors.New("a mute ends within a month")
	}
	m.ID = newID()
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.mutes
	s.mutes = append(slices.DeleteFunc(slices.Clone(s.mutes), func(o Mute) bool {
		// Over, or replaced by this one.
		return !now.Before(o.Until) || o.Scope == m.Scope && o.Site == m.Site && o.DeviceID == m.DeviceID
	}), m)
	if err := s.saveConf(); err != nil {
		s.mutes = old
		return m, err
	}
	return m, nil
}

func (s *Service) RemoveMute(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mutes = slices.DeleteFunc(slices.Clone(s.mutes), func(m Mute) bool { return m.ID == id })
	return s.saveConf()
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
