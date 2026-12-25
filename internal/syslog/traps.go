package syslog

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/alerts"
	drv "nettoolbox/internal/drivers/snmp"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/snmp"
)

// SNMP traps go the same way as syslog: to their device, into the log, past the texts somebody waits for.
// Besides, a port that went down is remembered when another device is behind it, and is a trouble until it
// is up again. Traps get lost, so what the monitor reads from the device has the last word.

const (
	trapApp   = "trap"
	pollAgain = 5 * time.Second // a device that sends many traps is not read for each of them
	trustPoll = time.Minute     // this long after a trap the tables of the device may still be old
	maxValues = 8
)

type meaning struct {
	text  string
	level int
}

// Checked against the MIB files. Some devices leave out the 0 before the last number, and see lookup.
var meanings = map[string]meaning{
	snmp.ColdStart:             {"Started", 5},
	snmp.WarmStart:             {"Started again", 5},
	snmp.AuthFailure:           {"Somebody asked over SNMP with a wrong community or login", 4},
	"1.3.6.1.6.3.1.1.5.6":      {"Lost its EGP neighbor", 4},
	"1.3.6.1.2.1.17.0.1":       {"Spanning tree: became the root of the network", 4},
	"1.3.6.1.2.1.17.0.2":       {"Spanning tree: a port began or ended forwarding", 6},
	"1.0.8802.1.1.2.0.0.1":     {"LLDP: neighbors changed", 6},
	"1.3.6.1.2.1.47.2.0.1":     {"Its hardware changed: a module or a part", 5},
	"1.3.6.1.2.1.33.2.1":       {"UPS: runs on battery", 3},
	"1.3.6.1.2.1.33.2.2":       {"UPS: battery test ended", 6},
	"1.3.6.1.2.1.33.2.3":       {"UPS: alarm", 3},
	"1.3.6.1.2.1.33.2.4":       {"UPS: alarm over", 6},
	"1.3.6.1.2.1.43.18.2.0.1":  {"Printer", 4},
	"1.3.6.1.2.1.14.16.2.2":    {"OSPF: a neighbor changed its state", 4},
	"1.3.6.1.2.1.15.0.1":       {"BGP: connected to a neighbor", 5},
	"1.3.6.1.2.1.15.0.2":       {"BGP: lost a neighbor", 3},
	"1.3.6.1.2.1.15.7.1":       {"BGP: connected to a neighbor", 5},
	"1.3.6.1.2.1.15.7.2":       {"BGP: lost a neighbor", 3},
	"1.3.6.1.2.1.68.0.1":       {"VRRP: became the master", 4},
	"1.3.6.1.2.1.16.0.1":       {"RMON: a value rose over its limit", 4},
	"1.3.6.1.2.1.16.0.2":       {"RMON: a value fell under its limit", 4},
	"1.3.6.1.4.1.9.9.43.2.0.1": {"Configuration was opened or changed", 5},
	"1.3.6.1.4.1.9.9.41.2.0.1": {"Log", 5},
	"1.3.6.1.4.1.9.9.13.3.0.1": {"Turns itself off: it is too hot or a voltage is wrong", 2},
	"1.3.6.1.4.1.9.9.13.3.0.2": {"Voltage is not normal", 4},
	"1.3.6.1.4.1.9.9.13.3.0.3": {"Temperature is not normal", 4},
	"1.3.6.1.4.1.9.9.13.3.0.4": {"Fan is not normal", 4},
	"1.3.6.1.4.1.9.9.13.3.0.5": {"Power supply is not normal", 4},
	"1.3.6.1.4.1.9.9.13.3.0.6": {"State of a voltage changed", 4},
	"1.3.6.1.4.1.9.9.13.3.0.7": {"State of a temperature changed", 4},
	"1.3.6.1.4.1.9.9.13.3.0.8": {"State of a fan changed", 4},
	"1.3.6.1.4.1.9.9.13.3.0.9": {"State of a power supply changed", 4},
	"1.3.6.1.4.1.318.0.1":      {"UPS: lost the connection to it", 4},
	"1.3.6.1.4.1.318.0.5":      {"UPS: runs on battery", 3},
	"1.3.6.1.4.1.318.0.7":      {"UPS: battery is low", 2},
	"1.3.6.1.4.1.318.0.8":      {"UPS: connected to it again", 5},
	"1.3.6.1.4.1.318.0.9":      {"UPS: power is back", 5},
}

func lookup(oid string) (meaning, bool) {
	if m, ok := meanings[oid]; ok {
		return m, true
	}
	if i := strings.LastIndexByte(oid, '.'); i > 2 && strings.HasSuffix(oid[:i], ".0") {
		m, ok := meanings[strings.TrimSuffix(oid[:i], ".0")+oid[i:]]
		return m, ok
	}
	return meaning{}, false
}

const (
	ifEntry  = "1.3.6.1.2.1.2.2.1."
	ifXEntry = "1.3.6.1.2.1.31.1.1.1."
)

// portOf is the port a trap is about.
type portOf struct {
	down, off bool
	index     int
	name      string // for people, with what somebody wrote to it
	short     string
	names     []string // all it is called by
	known     bool     // the device has it in its list of ports
}

func interfaceOf(list []model.Interface, index int, names []string) *model.Interface {
	for i := range list {
		if x := &list[i]; index > 0 && x.Index == index {
			return x
		}
	}
	for i := range list {
		if x := &list[i]; slices.Contains(names, x.ID) || slices.Contains(names, x.Name) {
			return x
		}
	}
	return nil
}

func readPort(t snmp.Trap, list []model.Interface) portOf {
	p := portOf{down: t.OID == snmp.LinkDown}
	alias, reason := "", ""
	for _, b := range t.Binds {
		column, row, found := strings.Cut(strings.TrimPrefix(b.OID, ifEntry), ".")
		x := false
		if !strings.HasPrefix(b.OID, ifEntry) {
			if x = strings.HasPrefix(b.OID, ifXEntry); !x {
				reason = cmp.Or(reason, b.Value.Text()) // Cisco says here why
				continue
			}
			column, row, found = strings.Cut(strings.TrimPrefix(b.OID, ifXEntry), ".")
		}
		if n, err := strconv.Atoi(row); found && err == nil && p.index == 0 {
			p.index = n
		}
		switch {
		case x && column == "1", !x && column == "2":
			if name := b.Value.Text(); name != "" {
				if p.names = append(p.names, name); x || p.name == "" {
					p.name = name
				}
			}
		case x && column == "18":
			alias = b.Value.Text()
		case !x && column == "1":
			p.index = int(b.Value.Int)
		case !x && column == "7":
			p.off = b.Value.Int == 2
		}
	}
	if i := interfaceOf(list, p.index, p.names); i != nil {
		p.known = true
		if i.Index > 0 { // SNMP: the id is the name of the port, the name what somebody wrote to it
			p.name = i.ID
			if i.Name != i.ID {
				alias = i.Name
			}
		} else {
			p.name = i.Name
		}
		p.names = append(p.names, i.ID, i.Name)
	}
	if p.name = cmp.Or(p.name, alias); p.name == "" {
		p.name = "number " + strconv.Itoa(p.index)
	}
	if p.short = p.name; alias != "" && alias != p.name {
		p.names = append(p.names, alias)
		p.name += " (" + alias + ")"
	}
	p.off = p.off || strings.EqualFold(reason, "administratively down")
	return p
}

// tell puts a trap into words.
func tell(t snmp.Trap, list []model.Interface) (level int, text string, port *portOf) {
	if t.OID == snmp.LinkDown || t.OID == snmp.LinkUp {
		p := readPort(t, list)
		switch {
		case !p.down:
			return info, "Port " + p.name + " is up", &p
		case p.off:
			return info, "Port " + p.name + " was turned off", &p
		}
		return 4, "Port " + p.name + " is down", &p
	}
	m, known := lookup(t.OID)
	var words []string
	for _, b := range t.Binds {
		v := b.Value.Show()
		_, number := b.Value.Number()
		if v == "" || len(words) >= maxValues {
			continue
		}
		if b.Value.Type != snmp.Octets && (number || b.Value.Type == snmp.ObjectID) {
			if known { // nobody can tell what the number means
				continue
			}
			v = b.OID + "=" + v
		}
		if !slices.Contains(words, v) {
			words = append(words, v)
		}
	}
	if !known {
		m = meaning{"Trap " + t.OID, 5}
		if v := snmp.Vendor(snmp.Enterprise(t.OID)); v != "" {
			m.text = v + " trap " + t.OID
		}
	}
	if len(words) > 0 {
		m.text += ": " + strings.Join(words, ", ")
	}
	return m.level, m.text, nil
}

// takeTrap is take for the traps.
func (s *Service) takeTrap(p packet) {
	msg, err := snmp.Decode([]byte(p.text))
	if err != nil {
		return
	}
	now := s.now()
	s.mu.Lock()
	id, several := s.who.find(message{from: p.from})
	d, known := s.devices[id]
	s.mu.Unlock()
	if why := s.open(msg, d, known); why != "" {
		s.mu.Lock()
		s.refuse(p.from, "SNMP v3 trap", why, several, now)
		s.mu.Unlock()
		return
	}
	t, ok := msg.Trap()
	if !ok {
		return
	}
	if !known && t.Agent != "" { // passed on by somebody else
		if a, err := netip.ParseAddr(t.Agent); err == nil {
			s.mu.Lock()
			id, several = s.who.find(message{from: a})
			d, known = s.devices[id]
			s.mu.Unlock()
		}
	}
	var ports []model.Interface
	if known {
		ports = s.Monitor.Last(id).Interfaces
	}
	level, text, port := tell(t, ports)
	m := message{from: p.from, level: level, app: trapApp, text: short(clean(text))}
	s.mu.Lock()
	if !known {
		s.stranger(m, several, now)
		s.mu.Unlock()
		return
	}
	if msg.Version == snmp.V3 {
		delete(s.others, p.from.String()+" v3")
	}
	s.mu.Unlock()
	if msg.PDU.Kind == snmp.Inform && p.reply != nil {
		if b, err := msg.Received(); err == nil {
			p.reply(b)
		}
	}
	if !s.keep(d, m, now) {
		return
	}
	if port != nil {
		s.portChanged(d, *port, now)
	}
	if port != nil || t.OID == snmp.ColdStart || t.OID == snmp.WarmStart {
		s.stale[id] = true
		s.readAgain(now)
	}
}

// readAgain has the monitor read the devices whose traps say that something is different now, each of them
// every few seconds at most, and once more after the last trap.
func (s *Service) readAgain(now time.Time) {
	var ids []string
	for id := range s.stale {
		if now.Sub(s.polled[id]) >= pollAgain {
			s.polled[id] = now
			delete(s.stale, id)
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		s.Monitor.PollSoon(ids)
	}
}

// open reads a trap of v3 with the login its device is watched with, and says why it cannot. When the trap
// was made is not looked at: old devices forget how often they were started, and a trap somebody sends a
// second time is corrected by the next reading.
func (s *Service) open(m *snmp.Message, d inventory.Device, known bool) (why string) {
	if m.Version != snmp.V3 {
		return ""
	}
	if !known {
		return "No device has this address"
	}
	if len(m.EngineID) == 0 {
		return "It sends v3 informs. Only v3 traps can be read: choose trap instead of inform on the device"
	}
	if d.Driver != "snmp" {
		return "v3 can be read only of devices watched over SNMP v3. Let it send v2c"
	}
	t, err := s.Store.Target(d)
	if err != nil {
		return "Its login cannot be read"
	}
	o := drv.Options(t)
	if o.Version != snmp.V3 {
		return "v3 can be read only of devices watched over SNMP v3. Let it send v2c"
	}
	if o.Security.User != m.User {
		return "The user of the trap is not the one the device is watched with"
	}
	var want byte
	if o.Security.Auth != "" {
		want |= snmp.FlagAuth
	}
	if o.Security.Priv != "" {
		want |= snmp.FlagPriv
	}
	if m.Flags&want != want {
		return "It is not signed or encrypted the way the device is watched"
	}
	key := fmt.Sprintf("%s %s %x", d.ID, d.UpdatedAt, m.EngineID)
	k := s.keys[key]
	if k == nil {
		if o.Security.Check() != nil {
			return "Its login is not complete"
		}
		if len(s.keys) >= 1000 {
			clear(s.keys)
		}
		if now := s.now(); now.Sub(s.keyed[d.ID]) < time.Second { // making keys is work: nobody keeps us busy with invented engines
			return "It uses several engine ids at once"
		} else {
			s.keyed[d.ID] = now
		}
		k = o.Security.Keys(m.EngineID)
		s.keys[key] = k
	}
	if m.Open(k) != nil {
		return "Its signature or encryption does not fit the passwords the device is watched with"
	}
	return ""
}

// refuse remembers a trap that could not be read. Called with the lock.
func (s *Service) refuse(from netip.Addr, text, why string, several bool, now time.Time) {
	s.unknown(from.String()+" v3", Stranger{Address: from.String(), Text: text, Several: several, Why: why}, now)
}

// --- ports that went down ---

// downPort is one to another device.
type downPort struct {
	Index int       `json:"index,omitempty"`
	Name  string    `json:"name"`
	Names []string  `json:"names"`
	Known bool      `json:"known,omitempty"`
	To    string    `json:"to"`
	ToID  string    `json:"toId,omitempty"`
	At    time.Time `json:"at"`
}

func (p downPort) is(o portOf) bool {
	if p.Index > 0 && o.index > 0 {
		return p.Index == o.index
	}
	return slices.ContainsFunc(p.Names, func(n string) bool { return slices.Contains(o.names, n) })
}

func (s *Service) portChanged(d inventory.Device, p portOf, now time.Time) {
	i := slices.IndexFunc(s.down[d.ID], func(x downPort) bool { return x.is(p) })
	if !p.down || p.off {
		if i >= 0 {
			s.down[d.ID] = slices.Delete(s.down[d.ID], i, i+1)
			s.sayPorts(d.ID, false)
			s.savePorts()
		}
		return
	}
	if i >= 0 || s.Ends == nil {
		return
	}
	if s.ends == nil || now.Sub(s.endsAt) >= lookAgain {
		s.ends, s.endsAt = s.Ends(), now
	}
	for _, n := range p.names {
		if to, ok := s.ends[d.ID][n]; ok {
			s.down[d.ID] = append(s.down[d.ID], downPort{p.index, p.short, p.names, p.known, to.Name, to.ID, now.UTC()})
			s.sayPorts(d.ID, true)
			s.savePorts()
			return
		}
	}
}

// checkPorts forgets those that are up, whatever the traps said, and says again which are down.
func (s *Service) checkPorts() {
	changed := false
	for id, list := range s.down {
		d, err := s.Store.Get(id)
		if err != nil {
			delete(s.down, id)
			changed = true
			continue
		}
		sn := s.Monitor.Last(id)
		wait := trustPoll
		if d.Parent != "" { // the controller hears from it now and then
			wait *= 3
		}
		left := slices.DeleteFunc(slices.Clone(list), func(p downPort) bool {
			if sn.State != model.StateOnline || len(sn.Interfaces) == 0 || sn.CheckedAt.Sub(p.At) < wait {
				return false
			}
			i := interfaceOf(sn.Interfaces, p.Index, p.Names)
			return i == nil && p.Known || i != nil && (i.Up || i.Proto == "disabled")
		})
		changed = changed || len(left) != len(list)
		s.down[id] = left
		s.sayPorts(id, false)
		if len(left) == 0 {
			delete(s.down, id)
		}
	}
	if changed {
		s.savePorts()
	}
}

func (s *Service) sayPorts(id string, more bool) {
	var list []downPort
	for _, p := range s.down[id] {
		if p.ToID == "" || !s.Alerts.Expected(p.ToID) { // we restart what is behind it
			list = append(list, p)
		}
	}
	if len(list) == 0 {
		s.Alerts.Trouble(id, alerts.KindPort, "", time.Time{})
		return
	}
	since := list[0].At
	words := make([]string, len(list))
	for i, p := range list {
		words[i] = p.To + " (" + p.Name + ")"
		if p.At.Before(since) {
			since = p.At
		}
	}
	text := "Port to " + words[0] + " is down"
	if n := len(words); n > 1 {
		text = "Ports to " + strings.Join(words[:n-1], ", ") + " and " + words[n-1] + " are down"
	}
	s.Alerts.Trouble(id, alerts.KindPort, text, since)
	if more && len(list) > 1 {
		s.Alerts.Renew(id, alerts.KindPort)
	}
}

func (s *Service) savePorts() {
	b, err := json.Marshal(s.down)
	if err == nil {
		if err = os.WriteFile(s.portsPath+".tmp", b, 0o600); err == nil {
			err = safefile.Rename(s.portsPath+".tmp", s.portsPath)
		}
	}
	s.note(err)
}

func (s *Service) loadPorts() error {
	b, err := os.ReadFile(s.portsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &s.down); err != nil {
		return fmt.Errorf("%s: %w", s.portsPath, err)
	}
	if s.down == nil {
		s.down = map[string][]downPort{}
	}
	return nil
}
