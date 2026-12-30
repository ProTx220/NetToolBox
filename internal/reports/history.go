// Package reports keeps a history of the devices, day by day, and makes reports of it: how long they
// answered, when they did not, what went through them and what was done to them. Reports are looked at,
// saved as a file, or sent on a schedule.
//
// Only what was really watched counts. The hours in which NetToolBox was not running, or could not know
// (a controller was away), are in no figure, and a report says how much of its time was watched.
package reports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
)

const (
	keepDays   = 400
	keepEvents = 20000
	// Without a poll for this long nobody knows how the device was. A round over a large fleet with many
	// devices away takes minutes.
	gap       = 5 * time.Minute
	saveEvery = 2 * time.Minute
	saveNews  = 2 * time.Second // an outage that began or ended, a new firmware
	dayForm   = "2006-01-02"
)

// tally is one device on one day.
type tally struct {
	Name     string `json:"name"` // as they were on that day
	Site     string `json:"site,omitempty"`
	Up       int64  `json:"up,omitempty"` // ms
	Down     int64  `json:"down,omitempty"`
	Planned  int64  `json:"planned,omitempty"` // away in a maintenance window
	Restarts int    `json:"restarts,omitempty"`
	Counted  bool   `json:"counted,omitempty"` // it tells the bytes of its way out
	Rx       uint64 `json:"rx,omitempty"`
	Tx       uint64 `json:"tx,omitempty"`
}

type day struct {
	devices map[string]*tally
	dirty   bool
}

// Outage is one absence of a device.
type Outage struct {
	Device  string    `json:"device"`
	Name    string    `json:"name"`
	Site    string    `json:"site,omitempty"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end,omitzero"` // absent: it lasts
	Planned bool      `json:"planned,omitempty"`
	Seen    time.Time `json:"seen"` // the last time it was found away
}

// Change is another firmware found on a device.
type Change struct {
	Device string    `json:"device"`
	Name   string    `json:"name"`
	Site   string    `json:"site,omitempty"`
	Time   time.Time `json:"time"`
	From   string    `json:"from"`
	To     string    `json:"to"`
}

type events struct {
	Outages  []*Outage         `json:"outages"` // oldest first
	Changes  []Change          `json:"changes"`
	Firmware map[string]string `json:"firmware"` // what each device had last
}

const (
	nothing = iota // not known
	up
	down
)

// track is what is remembered of a device between two polls.
type track struct {
	at     time.Time // up to here its time is counted
	state  int
	uptime int64
	ports  map[string][2]uint64
}

func (s *Service) dayPath(name string) string {
	return filepath.Join(s.dir, "days", name+".json")
}

func readFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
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

// day gives a day to write on. Called with the lock.
func (s *Service) day(name string) *day {
	d := s.days[name]
	if d == nil {
		d = &day{devices: map[string]*tally{}}
		if err := readFile(s.dayPath(name), &d.devices); err != nil {
			log.Printf("reports: %v", err) // a damaged day is begun anew, once
		}
		if d.devices == nil {
			d.devices = map[string]*tally{}
		}
		s.days[name] = d
	}
	return d
}

func (s *Service) tally(d inventory.Device, t time.Time) *tally {
	x := s.day(t.Local().Format(dayForm))
	x.dirty = true
	y := x.devices[d.ID]
	if y == nil {
		y = &tally{}
		x.devices[d.ID] = y
	}
	y.Name, y.Site = d.Name, d.Site
	return y
}

func midnight(t time.Time) time.Time {
	t = t.Local()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// spend counts a stretch of time, on each day it touches.
func (s *Service) spend(d inventory.Device, from, to time.Time, state int) {
	for state != nothing && from.Before(to) {
		end := midnight(from).AddDate(0, 0, 1)
		if to.Before(end) {
			end = to
		}
		t, ms := s.tally(d, from), end.Sub(from).Milliseconds()
		switch {
		case state == up:
			t.Up += ms
		case s.planned(d.Site, from):
			t.Planned += ms
		default:
			t.Down += ms
		}
		from = end
	}
}

func (s *Service) planned(site string, t time.Time) bool {
	return s.Planned != nil && s.Planned(site, t)
}

func stateOf(sn model.Snapshot) int {
	switch sn.State {
	case model.StateOnline, model.StateAuthFailed, model.StateError: // it is there
		return up
	case model.StateOffline:
		return down
	}
	return nothing
}

// see takes one poll of a device.
func (s *Service) see(d inventory.Device, sn model.Snapshot, now time.Time) {
	if sn.Misses > 0 {
		return // away, or only a lost poll? The next ones say, and also since when
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now = now.Round(0) // the clock on the wall: a computer that slept did not watch
	t := s.tracks[d.ID]
	if t == nil {
		t = &track{}
		s.tracks[d.ID] = t
	}
	state := stateOf(sn)
	from := t.at
	if from.IsZero() || now.Before(from) || now.Sub(from) > gap {
		from = now
	}
	if state == down && t.state == up {
		since := sn.Since
		if since.Before(from) {
			since = from
		}
		if since.After(now) {
			since = now
		}
		s.spend(d, from, since, up)
		s.spend(d, since, now, down)
	} else {
		s.spend(d, from, now, t.state)
	}
	t.at, t.state = now, state

	switch o := s.lasting(d.ID); {
	case state == down && o == nil:
		since := sn.Since
		if since.IsZero() || since.After(now) {
			since = now
		}
		s.ev.Outages = append(s.ev.Outages, &Outage{Device: d.ID, Name: d.Name, Site: d.Site, Start: since.UTC(), Seen: now.UTC(), Planned: s.planned(d.Site, since)})
		s.evDirty, s.news = true, true
	case state == down:
		o.Seen, s.evDirty = now.UTC(), true
	case state == up && o != nil:
		s.end(o, now)
	}
	if sn.State == model.StateOnline {
		s.look(d, t, sn, now)
	}
}

// look reads the uptime, the firmware and the counters.
func (s *Service) look(d inventory.Device, t *track, sn model.Snapshot, now time.Time) {
	restarted := false
	if sn.Health != nil && sn.Health.UptimeSec > 0 { // 0: it does not say
		if restarted = t.uptime > 0 && sn.Health.UptimeSec+60 < t.uptime; restarted {
			s.tally(d, now).Restarts++
		}
		t.uptime = sn.Health.UptimeSec
	}
	if sn.Facts != nil && sn.Facts.Firmware != "" {
		if was, is := s.ev.Firmware[d.ID], sn.Facts.Firmware; was != is {
			if was != "" {
				s.ev.Changes = append(s.ev.Changes, Change{Device: d.ID, Name: d.Name, Site: d.Site, Time: now.UTC(), From: was, To: is})
			}
			s.ev.Firmware[d.ID] = is
			s.evDirty, s.news = true, true
		}
	}
	ports := map[string][2]uint64{}
	for _, i := range wayOut(sn) {
		have := [2]uint64{i.RxBytes, i.TxBytes}
		key := i.ID + " " + i.Name
		ports[key] = have
		y := s.tally(d, now)
		y.Counted = true
		was, known := t.ports[key]
		if !known {
			continue
		}
		for n, sum := range []*uint64{&y.Rx, &y.Tx} {
			switch {
			case have[n] >= was[n]:
				*sum += have[n] - was[n]
			case restarted: // it counts from the beginning
				*sum += have[n]
			}
		}
	}
	if len(ports) > 0 || sn.Facts != nil {
		t.ports = ports
	}
}

// wayOut gives the ports towards the rest of the network: what goes through them is the traffic of the
// device, and no byte is counted twice. Not every device tells which they are.
func wayOut(sn model.Snapshot) []model.Interface {
	var out []model.Interface
	for _, i := range sn.Interfaces {
		if i.Uplink && !i.Uncounted {
			out = append(out, i)
		}
	}
	if len(out) > 0 || sn.Facts == nil || sn.Facts.Gateway == "" {
		return out
	}
	ip, err := netip.ParseAddr(sn.Facts.Gateway)
	for _, i := range sn.Interfaces {
		if i.Uncounted {
			continue
		}
		if err != nil { // PPPoE, LTE: the gateway is a port
			if i.Name == sn.Facts.Gateway {
				return []model.Interface{i}
			}
			continue
		}
		if slices.ContainsFunc(i.Addrs, func(a string) bool {
			p, err := netip.ParsePrefix(a)
			return err == nil && p.Contains(ip)
		}) {
			return []model.Interface{i}
		}
	}
	return nil
}

func (s *Service) lasting(id string) *Outage {
	for i := len(s.ev.Outages) - 1; i >= 0; i-- {
		if o := s.ev.Outages[i]; o.Device == id {
			if o.End.IsZero() {
				return o
			}
			return nil
		}
	}
	return nil
}

// end closes an outage: now, or when it was seen last if nobody watched since.
func (s *Service) end(o *Outage, now time.Time) {
	o.End = now.UTC()
	if now.Sub(o.Seen) > gap {
		o.End = o.Seen
	}
	s.evDirty, s.news = true, true
}

// Events gives the absences and firmware changes of a device that touch a span, oldest first.
func (s *Service) Events(id string, from, to time.Time) ([]Outage, []Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	outages, changes := []Outage{}, []Change{}
	for _, o := range s.ev.Outages {
		if o.Device == id && o.Start.Before(to) && (o.End.IsZero() || o.End.After(from)) {
			outages = append(outages, *o)
		}
	}
	for _, c := range s.ev.Changes {
		if c.Device == id && !c.Time.Before(from) && c.Time.Before(to) {
			changes = append(changes, c)
		}
	}
	return outages, changes
}

func (s *Service) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tracks, id)
	if _, ok := s.ev.Firmware[id]; ok {
		delete(s.ev.Firmware, id)
		s.evDirty = true
	}
	if o := s.lasting(id); o != nil {
		s.end(o, s.now())
	}
}

// Run follows the monitor and sends what is due, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	events, unsub := s.Monitor.Hub().Subscribe()
	defer unsub()
	s.begin()
	save := time.NewTicker(saveEvery)
	defer save.Stop()
	look := time.NewTicker(20 * time.Second)
	defer look.Stop()
	var soon <-chan time.Time // news is written at once, what comes together in one go
	for {
		select {
		case <-ctx.Done():
			s.wg.Wait()
			s.save()
			return
		case e := <-events:
			switch {
			case e.Type == "removed":
				s.forget(e.DeviceID)
			case e.Type == "device" && e.Snapshot != nil:
				if d, err := s.Store.Get(e.DeviceID); err == nil {
					s.see(d, *e.Snapshot, s.now())
				}
			}
			s.mu.Lock()
			if s.news && soon == nil {
				soon = time.After(saveNews)
			}
			s.news = false
			s.mu.Unlock()
		case <-soon:
			soon = nil
			s.save()
		case <-save.C:
			s.save()
		case <-look.C:
			s.sendDue(ctx)
		case <-s.wake:
			s.sendDue(ctx)
		}
	}
}

// begin: devices that were removed while nobody watched.
func (s *Service) begin() {
	here := map[string]bool{}
	for _, d := range s.Store.List() {
		here[d.ID] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.ev.Outages {
		if o.End.IsZero() && !here[o.Device] {
			o.End, s.evDirty = o.Seen, true
		}
	}
}

// save writes what changed and lets go of what is old.
func (s *Service) save() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	today := now.Local().Format(dayForm)
	oldest := midnight(now).AddDate(0, 0, -keepDays)
	for name, d := range s.days {
		if d.dirty {
			if err := writeFile(s.dayPath(name), d.devices); err != nil {
				log.Printf("reports: %v", err)
				continue
			}
			d.dirty = false
		}
		if name != today {
			delete(s.days, name)
		}
	}
	if s.evDirty {
		s.ev.Outages = slices.DeleteFunc(s.ev.Outages, func(o *Outage) bool { return !o.End.IsZero() && o.End.Before(oldest) })
		s.ev.Outages = s.ev.Outages[max(0, len(s.ev.Outages)-keepEvents):]
		s.ev.Changes = slices.DeleteFunc(s.ev.Changes, func(c Change) bool { return c.Time.Before(oldest) })
		s.ev.Changes = s.ev.Changes[max(0, len(s.ev.Changes)-keepEvents):]
		if err := writeFile(filepath.Join(s.dir, "events.json"), s.ev); err != nil {
			log.Printf("reports: %v", err)
		} else {
			s.evDirty = false
		}
	}
	if s.tidied != today {
		s.tidied = today
		list, _ := os.ReadDir(filepath.Join(s.dir, "days"))
		for _, f := range list {
			if name, ok := strings.CutSuffix(f.Name(), ".json"); ok && name < oldest.Format(dayForm) {
				os.Remove(filepath.Join(s.dir, "days", f.Name()))
			}
		}
	}
}

// history gives the days of a span [from, to), as copies.
func (s *Service) history(from, to time.Time) (map[string]map[string]tally, error) {
	out := map[string]map[string]tally{}
	for at := from; at.Before(to); at = at.AddDate(0, 0, 1) {
		name := at.Format(dayForm)
		s.mu.Lock()
		if d := s.days[name]; d != nil {
			x := map[string]tally{}
			for id, t := range d.devices {
				x[id] = *t
			}
			out[name] = x
			s.mu.Unlock()
			continue
		}
		s.mu.Unlock()
		x := map[string]tally{}
		if err := readFile(s.dayPath(name), &x); err != nil {
			return nil, err
		}
		if len(x) > 0 {
			out[name] = maps.Clone(x)
		}
	}
	return out, nil
}
