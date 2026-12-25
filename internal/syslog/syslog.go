// Package syslog takes the messages devices send over the network, syslog (UDP and TCP) and SNMP traps (UDP),
// keeps those of known devices for some weeks, and raises an alert when one has a text somebody waits for.
//
// Syslog and the traps of SNMP v1 and v2c have no signatures: anybody who reaches the port can write in the name of a device. So it is
// off until somebody turns it on, only messages of known devices are kept, and each device has a limit.
package syslog

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/snmp"
	"nettoolbox/internal/topology"
)

type Deps struct {
	Store   *inventory.Store
	Monitor interface {
		Last(id string) model.Snapshot
		PollSoon(ids []string)
	}
	Alerts interface {
		Event(deviceID, kind, text string)
		Trouble(deviceID, kind, text string, since time.Time)
		Renew(deviceID, kind string)
		Expected(id string) bool
	}
	// Ends says what is behind the ports of each device. May be nil: then no port that goes down is a trouble.
	Ends func() map[string]map[string]topology.End
}

// Settings of the receiver.
type Settings struct {
	On   bool `json:"on"`
	Port int  `json:"port"`
	Days int  `json:"days"` // kept this long
	MB   int  `json:"mb"`   // and not more than this, squeezed

	Traps    bool `json:"traps"` // SNMP traps, on a port of their own
	TrapPort int  `json:"trapPort"`
}

var defaults = Settings{Port: 514, Days: 30, MB: 500, TrapPort: 162}

// Watch raises an alert when a message has its text.
type Watch struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Text  string   `json:"text,omitempty"`  // anywhere in the program or the message; upper and lower case alike
	Level string   `json:"level,omitempty"` // at least: warning or error; "": any
	Sites []string `json:"sites,omitempty"` // none: all
	Quiet int      `json:"quiet"`           // minutes without another alert for the same device
	Off   bool     `json:"off,omitempty"`
}

func (w Watch) matches(m message, site string) bool {
	if w.Off || w.Level == "error" && m.level > 3 || w.Level == "warning" && m.level > 4 || len(w.Sites) > 0 && !slices.Contains(w.Sites, site) {
		return false
	}
	return w.Text == "" || strings.Contains(strings.ToLower(m.app+" "+m.text), strings.ToLower(w.Text))
}

const (
	lookAgain = 30 * time.Second // who has which address, and whether the port can be had
	perSecond = 100              // messages of one device that are kept, over some time
	burst     = 3000
	queue     = 8192
	maxConns  = 300
	maxOthers = 50 // senders nobody knows that are remembered
	maxLine   = 64 << 10
)

type heard struct {
	last    time.Time
	count   int
	dropped int
	tokens  float64
	at      time.Time
}

// Stranger sends messages, and no device has its address or its name.
type Stranger struct {
	Address string    `json:"address"`
	Host    string    `json:"host,omitempty"`
	Last    time.Time `json:"last"`
	Count   int       `json:"count"`
	Text    string    `json:"text"`              // the last one
	Several bool      `json:"several,omitempty"` // devices share this address, and the name fits none or many
	Why     string    `json:"why,omitempty"`     // a trap that could not be read, maybe of a known device
}

type Service struct {
	Deps
	path string
	now  func() time.Time
	log  *files
	in   chan packet
	wake chan struct{}

	mu       sync.Mutex
	set      Settings
	watches  []Watch
	who      index
	heard    map[string]*heard // since the start
	others   map[string]*Stranger
	fired    map[string]time.Time // watch and device
	fault    string               // why nothing can be received
	noTraps  string               // why no traps
	lost     int                  // came faster than they could be taken
	names    map[string][]netip.Addr
	devices  map[string]inventory.Device
	lastSave error

	// Of the traps; only for the goroutine that takes messages.
	portsPath string
	down      map[string][]downPort
	keys      map[string]*snmp.Keys
	keyed     map[string]time.Time // when keys were made for a device
	polled    map[string]time.Time
	stale     map[string]bool // to be read again
	ends      map[string]map[string]topology.End
	endsAt    time.Time
}

type packet struct {
	from  netip.Addr
	text  string
	trap  bool
	reply func([]byte)
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, path: filepath.Join(dataDir, "syslog.json"), now: time.Now, in: make(chan packet, queue), wake: make(chan struct{}, 1),
		set: defaults, heard: map[string]*heard{}, others: map[string]*Stranger{}, fired: map[string]time.Time{}, names: map[string][]netip.Addr{},
		portsPath: filepath.Join(dataDir, "traps.json"), down: map[string][]downPort{}, keys: map[string]*snmp.Keys{}, keyed: map[string]time.Time{}, polled: map[string]time.Time{}, stale: map[string]bool{}}
	b, err := os.ReadFile(s.path)
	if err == nil {
		var c struct {
			Settings Settings
			Watches  []Watch
		}
		c.Settings = defaults // an older version did not write all of them
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
		s.set, s.watches = c.Settings, c.Watches
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if s.log, err = openFiles(filepath.Join(dataDir, "syslog")); err != nil {
		return nil, err
	}
	if err := s.loadPorts(); err != nil {
		return nil, err
	}
	s.look()
	s.checkPorts()
	return s, nil
}

// save writes the settings and takes them over. Called with the lock.
func (s *Service) save(set Settings, watches []Watch) error {
	b, err := json.Marshal(map[string]any{"settings": set, "watches": watches})
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := safefile.Rename(s.path+".tmp", s.path); err != nil {
		return err
	}
	s.set, s.watches = set, watches
	return nil
}

func (s *Service) SetSettings(in Settings) error {
	in.TrapPort = cmp.Or(in.TrapPort, defaults.TrapPort)
	switch {
	case in.Port < 1 || in.Port > 65535 || in.TrapPort < 1 || in.TrapPort > 65535:
		return errors.New("the port has to be between 1 and 65535")
	case in.On && in.Traps && in.Port == in.TrapPort:
		return errors.New("syslog and SNMP traps need a port each")
	case in.Days < 1 || in.Days > 3650:
		return errors.New("messages can be kept for 1 to 3650 days")
	case in.MB < 20 || in.MB > 1_000_000:
		return errors.New("give the messages at least 20 MB")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.save(in, s.watches); err != nil {
		return err
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

var ErrNotFound = errors.New("no such alert text")

func (s *Service) Watches() []Watch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Watch{}, s.watches...)
}

// SaveWatch adds one, or changes the one with its id.
func (s *Service) SaveWatch(w Watch) (Watch, error) {
	w.Name, w.Text = strings.TrimSpace(w.Name), strings.TrimSpace(w.Text)
	switch {
	case w.Name == "" || utf8.RuneCountInString(w.Name) > 60:
		return w, errors.New("give it a name of up to 60 characters")
	case utf8.RuneCountInString(w.Text) > 200:
		return w, errors.New("the text is too long")
	case !slices.Contains([]string{"", "warning", "error"}, w.Level):
		return w, errors.New("no such level")
	case w.Text == "" && w.Level == "":
		return w, errors.New("say which text or which level: this would be an alert for every message")
	case w.Quiet < 1 || w.Quiet > 7*24*60:
		return w, errors.New("the pause has to be between 1 minute and a week")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.watches)
	if w.ID == "" {
		if len(next) >= 100 {
			return w, errors.New("there are 100 already")
		}
		b := make([]byte, 6)
		rand.Read(b)
		w.ID = hex.EncodeToString(b)
		next = append(next, w)
	} else if i := slices.IndexFunc(next, func(x Watch) bool { return x.ID == w.ID }); i >= 0 {
		next[i] = w
	} else {
		return w, ErrNotFound
	}
	return w, s.save(s.set, next)
}

func (s *Service) DeleteWatch(id string) (Watch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.watches, func(x Watch) bool { return x.ID == id })
	if i < 0 {
		return Watch{}, ErrNotFound
	}
	w := s.watches[i]
	return w, s.save(s.set, slices.Delete(slices.Clone(s.watches), i, i+1))
}

// Heard is what a device has sent since the program was started.
type Heard struct {
	Last    time.Time `json:"last"`
	Count   int       `json:"count"`
	Dropped int       `json:"dropped,omitempty"` // over its limit, not kept
}

type State struct {
	On    bool             `json:"on"` // syslog, traps or both
	Fault string           `json:"fault,omitempty"`
	Heard map[string]Heard `json:"heard"`
}

func (s *Service) State(sees func(device string) bool) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := State{On: s.set.On || s.set.Traps, Fault: strings.TrimSpace(s.fault + " " + s.noTraps), Heard: map[string]Heard{}}
	for id, h := range s.heard {
		if sees(id) {
			out.Heard[id] = Heard{h.last, h.count, h.dropped}
		}
	}
	return out
}

// Receiver is how the receiver stands, for who sets it up.
type Receiver struct {
	Settings
	Fault     string     `json:"fault,omitempty"`
	TrapFault string     `json:"trapFault,omitempty"`
	Bytes     int64      `json:"bytes"`
	Oldest    time.Time  `json:"oldest,omitzero"`
	Lost      int        `json:"lost,omitempty"`
	Others    []Stranger `json:"others"`
	Addresses []string   `json:"addresses"` // of this computer, those in the network of most devices first
}

func (s *Service) Receiver() Receiver {
	bytes, oldest := s.log.usage()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Receiver{Settings: s.set, Fault: s.fault, TrapFault: s.noTraps, Bytes: bytes, Oldest: oldest, Lost: s.lost, Others: []Stranger{}, Addresses: s.addresses()}
	for _, o := range s.others {
		out.Others = append(out.Others, *o)
	}
	slices.SortFunc(out.Others, func(a, b Stranger) int { return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Address, b.Address)) })
	return out
}

func (s *Service) Search(q Query) (Page, error) { return s.log.search(q) }

// addresses: called with the lock.
func (s *Service) addresses() []string {
	near := map[string]int{}
	out := []string{}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		if _, err := net.InterfaceByName("docker0"); err != nil { // not in the network of the host either: devices do not reach our own addresses
			return out
		}
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		list, _ := i.Addrs()
		for _, a := range list {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast() {
				ip := n.IP.String()
				out = append(out, ip)
				for d := range s.who.main {
					if n.Contains(d.AsSlice()) {
						near[ip]++
					}
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return near[b] - near[a] })
	return out
}

// Run receives until ctx ends.
func (s *Service) Run(ctx context.Context) {
	defer func() {
		if err := s.log.close(); err != nil {
			log.Printf("syslog: %v", err)
		}
	}()
	logs, traps := port{open: s.listen}, port{open: s.listenTraps}
	defer logs.close()
	defer traps.close()
	listen := func() {
		s.mu.Lock()
		set := s.set
		s.mu.Unlock()
		fault, noTraps := logs.set(ctx, set.On, set.Port), traps.set(ctx, set.Traps, set.TrapPort)
		s.mu.Lock()
		s.fault, s.noTraps = fault, noTraps
		s.mu.Unlock()
	}
	listen()
	names := make(chan struct{}, 1)
	resolve := func() {
		select {
		case names <- struct{}{}: // one at a time
			go func() { defer func() { <-names }(); s.resolve(ctx) }()
		default:
		}
	}
	resolve()
	flush, look := time.NewTicker(time.Second), time.NewTicker(lookAgain)
	defer flush.Stop()
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-s.in:
			if p.trap {
				s.takeTrap(p)
			} else {
				s.take(p)
			}
		case <-s.wake:
			s.look()
			listen()
		case <-flush.C:
			s.note(s.log.flush())
			s.readAgain(s.now())
		case <-look.C:
			listen()
			resolve()
			s.look()
			s.checkPorts()
			s.mu.Lock()
			set := s.set
			s.mu.Unlock()
			s.log.tidy(s.now(), time.Duration(set.Days)*24*time.Hour, int64(set.MB)<<20)
		}
	}
}

// note writes a trouble with the files to the log of the program, once.
func (s *Service) note(err error) {
	if err != nil && (s.lastSave == nil || err.Error() != s.lastSave.Error()) {
		log.Printf("syslog: %v", err)
	}
	s.lastSave = err
}

// port is one that is listened on, or not.
type port struct {
	open func(ctx context.Context, port int) (stop func(), err error)
	stop func()
	at   int
}

func (p *port) close() {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
}

// set opens or closes it as wanted, and says why it cannot.
func (p *port) set(ctx context.Context, on bool, at int) (fault string) {
	if !on || at != p.at {
		p.close()
	}
	if p.stop == nil && on {
		var err error
		if p.stop, err = p.open(ctx, at); err != nil {
			fault = why(err, at)
		}
		p.at = at
	}
	return fault
}

func why(err error, port int) string {
	switch {
	case errors.Is(err, fs.ErrPermission) && port < 1024 && runtime.GOOS != "windows":
		return fmt.Sprintf("Port %d is only for root here. Choose one above 1023, or let the program use low ports.", port)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Sprintf("The system does not let NetToolBox use port %d.", port)
	case inUse(err):
		return fmt.Sprintf("Another program uses port %d. End it, or choose another port.", port)
	}
	return err.Error()
}

// listenUDP: Windows gives a port for IPv4 and IPv6 at once even when another program has it for IPv4 and
// gets all the messages (its own SNMP Trap service does), so it is asked for IPv4 alone first.
func listenUDP(addr string) (net.PacketConn, error) {
	try, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return nil, err
	}
	try.Close()
	return net.ListenPacket("udp", addr)
}

// listen opens the port for UDP and TCP; stop closes both and waits for what is being read.
func (s *Service) listen(ctx context.Context, port int) (stop func(), err error) {
	addr := ":" + strconv.Itoa(port)
	u, err := listenUDP(addr)
	if err != nil {
		return nil, err
	}
	t, err := net.Listen("tcp", addr)
	if err != nil {
		u.Close()
		return nil, err
	}
	conn := u.(*net.UDPConn)
	conn.SetReadBuffer(4 << 20)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		b := make([]byte, 64<<10)
		for {
			n, from, err := conn.ReadFromUDPAddrPort(b)
			if ctx.Err() != nil {
				return
			}
			if n > 0 {
				s.put(from.Addr(), string(b[:n]))
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond) // Windows reports the troubles of others here
			}
		}
	})
	wg.Go(func() {
		slots := make(chan struct{}, maxConns)
		for {
			c, err := t.Accept()
			if ctx.Err() != nil {
				if err == nil {
					c.Close()
				}
				return
			}
			if err != nil {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				c.Close()
				continue
			}
			wg.Go(func() {
				defer func() { <-slots }()
				defer context.AfterFunc(ctx, func() { c.Close() })()
				defer c.Close()
				s.stream(c)
			})
		}
	})
	return func() { cancel(); u.Close(); t.Close(); wg.Wait() }, nil
}

func (s *Service) listenTraps(ctx context.Context, port int) (stop func(), err error) {
	u, err := listenUDP(":" + strconv.Itoa(port))
	if err != nil {
		return nil, err
	}
	conn := u.(*net.UDPConn)
	conn.SetReadBuffer(1 << 20)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		b := make([]byte, 64<<10)
		for {
			n, from, err := conn.ReadFromUDPAddrPort(b)
			if ctx.Err() != nil {
				return
			}
			if n > 0 {
				s.hand(packet{from.Addr().Unmap(), string(b[:n]), true, func(r []byte) { conn.WriteToUDPAddrPort(r, from) }})
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond)
			}
		}
	})
	return func() { cancel(); u.Close(); wg.Wait() }, nil
}

func (s *Service) put(from netip.Addr, text string) { s.hand(packet{from: from.Unmap(), text: text}) }

// hand gives a message over; when too many come at once it is lost, as syslog over UDP does it.
func (s *Service) hand(p packet) {
	select {
	case s.in <- p:
	default:
		s.mu.Lock()
		s.lost++
		s.mu.Unlock()
	}
}

// stream reads messages from a connection: one on each line, or with their length in front (RFC 6587).
func (s *Service) stream(c net.Conn) {
	ap, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return
	}
	r := bufio.NewReaderSize(c, maxLine)
	for {
		c.SetReadDeadline(time.Now().Add(2 * time.Hour))
		if b, err := r.Peek(1); err != nil {
			return
		} else if b[0] >= '1' && b[0] <= '9' {
			if n := length(r); n > 0 {
				b := make([]byte, n)
				if _, err := readFull(r, b); err != nil {
					return
				}
				s.put(ap.Addr(), string(b))
				continue
			}
		}
		line, err := r.ReadSlice('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			s.put(ap.Addr(), string(line))
		}
		for errors.Is(err, bufio.ErrBufferFull) { // the rest of a line without end
			_, err = r.ReadSlice('\n')
		}
		if err != nil {
			return
		}
	}
}

func readFull(r *bufio.Reader, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		k, err := r.Read(b[n:])
		n += k
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// length takes "123 " from the front when a message with a priority follows; 0: there is none.
func length(r *bufio.Reader) int {
	for n := 2; n <= 7; n++ {
		b, err := r.Peek(n)
		if err != nil {
			return 0
		}
		if c := b[n-1]; c == '<' && b[n-2] == ' ' {
			k, err := strconv.Atoi(string(b[:n-2]))
			if err != nil || k < 1 || k > maxLine {
				return 0
			}
			r.Discard(n - 1)
			return k
		} else if c != ' ' && (c < '0' || c > '9') {
			return 0
		}
	}
	return 0
}

// take is where a message is given to its device, kept, and compared with the texts somebody waits for.
func (s *Service) take(p packet) {
	m := parse(p.text, p.from)
	if m.text == "" && m.app == "" {
		return
	}
	now := s.now()
	s.mu.Lock()
	id, several := s.who.find(m)
	d, known := s.devices[id]
	if !known {
		s.stranger(m, several, now)
		s.mu.Unlock()
		return
	}
	m.named(s.who.name[id])
	s.mu.Unlock()
	if d.Driver == "routeros" && !m.topics && m.app != "" && m.host != "" { // "input: in:ether1": a chain, no program
		if _, text, ok := strings.Cut(m.rest, m.host+" "); ok {
			m.app, m.text = "", short(text)
		}
	}
	s.keep(d, m, now)
}

// keep writes a message of a device down and raises what somebody waits for; false: the device sends too much.
func (s *Service) keep(d inventory.Device, m message, now time.Time) bool {
	id := d.ID
	s.mu.Lock()
	h := s.heard[id]
	if h == nil {
		h = &heard{tokens: burst, at: now}
		s.heard[id] = h
	}
	h.last = now.UTC()
	h.tokens = min(burst, h.tokens+max(0, now.Sub(h.at).Seconds())*perSecond)
	h.at = now
	if h.tokens < 1 {
		h.dropped++
		s.mu.Unlock()
		return false
	}
	h.tokens--
	h.count++
	var events []string
	for _, w := range s.watches {
		if key := w.ID + " " + id; w.matches(m, d.Site) && now.Sub(s.fired[key]) >= time.Duration(w.Quiet)*time.Minute {
			s.fired[key] = now
			text := m.text
			if r := []rune(text); len(r) > 200 {
				text = string(r[:200]) + "…"
			}
			events = append(events, w.Name+": "+text)
		}
	}
	s.mu.Unlock()
	s.log.add(now, id, m.level, strings.ReplaceAll(m.app, "\t", " "), m.text)
	for _, e := range events {
		s.Alerts.Event(id, alerts.KindLog, e)
	}
	return true
}

func (s *Service) stranger(m message, several bool, now time.Time) {
	key := m.from.String()
	if several {
		key += " " + m.host
	}
	s.unknown(key, Stranger{Address: m.from.String(), Host: m.host, Text: m.text, Several: several}, now)
}

// unknown remembers a sender whose message is not kept.
func (s *Service) unknown(key string, x Stranger, now time.Time) {
	o := s.others[key]
	if o == nil {
		if len(s.others) >= maxOthers {
			oldest := ""
			for k, x := range s.others {
				if oldest == "" || x.Last.Before(s.others[oldest].Last) {
					oldest = k
				}
			}
			delete(s.others, oldest)
		}
		o = &Stranger{}
		s.others[key] = o
	}
	x.Last, x.Count = now.UTC(), o.Count+1
	if r := []rune(x.Text); len(r) > 200 {
		x.Text = string(r[:200]) + "…"
	}
	*o = x
}
