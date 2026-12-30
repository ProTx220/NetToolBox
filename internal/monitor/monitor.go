// Package monitor polls devices through their drivers and publishes what it sees.
//
// Every device is polled in the background (fleet round, every 30 s, a few at a time); a device
// someone has open in the UI is polled every 3 s. Sessions stay open between polls, so a poll is
// a few cheap requests. Interface rates are worked out here from two polls in a row.
//
// One lost poll is not news: a device that was online counts as away only after downAfter polls in a
// row failed. After the first miss it is asked again every few seconds, so a real outage still shows soon.
package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

const (
	fleetEvery    = 30 * time.Second
	watchEvery    = 3 * time.Second
	factsEvery    = 10 * time.Minute
	unreadEvery   = time.Minute // SMS are read from the SIM: not with every poll
	pollTimeout   = 20 * time.Second
	maxConcurrent = 32 // mostly waiting for the network
	downAfter     = 3
)

type Event struct {
	Type     string          `json:"type"` // "device" | "removed" | "alert" | "open"
	DeviceID string          `json:"deviceId"`
	Snapshot *model.Snapshot `json:"snapshot,omitempty"`
	Alert    any             `json:"alert,omitempty"` // package alerts tells the open UIs
	Path     string          `json:"path,omitempty"`  // open: the page a clicked notification of the desktop app is about
}

type Manager struct {
	store *inventory.Store
	hub   *Hub

	mu      sync.Mutex
	devices map[string]*entry
	watched map[string]int
	limits  Limits
}

type entry struct {
	busy sync.Mutex // one poll of a device at a time

	open    sync.Mutex // guards session, key, gen
	session driver.Session
	key     string         // device version the session was opened for
	via     driver.Session // the controller's session it works through
	gen     int            // bumped when the session is reopened

	pollGen     int // session generation the poll state below belongs to
	last        model.Snapshot
	facts       *model.Facts
	factsAt     time.Time
	unread      *int
	unreadAt    time.Time
	unsupported map[string]bool
	prev        map[string]ifaceSample
	misses      int
	missAt      time.Time // the first of them
	dog         watchdog
}

type ifaceSample struct {
	rx, tx       uint64
	at           time.Time
	rxBps, txBps *float64 // worked out then
}

func New(store *inventory.Store) *Manager {
	return &Manager{store: store, hub: newHub(), devices: map[string]*entry{}, watched: map[string]int{}, limits: DefaultLimits()}
}

// SetLimits changes what needs attention, from the next poll on.
func (m *Manager) SetLimits(l Limits) {
	m.mu.Lock()
	m.limits = l
	m.mu.Unlock()
}

func (m *Manager) Hub() *Hub { return m.hub }

// Run polls until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	// The fleet round has its own goroutine: with many devices away it takes a while, and the devices
	// someone looks at must not wait for it.
	fleetDone := make(chan struct{})
	go func() {
		defer close(fleetDone)
		fleet := time.NewTicker(fleetEvery)
		defer fleet.Stop()
		for {
			m.pollAll(ctx, nil)
			select {
			case <-ctx.Done():
				return
			case <-fleet.C:
			}
		}
	}()
	watch := time.NewTicker(watchEvery)
	defer watch.Stop()
	for {
		select {
		case <-ctx.Done():
			<-fleetDone
			m.closeAll()
			return
		case <-watch.C:
			m.mu.Lock()
			ids := make([]string, 0, len(m.watched))
			for id := range m.watched {
				ids = append(ids, id)
			}
			for id, e := range m.devices {
				if e.last.Misses > 0 && m.watched[id] == 0 { // away or just a lost poll?
					ids = append(ids, id)
				}
			}
			m.mu.Unlock()
			if len(ids) > 0 {
				go m.pollAll(ctx, ids)
			}
		}
	}
}

// Watch makes a device poll fast while someone looks at it.
func (m *Manager) Watch(id string) (stop func()) {
	m.mu.Lock()
	m.watched[id]++
	m.mu.Unlock()
	go m.Poll(context.Background(), id) // fresh data right away
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.watched[id]--; m.watched[id] <= 0 {
				delete(m.watched, id)
			}
			m.mu.Unlock()
		})
	}
}

// Last returns the latest snapshot of a device (State unknown before the first poll).
func (m *Manager) Last(id string) model.Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.devices[id]; ok && !e.last.CheckedAt.IsZero() {
		return e.last
	}
	return model.Snapshot{DeviceID: id, State: model.StateUnknown}
}

// Forget closes the session of a changed or removed device.
func (m *Manager) Forget(id string, removed bool) {
	m.mu.Lock()
	e := m.devices[id]
	delete(m.devices, id)
	m.mu.Unlock()
	if e != nil {
		e.open.Lock()
		if e.session != nil {
			go e.session.Close()
		}
		e.open.Unlock()
	}
	if removed {
		m.hub.Publish(Event{Type: "removed", DeviceID: id})
	}
}

// PollSoon polls devices in the background, a few at a time (after an import).
func (m *Manager) PollSoon(ids []string) {
	if len(ids) > 0 {
		go m.pollAll(context.Background(), ids)
	}
}

func (m *Manager) pollAll(ctx context.Context, ids []string) {
	if ids == nil {
		for _, d := range m.store.List() {
			ids = append(ids, d.ID)
		}
	}
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			m.Poll(ctx, id)
		}()
	}
	wg.Wait()
}

// Poll polls one device now and publishes the result. A poll already running for it is not doubled.
func (m *Manager) Poll(ctx context.Context, id string) model.Snapshot {
	d, err := m.store.Get(id)
	if err != nil {
		return model.Snapshot{DeviceID: id, State: model.StateUnknown, Error: err.Error()}
	}
	e := m.entryFor(id)
	if !e.busy.TryLock() {
		return m.Last(id)
	}
	defer e.busy.Unlock()

	pctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	snap := m.poll(pctx, d, e)
	if snap.State != model.StateOnline && ctx.Err() != nil {
		return m.Last(id) // whoever asked has gone (a closed browser tab): that says nothing about the device
	}

	m.mu.Lock()
	snap = e.settle(snap, m.limits)
	if m.devices[id] == e { // not forgotten meanwhile
		e.last = snap
	}
	m.mu.Unlock()
	m.hub.Publish(Event{Type: "device", DeviceID: id, Snapshot: &snap})
	return snap
}

// settle decides what a poll means after the ones before it: the state, since when, and what needs attention.
func (e *entry) settle(snap model.Snapshot, lim Limits) model.Snapshot {
	last, now := e.last, snap.CheckedAt
	switch {
	case snap.State == model.StateOnline || snap.State == model.StateAuthFailed: // it answered
		e.misses = 0
	case last.State == model.StateOnline:
		if e.misses++; e.misses == 1 {
			e.missAt = now
		}
		if e.misses < downAfter {
			held := last
			held.CheckedAt, held.Error, held.Misses, held.LatencyMs = now, snap.Error, e.misses, 0
			e.dog.missed()
			return held
		}
	}
	switch {
	case snap.State == last.State:
		snap.Since = last.Since
	case e.misses > 0:
		snap.Since = e.missAt
	default:
		snap.Since = now
	}
	if snap.State != model.StateOnline {
		e.dog.missed()
		if len(snap.Caps) == 0 {
			snap.Caps = last.Caps // keep the device's pages while it is away (rebooting, offline)
		}
	}
	snap.Issues = e.dog.check(&snap, lim, now)
	return snap
}

func (m *Manager) entryFor(id string) *entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.devices[id]
	if !ok {
		e = &entry{unsupported: map[string]bool{}, prev: map[string]ifaceSample{}, dog: watchdog{}}
		m.devices[id] = e
	}
	return e
}

func (m *Manager) poll(ctx context.Context, d inventory.Device, e *entry) model.Snapshot {
	snap := model.Snapshot{DeviceID: d.ID, CheckedAt: time.Now().UTC(), Facts: e.facts}

	s, gen, err := m.sessionFor(d, e)
	if err != nil {
		return failed(snap, err)
	}
	if gen != e.pollGen { // a new session: what we knew about the old one may be stale
		e.pollGen, e.facts, e.unsupported, e.prev = gen, nil, map[string]bool{}, map[string]ifaceSample{}
		e.unreadAt = time.Time{}
		snap.Facts = nil
	}

	start := time.Now()
	h, err := s.Health(ctx)
	if err != nil {
		if d.Parent != "" { // the controller knows what it is even while it is away
			if f, ferr := s.Facts(ctx); ferr == nil {
				e.facts, e.factsAt = &f, time.Now()
				snap.Facts = &f
			}
		}
		return failed(snap, err)
	}
	if d.Parent == "" { // otherwise it was the controller that answered
		snap.LatencyMs = max(1, time.Since(start).Milliseconds()) // 0 would read as "not measured"
	}
	snap.State = model.StateOnline
	snap.Health = &h

	// Back after an absence, or restarted between two polls: it may have been upgraded meanwhile.
	back := !e.last.CheckedAt.IsZero() && e.last.State != model.StateOnline || e.misses > 0 ||
		e.last.Health != nil && h.UptimeSec < e.last.Health.UptimeSec
	if e.facts == nil || back || time.Since(e.factsAt) > factsEvery || d.Parent != "" { // a controller's answer is here already
		if f, err := s.Facts(ctx); err == nil {
			e.facts, e.factsAt = &f, time.Now()
		}
	}
	snap.Facts = e.facts

	// Interfaces and modems in parallel; each goroutine writes only its own variables.
	var wg sync.WaitGroup
	var noIfaces, noModems, noSMS bool
	var unread *int
	if il, ok := s.(driver.InterfaceLister); ok && !e.unsupported["interfaces"] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ifs, err := il.Interfaces(ctx)
			noIfaces = errors.Is(err, driver.ErrUnsupported)
			if err == nil {
				snap.Interfaces = e.rates(ifs, time.Now())
			}
		}()
	}
	if rl, ok := s.(driver.RadioLister); ok {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := rl.Radios(ctx); err == nil {
				snap.Radios = rs
			}
		}()
	}
	if cc, ok := s.(driver.ClientCounter); ok {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if n, err := cc.ClientCount(ctx); err == nil {
				snap.Clients = &n
			}
		}()
	}
	if ml, ok := s.(driver.ModemLister); ok && !e.unsupported["mobile"] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ms, err := ml.Modems(ctx)
			noModems = errors.Is(err, driver.ErrUnsupported) || (err == nil && len(ms) == 0)
			if err == nil {
				snap.Modems = ms
			}
		}()
	}
	if ms, ok := s.(driver.Messenger); ok && !e.unsupported["messages"] && !e.unsupported["mobile"] && time.Since(e.unreadAt) > unreadEvery {
		e.unreadAt = time.Now() // also when it fails: a stuck SIM is not asked with every poll
		wg.Add(1)
		go func() {
			defer wg.Done()
			box, err := ms.Messages(ctx)
			noSMS = errors.Is(err, driver.ErrUnsupported) || errors.Is(err, config.ErrNotInstalled)
			if err == nil {
				n := box.Unread()
				unread = &n
			}
		}()
	}
	wg.Wait()
	if noSMS {
		e.unsupported["messages"] = true
	}
	if unread != nil {
		m.mu.Lock()
		e.unread = unread
		m.mu.Unlock()
	}
	m.mu.Lock()
	snap.Unread = e.unread
	m.mu.Unlock()
	if noIfaces {
		e.unsupported["interfaces"] = true
	}
	if noModems {
		e.unsupported["messages"] = true // no modem, no SMS
		e.unsupported["mobile"] = true
	}

	var lacks []string
	if l, ok := s.(driver.Lacking); ok {
		lacks = l.Lacks(ctx)
	}
	for _, c := range driver.Caps(s) {
		if !e.unsupported[c] && !slices.Contains(lacks, c) {
			snap.Caps = append(snap.Caps, c)
		}
	}
	return snap
}

// NoteUnread takes over the number of unread SMS from someone who just read the inbox.
func (m *Manager) NoteUnread(id string, n int) {
	m.mu.Lock()
	e, ok := m.devices[id]
	if !ok || e.last.CheckedAt.IsZero() || (e.unread != nil && *e.unread == n) {
		m.mu.Unlock()
		return
	}
	e.unread = &n
	e.last.Unread = &n
	snap := e.last
	m.mu.Unlock()
	m.hub.Publish(Event{Type: "device", DeviceID: id, Snapshot: &snap})
}

// sessionFor returns the open session of a device, opening it (again) when needed.
func (m *Manager) sessionFor(d inventory.Device, e *entry) (driver.Session, int, error) {
	// The controller's session first, before this entry is locked: closeAll takes the locks one by one.
	var via driver.Session
	if d.Parent != "" {
		p, err := m.store.Get(d.Parent)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: it is not in the list any more", driver.ErrNoController)
		}
		if via, _, err = m.sessionFor(p, m.entryFor(p.ID)); err != nil {
			return nil, 0, fmt.Errorf("%w: %w", driver.ErrNoController, err)
		}
	}
	e.open.Lock()
	defer e.open.Unlock()
	key := d.UpdatedAt.String()
	if e.session != nil && e.key == key && e.via == via {
		return e.session, e.gen, nil
	}
	if e.session != nil {
		go e.session.Close()
		e.session = nil
	}
	s, err := m.openSession(d, via)
	if err != nil {
		return nil, e.gen, err
	}
	e.session, e.key, e.via = s, key, via
	e.gen++
	return s, e.gen, nil
}

func (m *Manager) openSession(d inventory.Device, via driver.Session) (driver.Session, error) {
	if via != nil {
		c, ok := via.(driver.ControllerSession)
		if !ok {
			return nil, fmt.Errorf("%w: it manages no devices", driver.ErrNoController)
		}
		return c.OpenManaged(d.Ref)
	}
	drv, ok := driver.Get(d.Driver)
	if !ok {
		return nil, errors.New("unknown driver " + d.Driver)
	}
	t, err := m.store.Target(d)
	if err != nil {
		return nil, err
	}
	return drv.Open(t)
}

// Session gives other parts of the app (settings pages, actions) the device's open session,
// so they share its login with the monitor.
func (m *Manager) Session(id string) (driver.Session, error) {
	d, err := m.store.Get(id)
	if err != nil {
		return nil, err
	}
	s, _, err := m.sessionFor(d, m.entryFor(id))
	return s, err
}

// rates fills RxBps / TxBps from the previous poll. A counter that went back (restart) gives no rate.
func (e *entry) rates(ifs []model.Interface, now time.Time) []model.Interface {
	next := make(map[string]ifaceSample, len(ifs))
	for i := range ifs {
		it := &ifs[i]
		if it.Uncounted {
			continue
		}
		k := it.ID + "|" + it.Name
		at := it.CountedAt
		if at.IsZero() {
			at = now
		}
		if p, ok := e.prev[k]; ok && it.RxBps == nil && it.TxBps == nil {
			dt := at.Sub(p.at).Seconds()
			switch {
			case !it.CountedAt.IsZero() && dt <= 0: // the same count again
				it.RxBps, it.TxBps = p.rxBps, p.txBps
			case dt > 0.5 && it.RxBytes >= p.rx && it.TxBytes >= p.tx:
				it.RxBps = model.F(float64(it.RxBytes-p.rx) * 8 / dt)
				it.TxBps = model.F(float64(it.TxBytes-p.tx) * 8 / dt)
			}
		}
		next[k] = ifaceSample{rx: it.RxBytes, tx: it.TxBytes, at: at, rxBps: it.RxBps, txBps: it.TxBps}
	}
	e.prev = next
	return ifs
}

func failed(s model.Snapshot, err error) model.Snapshot {
	s.State = driver.Classify(err)
	s.Error = driver.Describe(err)
	return s
}

func (m *Manager) closeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.devices {
		e.open.Lock()
		if e.session != nil {
			e.session.Close()
		}
		e.open.Unlock()
	}
}

// TestResult answers "Test connection" in the Add device form.
type TestResult struct {
	OK      bool         `json:"ok"`
	State   model.State  `json:"state"`
	Message string       `json:"message"`
	Hint    string       `json:"hint,omitempty"`
	Facts   *model.Facts `json:"facts,omitempty"`
}

func Test(ctx context.Context, driverID string, t driver.Target) TestResult {
	drv, ok := driver.Get(driverID)
	if !ok {
		return TestResult{State: model.StateError, Message: "Unknown driver"}
	}
	s, err := drv.Open(t)
	if err != nil {
		return TestResult{State: model.StateError, Message: driver.Describe(err)}
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	f, err := s.Facts(ctx)
	if err != nil {
		r := TestResult{State: driver.Classify(err), Message: driver.Describe(err)}
		switch r.State {
		case model.StateOffline:
			reach := drv.Info().Reach
			if reach == "" {
				reach = "the device's management port"
			}
			r.Hint = "Check the address, and that this computer can reach " + reach
		case model.StateAuthFailed:
			r.Hint = "Check the username and password"
		}
		return r
	}
	msg := f.Vendor + " " + f.Model
	if f.Firmware != "" {
		msg += ", firmware " + f.Firmware
	}
	return TestResult{OK: true, State: model.StateOnline, Message: msg, Facts: &f}
}

// Sorted ids of devices currently watched (for diagnostics).
func (m *Manager) Watched() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.watched))
	for id := range m.watched {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
