package alerts

import (
	"context"
	"slices"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
)

// Run follows the monitor and delivers messages until ctx ends.
func (s *Service) Run(ctx context.Context) {
	events, unsub := s.mon.Hub().Subscribe()
	defer unsub()
	second := time.NewTicker(time.Second)
	defer second.Stop()
	for {
		select {
		case <-ctx.Done():
			s.Flush()
			return
		case e := <-events:
			switch {
			case e.Type == "removed":
				s.forget(e.DeviceID, time.Now().UTC())
			case e.Type == "device" && e.Snapshot != nil:
				if d, err := s.store.Get(e.DeviceID); err == nil {
					s.see(d, *e.Snapshot, time.Now().UTC())
				}
			}
		case <-second.C:
			now := time.Now().UTC()
			s.tick(now)
			s.deliver(ctx, now)
			s.Flush()
		}
	}
}

// ExpectRestart: we restart this device ourselves, so its absence for a few minutes is no trouble.
func (s *Service) ExpectRestart(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expected[id] = time.Now().Add(expectFor)
}

// Expected: a device is away because we restart it.
func (s *Service) Expected(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.expected[id])
}

// Trouble says that something is wrong with a device since a moment, for things the monitor does not
// see. It lasts until the same is said with an empty text.
func (s *Service) Trouble(deviceID, kind, text string, since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.DeleteFunc(slices.Clone(s.reported[deviceID]), func(i model.Issue) bool { return i.Kind == kind })
	if text != "" {
		list = append(list, model.Issue{Kind: kind, Level: model.LevelWarn, Text: text, Since: since})
	}
	if len(list) == 0 {
		delete(s.reported, deviceID)
	} else {
		s.reported[deviceID] = list
	}
}

// Renew has an open alert told again: there is more to it than when it was told.
func (s *Service) Renew(deviceID, kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.openAlert(deviceID, kind); a != nil && a.Told {
		a.Told = false
		s.dirty = true
	}
}

// Limit is the measure of a rule.
func (s *Service) Limit(kind string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.rule(kind); r.Limit != nil {
		return *r.Limit
	}
	return 0
}

// Event records something that happened to a device.
func (s *Service) Event(deviceID, kind, text string) {
	d, err := s.store.Get(deviceID)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := time.Now().UTC(); s.rule(kind).On {
		s.raise(d, Alert{Kind: kind, Level: model.LevelWarn, Text: text, Start: now, End: now}, now)
	}
}

// Found records a device that is not in the list: it has no id and no site.
func (s *Service) Found(name, host, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := time.Now().UTC(); s.rule(KindFound).On {
		s.raise(inventory.Device{Name: name, Host: host}, Alert{Kind: KindFound, Level: model.LevelWarn, Text: text, Start: now, End: now}, now)
	}
}

// see takes one poll of a device.
func (s *Service) see(d inventory.Device, sn model.Snapshot, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sn.Misses > 0 || sn.State == model.StateUnknown || sn.State == model.StateNoController {
		delete(s.looks, d.ID) // nothing is sure until the next poll
		return
	}
	online := sn.State == model.StateOnline

	restarted := false
	if online && sn.Health != nil && sn.Health.UptimeSec > 0 { // 0: it does not say
		before, known := s.uptime[d.ID]
		restarted = known && sn.Health.UptimeSec+60 < before
		s.uptime[d.ID] = sn.Health.UptimeSec
	}
	if until, ok := s.expected[d.ID]; ok {
		switch {
		case restarted || !now.Before(until):
			delete(s.expected, d.ID)
			restarted = false
		case !online:
			delete(s.looks, d.ID)
			return
		}
	}
	if r := s.rule(kindRestart); restarted && r.On {
		up := time.Duration(sn.Health.UptimeSec) * time.Second
		s.raise(d, Alert{Kind: kindRestart, Level: model.LevelWarn, Text: "Restarted", Start: now.Add(-up), End: now.Add(-up)}, now)
	}

	l := look{device: d, online: online, issues: sn.Issues}
	s.looks[d.ID] = l
	s.weigh(l, now)
}

// look is what the last poll that got an answer, or is sure there is none, said about a device.
type look struct {
	device inventory.Device
	online bool
	issues []model.Issue
}

// tick does what is due by the clock. Devices that went away together become alerts together, whenever
// each of them is polled next, and so make one message.
func (s *Service) tick(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, l := range s.looks {
		if len(l.issues) > 0 || len(s.active[id]) > 0 || len(s.reported[id]) > 0 {
			s.weigh(l, now)
		}
	}
}

func (s *Service) weigh(l look, now time.Time) {
	d := l.device
	l.issues = append(slices.Clone(l.issues), s.reported[d.ID]...)
	for _, i := range l.issues {
		r := s.rule(i.Kind)
		if a := s.openAlert(d.ID, i.Kind); a != nil {
			delete(s.gone, a.ID)
			if a.Kind != "offline" {
				a.Text = i.Text // the figure of now
			}
			if !a.Told && r.On && !s.muted(d, now) { // the mute is over, the trouble is not
				s.tell(a, d, false, now)
				s.changed(a)
			}
			continue
		}
		if r.On && now.Sub(i.Since) >= time.Duration(r.After)*time.Minute {
			s.raise(d, Alert{Kind: i.Kind, Level: i.Level, Text: i.Text, Start: i.Since}, now)
		}
	}
	for _, a := range slices.Clone(s.active[d.ID]) {
		if !s.rule(a.Kind).On {
			s.close(a, now)
			continue
		}
		if slices.ContainsFunc(l.issues, func(i model.Issue) bool { return i.Kind == a.Kind }) {
			continue
		}
		if !l.online && !stateKind(a.Kind) {
			continue // a value nobody can measure now
		}
		since, ok := s.gone[a.ID]
		if !ok {
			s.gone[a.ID] = now
			continue
		}
		if now.Sub(since) < calm {
			continue
		}
		if a.Told && !s.muted(d, now) {
			s.tell(a, d, true, now)
		}
		s.close(a, since)
	}
}

func (s *Service) close(a *Alert, end time.Time) {
	a.End = end
	delete(s.gone, a.ID)
	s.active[a.DeviceID] = slices.DeleteFunc(s.active[a.DeviceID], func(o *Alert) bool { return o == a })
	if len(s.active[a.DeviceID]) == 0 {
		delete(s.active, a.DeviceID)
	}
	s.changed(a)
}

func stateKind(k string) bool {
	return k == "offline" || k == "login" || k == "error" || k == KindBackup || k == KindDrift || k == KindVulnerable || k == KindExposed
}

func (s *Service) forget(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.uptime, id)
	delete(s.expected, id)
	delete(s.looks, id)
	delete(s.reported, id)
	for _, a := range slices.Clone(s.active[id]) {
		s.close(a, now)
	}
}

func (s *Service) rule(kind string) Rule {
	for _, r := range s.rules {
		if r.Kind == kind {
			return r
		}
	}
	return Rule{}
}

func (s *Service) openAlert(device, kind string) *Alert {
	for _, a := range s.active[device] {
		if a.Kind == kind {
			return a
		}
	}
	return nil
}

func (s *Service) muted(d inventory.Device, now time.Time) bool {
	return s.Quiet != nil && s.Quiet(d.Site, now) || slices.ContainsFunc(s.mutes, func(m Mute) bool { return m.covers(d, now) })
}

func (s *Service) raise(d inventory.Device, a Alert, now time.Time) {
	a.ID, a.DeviceID, a.Device, a.Host, a.Site = s.nextID, d.ID, d.Name, d.Host, d.Site
	s.nextID++
	s.alerts = append(s.alerts, &a)
	if a.open() {
		s.active[d.ID] = append(s.active[d.ID], &a)
	}
	if n := len(s.alerts) - keepAlerts; n > 0 { // the oldest go, but not while they last
		s.alerts = slices.DeleteFunc(s.alerts, func(o *Alert) bool {
			drop := n > 0 && !o.open()
			if drop {
				n--
			}
			return drop
		})
	}
	if !s.muted(d, now) {
		s.tell(&a, d, false, now)
	}
	s.changed(&a)
}

func (s *Service) changed(a *Alert) {
	s.dirty = true
	s.mon.Hub().Publish(monitor.Event{Type: "alert", DeviceID: a.DeviceID, Alert: *a})
}
