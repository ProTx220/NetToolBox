package reports

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/policy"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/vulns"
)

const maxOutages = 200 // listed; all of them are counted

// Query is what a report is about. The days are those of the clock of this computer.
type Query struct {
	From, To time.Time // midnights; To is the day after the last
	Sites    []string  // empty: all; "" means the devices without a site
	Sees     func(site string) bool
}

// Line is the figures of a device, a site, a day or everything.
type Line struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Site    string `json:"site,omitempty"`
	Devices int    `json:"devices,omitempty"`
	Gone    bool   `json:"gone,omitempty"` // it was removed since
	// Availability is in %, without planned absences; nil: it was not watched.
	Availability *float64 `json:"availability,omitempty"`
	Up           int64    `json:"up"` // seconds
	Down         int64    `json:"down"`
	Planned      int64    `json:"planned,omitempty"`
	Outages      int      `json:"outages"` // without planned ones
	Longest      int64    `json:"longest,omitempty"`
	Restarts     int      `json:"restarts"`
	Rx           *uint64  `json:"rx,omitempty"` // nil: it does not tell
	Tx           *uint64  `json:"tx,omitempty"`
}

func (l *Line) add(t tally) { // still in ms
	l.Up, l.Down, l.Planned, l.Restarts = l.Up+t.Up, l.Down+t.Down, l.Planned+t.Planned, l.Restarts+t.Restarts
	if t.Counted {
		if l.Rx == nil {
			l.Rx, l.Tx = new(uint64), new(uint64)
		}
		*l.Rx += t.Rx
		*l.Tx += t.Tx
	}
}

func (l *Line) finish() {
	if all := l.Up + l.Down; all > 0 {
		// Cut, not rounded: 100 % is only what never failed.
		l.Availability = model.F(math.Floor(float64(l.Up)/float64(all)*1e5) / 1e3)
	}
	sec := func(ms int64) int64 { return (ms + 500) / 1000 }
	l.Up, l.Down, l.Planned = sec(l.Up), sec(l.Down), sec(l.Planned)
}

// Count is the alerts of one kind.
type Count struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Count   int    `json:"count"`
	Devices int    `json:"devices"`
}

// Work is a device with something to be done, as of now.
type Work struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Site string   `json:"site,omitempty"`
	What []string `json:"what"`
}

type Report struct {
	From    string    `json:"from"` // the first day
	To      string    `json:"to"`   // the last one
	Made    time.Time `json:"made"`
	Sites   []string  `json:"sites"`
	Total   Line      `json:"total"`
	Watched float64   `json:"watched"`         // % of the time so far
	Since   string    `json:"since,omitempty"` // the first day with figures
	BySite  []Line    `json:"bySite"`
	Devices []Line    `json:"devices"` // the worst first
	Days    []Line    `json:"days"`
	Outages []Outage  `json:"outages"` // the longest first
	More    int       `json:"more,omitempty"`
	Alerts  []Count   `json:"alerts"`
	// AlertsFrom: the journal does not reach back to the beginning.
	AlertsFrom time.Time `json:"alertsFrom,omitzero"`
	Firmware   []Change  `json:"firmware"`
	Work       []Work    `json:"work"`
	// Policy: how the devices keep the rules, as of now; nil without rules.
	Policy *policy.Report `json:"policy,omitempty"`
}

// Days parses the first and the last day of a query.
func Days(from, to string) (a, b time.Time, err error) {
	a, err = time.ParseInLocation(dayForm, from, time.Local)
	if err == nil {
		b, err = time.ParseInLocation(dayForm, to, time.Local)
	}
	if err != nil {
		return a, b, errors.New("a day is written like 2026-12-24")
	}
	if b.Before(a) {
		return a, b, errors.New("the last day is before the first")
	}
	if b.Sub(a) > (keepDays+2)*24*time.Hour {
		return a, b, fmt.Errorf("the history goes back %d days", keepDays)
	}
	return a, b.AddDate(0, 0, 1), nil
}

func (s *Service) Make(q Query) (*Report, error) {
	now := s.now()
	hist, err := s.history(q.From, q.To)
	if err != nil {
		return nil, err
	}
	devices := map[string]inventory.Device{}
	for _, d := range s.Store.List() {
		devices[d.ID] = d
	}
	// A device belongs to the site it is in now; one that was removed, to its last.
	wants := func(site string) bool {
		return (len(q.Sites) == 0 || slices.Contains(q.Sites, site)) && (q.Sees == nil || q.Sees(site))
	}
	r := &Report{From: q.From.Format(dayForm), To: q.To.AddDate(0, 0, -1).Format(dayForm), Made: now.UTC(), Sites: append([]string{}, q.Sites...),
		BySite: []Line{}, Devices: []Line{}, Days: []Line{}, Outages: []Outage{}, Alerts: []Count{}, Firmware: []Change{}, Work: []Work{}}

	if s.Policy != nil {
		if p := s.Policy.Make(policy.Query{Sites: q.Sites, Sees: q.Sees}); len(p.Rules) > 0 {
			r.Policy = p
		}
	}
	lines := map[string]*Line{}
	for id, d := range devices {
		if wants(d.Site) {
			lines[id] = &Line{ID: id, Name: d.Name, Site: d.Site}
		}
	}
	type once struct{ name, site string }
	gone := map[string]once{}
	names := []string{}
	for at := q.From; at.Before(q.To) && !at.After(now); at = at.AddDate(0, 0, 1) {
		names = append(names, at.Format(dayForm))
	}
	for _, n := range names {
		for id, t := range hist[n] {
			if _, here := devices[id]; !here {
				gone[id] = once{t.Name, t.Site} // the latest wins
			}
		}
	}
	for id, g := range gone {
		if wants(g.site) {
			lines[id] = &Line{ID: id, Name: g.name, Site: g.site, Gone: true}
		}
	}

	var watched, could int64
	for i, n := range names {
		d := Line{Name: n}
		for id, t := range hist[n] {
			l := lines[id]
			if l == nil {
				continue
			}
			if r.Since == "" {
				r.Since = n
			}
			l.add(t)
			d.add(t)
			d.Devices++
			watched += t.Up + t.Down + t.Planned
		}
		// How long each device could have been watched on this day.
		from := q.From.AddDate(0, 0, i)
		to := from.AddDate(0, 0, 1)
		if now.Before(to) {
			to = now
		}
		for id, l := range lines {
			begin := from
			if x, here := devices[id]; here && x.CreatedAt.After(begin) {
				begin = x.CreatedAt
			}
			if !l.Gone && begin.Before(to) {
				could += to.Sub(begin).Milliseconds()
			} else if t, ok := hist[n][id]; l.Gone && ok {
				could += t.Up + t.Down + t.Planned
			}
		}
		r.Days = append(r.Days, d)
	}
	if could > 0 {
		r.Watched = math.Min(100, math.Floor(float64(watched)/float64(could)*1000)/10)
	}

	s.mu.Lock()
	for _, o := range s.ev.Outages {
		end := o.End
		if end.IsZero() {
			end = now
		}
		l := lines[o.Device]
		if l == nil || !o.Start.Before(q.To) || !end.After(q.From) {
			continue
		}
		x := *o
		x.Name, x.Site = l.Name, l.Site
		r.Outages = append(r.Outages, x)
		if o.Planned {
			continue
		}
		l.Outages++
		l.Longest = max(l.Longest, int64(end.Sub(o.Start).Seconds()))
		// A day has the outages that began on it.
		if n := slices.Index(names, o.Start.Local().Format(dayForm)); n >= 0 {
			r.Days[n].Outages++
		}
	}
	for _, c := range s.ev.Changes {
		if l := lines[c.Device]; l != nil && !c.Time.Before(q.From) && c.Time.Before(q.To) {
			c.Name, c.Site = l.Name, l.Site
			r.Firmware = append(r.Firmware, c)
		}
	}
	s.mu.Unlock()
	slices.Reverse(r.Firmware)
	length := func(o Outage) time.Duration {
		if o.End.IsZero() {
			return now.Sub(o.Start)
		}
		return o.End.Sub(o.Start)
	}
	slices.SortStableFunc(r.Outages, func(a, b Outage) int { return cmp.Compare(length(b), length(a)) })
	if n := len(r.Outages); n > maxOutages {
		r.Outages, r.More = r.Outages[:maxOutages], n-maxOutages
	}

	sites := map[string]*Line{}
	for _, l := range lines {
		for _, sum := range []*Line{&r.Total, siteLine(sites, l.Site)} {
			sum.Devices++
			sum.Up, sum.Down, sum.Planned = sum.Up+l.Up, sum.Down+l.Down, sum.Planned+l.Planned
			sum.Outages, sum.Restarts, sum.Longest = sum.Outages+l.Outages, sum.Restarts+l.Restarts, max(sum.Longest, l.Longest)
			// The traffic of devices is not summed up: what one sends goes through the next one.
		}
		l.finish()
		r.Devices = append(r.Devices, *l)
	}
	r.Total.finish()
	for i := range r.Days {
		r.Days[i].finish()
		r.Days[i].Rx, r.Days[i].Tx = nil, nil
	}
	for _, l := range sites {
		l.finish()
		r.BySite = append(r.BySite, *l)
	}
	byName := func(a, b Line) int { return alerts.Natural(a.Name, b.Name) }
	slices.SortFunc(r.BySite, byName)
	slices.SortFunc(r.Devices, func(a, b Line) int {
		if (a.Availability == nil) != (b.Availability == nil) {
			if a.Availability == nil {
				return 1
			}
			return -1
		}
		if a.Availability != nil {
			if c := cmp.Compare(*a.Availability, *b.Availability); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(b.Down, a.Down), cmp.Compare(b.Outages, a.Outages), byName(a, b), cmp.Compare(a.ID, b.ID))
	})

	s.countAlerts(r, q, lines)
	s.work(r, devices, lines, now)
	return r, nil
}

func siteLine(m map[string]*Line, site string) *Line {
	if m[site] == nil {
		m[site] = &Line{Name: site}
	}
	return m[site]
}

func (s *Service) countAlerts(r *Report, q Query, lines map[string]*Line) {
	if s.Alerts == nil {
		return
	}
	list, from := s.Alerts.Journal()
	if from.After(q.From) {
		r.AlertsFrom = from
	}
	type both struct {
		n       int
		devices map[string]bool
	}
	kinds := map[string]*both{}
	for _, a := range list {
		if lines[a.DeviceID] == nil || a.Start.Before(q.From) || !a.Start.Before(q.To) {
			continue
		}
		k := kinds[a.Kind]
		if k == nil {
			k = &both{devices: map[string]bool{}}
			kinds[a.Kind] = k
		}
		k.n++
		k.devices[a.DeviceID] = true
	}
	for kind, k := range kinds {
		r.Alerts = append(r.Alerts, Count{kind, alerts.KindName(kind), k.n, len(k.devices)})
	}
	slices.SortFunc(r.Alerts, func(a, b Count) int { return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Kind, b.Kind)) })
}

func number(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// work gathers what there is to do, as it stands now.
func (s *Service) work(r *Report, devices map[string]inventory.Device, lines map[string]*Line, now time.Time) {
	what := map[string][]string{}
	say := func(id, text string) {
		if l := lines[id]; l != nil && !l.Gone {
			what[id] = append(what[id], text)
		}
	}
	for id := range devices {
		if s.Monitor == nil {
			break
		}
		for _, i := range s.Monitor.Last(id).Issues {
			text := i.Text
			if i.Kind == "offline" {
				text += " since " + i.Since.Local().Format("2 Jan 15:04")
			}
			say(id, text)
		}
	}
	if s.Vulns != nil {
		limit := 9.0
		if s.Alerts != nil {
			limit = s.Alerts.Limit(alerts.KindVulnerable)
		}
		o := s.Vulns.Overview(func(inventory.Device) bool { return true })
		aside := func(id, device string) bool {
			return slices.ContainsFunc(o.Accepted, func(a vulns.Accepted) bool { return a.ID == id && (a.Device == "" || a.Device == device) })
		}
		for _, d := range o.Devices {
			set := o.Sets[d.Set]
			if set == nil {
				continue
			}
			serious, used := 0, 0
			for _, h := range set.Hits {
				v := o.Vulns[h.ID]
				if aside(h.ID, d.ID) || v.Exploited == "" && (v.Score == 0 || v.Score < limit) {
					continue
				}
				serious++
				if v.Exploited != "" {
					used++
				}
			}
			if serious > 0 {
				text := number(serious, "serious vulnerability", "serious vulnerabilities")
				if used > 0 {
					text += fmt.Sprintf(", %d used in attacks", used)
				}
				say(d.ID, text)
			}
		}
	}
	if s.Exposure != nil {
		for _, d := range s.Exposure.Overview(func(inventory.Device) bool { return true }).Devices {
			for _, x := range [][2]string{{exposure.Danger, "Open to the internet: "}, {exposure.Warning, "Open services to look at: "}} {
				var names []string
				for _, f := range d.Services {
					if f.Level == x[0] && f.Aside == nil {
						names = append(names, f.Name)
					}
				}
				if len(names) > 0 {
					say(d.ID, x[1]+strings.Join(names, ", "))
				}
			}
		}
	}
	if s.Updates != nil {
		for _, u := range s.Updates.Overview().Devices {
			if u.State == updates.Available {
				say(u.ID, "Firmware "+u.Installed+", "+u.Latest+" is out")
			}
		}
	}
	if s.Backups != nil {
		for _, b := range s.Backups.Overview().Devices {
			switch {
			case b.LastOK.IsZero() && b.Next.IsZero():
				say(b.ID, "No backup, and none is planned")
			case b.LastOK.IsZero():
				say(b.ID, "No backup yet")
			case b.Status == "failed" || b.Status == "waiting":
				say(b.ID, "Backup missed, the last one is of "+b.LastOK.Local().Format("2 Jan"))
			}
		}
	}
	if s.Templates != nil {
		for _, t := range s.Templates.Overview().Templates {
			for _, d := range t.Devices {
				if d.State == templates.Drift {
					say(d.ID, "Differs from the template "+t.Name)
				}
			}
		}
	}
	for id, list := range what {
		r.Work = append(r.Work, Work{ID: id, Name: lines[id].Name, Site: lines[id].Site, What: list})
	}
	slices.SortFunc(r.Work, func(a, b Work) int {
		return cmp.Or(cmp.Compare(len(b.What), len(a.What)), alerts.Natural(a.Site, b.Site), alerts.Natural(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}
