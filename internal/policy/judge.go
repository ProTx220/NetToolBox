package policy

import (
	"fmt"
	"slices"
	"time"

	"nettoolbox/internal/backups"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/vulns"
)

// facts is what the parts of the app know, asked once for a report.
type facts struct {
	last      func(id string) model.Snapshot
	open      map[string]exposure.Row
	backups   map[string]backups.DeviceState
	updates   map[string]updates.Row
	weak      vulns.Overview
	weakRow   map[string]vulns.Row
	templates map[string][]templated
}

type templated struct {
	name string
	templates.Row
}

func (k *Keeper) facts(rules []Line) *facts {
	f := &facts{last: k.Monitor.Last, open: map[string]exposure.Row{}, backups: map[string]backups.DeviceState{}, updates: map[string]updates.Row{},
		weakRow: map[string]vulns.Row{}, templates: map[string][]templated{}}
	all := func(inventory.Device) bool { return true }
	needs := func(kinds ...string) bool {
		return slices.ContainsFunc(rules, func(l Line) bool { return slices.Contains(kinds, l.Kind) })
	}
	if needs(Service) {
		for _, r := range k.Exposure.Overview(all).Devices {
			f.open[r.ID] = r
		}
	}
	if needs(Backup) {
		for _, r := range k.Backups.Overview().Devices {
			f.backups[r.ID] = r
		}
	}
	if needs(Update, Version) {
		for _, r := range k.Updates.Overview().Devices {
			f.updates[r.ID] = r
		}
	}
	if needs(Weakness) {
		f.weak = k.Vulns.Overview(all)
		for _, r := range f.weak.Devices {
			f.weakRow[r.ID] = r
		}
	}
	if needs(Template) {
		for _, t := range k.Templates.Overview().Templates {
			if !t.Watch {
				continue
			}
			for _, r := range t.Devices {
				f.templates[r.ID] = append(f.templates[r.ID], templated{t.Name, r})
			}
		}
	}
	return f
}

func day(t time.Time) string { return t.Local().Format("2 Jan 2006") }

func (f *facts) judge(r Rule, d inventory.Device, now time.Time) (state, text string) {
	switch r.Kind {
	case Service:
		return f.services(r, d, now)
	case Backup:
		return f.backup(r, d, now)
	case Update:
		return f.update(r, d, now)
	case Version:
		return f.version(r, d)
	case Weakness:
		return f.weakness(r, d, now)
	case Template:
		return f.template(d, now)
	}
	return Unknown, "This version does not know the rule"
}

var reachRank = map[string]int{Off: -1, model.ReachInside: 0, model.ReachOutside: 1, model.ReachSome: 2, model.ReachInternet: 3}

var reachText = map[string]string{model.ReachInside: "from inside the network", model.ReachOutside: "from the network of the provider",
	model.ReachSome: "from some addresses on the internet", model.ReachInternet: "from the whole internet"}

func (f *facts) services(r Rule, d inventory.Device, now time.Time) (string, string) {
	o, ok := f.open[d.ID]
	if !ok || o.At.IsZero() {
		if o.Error != "" {
			return Unknown, "Its services could not be read: " + o.Error
		}
		if o.Reason != "" {
			return Unknown, o.Reason
		}
		return Unknown, "Its services were not read yet"
	}
	if len(o.Looked) == 0 { // read by a version that did not keep what it looked for
		return Unknown, "Its services will be read again soon"
	}
	// By how far they are open: those are told together.
	bad, maybe := map[string][]string{}, map[string][]string{}
	var missing []string
	for _, id := range r.Services {
		if !slices.Contains(o.Looked, id) {
			missing = append(missing, ServiceNames[id])
			continue
		}
		worst, unsure := Off, false
		for _, s := range o.Services {
			if s.ID == id && reachRank[s.Reach] > reachRank[worst] {
				worst, unsure = s.Reach, s.Unsure
			}
		}
		if reachRank[worst] <= reachRank[r.Reach] {
			continue
		}
		if unsure && r.Reach != Off { // that it runs is sure
			maybe[worst] = append(maybe[worst], ServiceNames[id])
		} else {
			bad[worst] = append(bad[worst], ServiceNames[id])
		}
	}
	switch {
	case len(bad) > 0:
		return Broken, upper(reached(bad, r.Reach == Off))
	case len(maybe) > 0:
		return Unknown, "Perhaps " + reached(maybe, false) + ": a firewall rule could not be judged"
	case len(missing) > 0:
		return Unknown, "It does not tell about " + and(missing)
	case now.Sub(o.At) > fresh:
		return Unknown, "Its services were last read on " + day(o.At)
	}
	return Kept, ""
}

// reached: "SSH and SNMP can be reached from the whole internet; FTP can be reached from inside the network".
func reached(by map[string][]string, on bool) string {
	var out []string
	for _, reach := range []string{model.ReachInternet, model.ReachSome, model.ReachOutside, model.ReachInside} {
		names := by[reach]
		if len(names) == 0 {
			continue
		}
		text := and(names)
		if on && len(names) == 1 {
			text += " is on, and"
		} else if on {
			text += " are on, and"
		}
		out = append(out, text+" can be reached "+reachText[reach])
	}
	return joined(out)
}

func joined(l []string) string {
	out := ""
	for i, s := range l {
		if i > 0 {
			out += "; "
		}
		out += s
	}
	return out
}

func (f *facts) backup(r Rule, d inventory.Device, now time.Time) (string, string) {
	if d.Parent != "" { // its settings are kept with those of the controller
		return None, ""
	}
	b, ok := f.backups[d.ID]
	switch {
	case !ok:
		return Unknown, "It cannot be backed up from here"
	case b.LastOK.IsZero():
		return Broken, "There is no backup"
	case now.Sub(b.LastOK) > time.Duration(r.Days)*24*time.Hour:
		return Broken, "The last backup is of " + day(b.LastOK)
	}
	return Kept, ""
}

func (f *facts) update(r Rule, d inventory.Device, now time.Time) (string, string) {
	u, ok := f.updates[d.ID]
	if !ok {
		return Unknown, "Whether there is newer firmware is not known for it"
	}
	if u.State == updates.Checking && !u.Checked.IsZero() { // what was found before counts until then
		if u.State = updates.Current; updates.Older(u.Installed, u.Latest) {
			u.State = updates.Available
		}
	}
	switch u.State {
	case updates.Available:
		if !u.Since.IsZero() && now.Sub(u.Since) <= time.Duration(r.Days)*24*time.Hour {
			return Kept, ""
		}
		text := fmt.Sprintf("Runs %s, though %s is out", u.Installed, u.Latest)
		if !u.Since.IsZero() {
			text += ", known since " + day(u.Since)
		}
		return Broken, text
	case updates.Current:
		if now.Sub(u.Checked) > fresh {
			return Unknown, "New firmware was last looked for on " + day(u.Checked)
		}
		return Kept, ""
	case updates.Elsewhere:
		return Unknown, "Its firmware is looked after somewhere else"
	case updates.Failed:
		return Unknown, "Looking for new firmware failed: " + u.Error
	}
	return Unknown, "New firmware was not looked for yet"
}

func (f *facts) version(r Rule, d inventory.Device) (string, string) {
	have := ""
	if x := f.last(d.ID).Facts; x != nil {
		have = x.Firmware
	}
	if have == "" {
		have = f.updates[d.ID].Installed
	}
	switch {
	case have == "":
		return Unknown, "It has not told its firmware"
	case updates.Older(have, r.Version):
		return Broken, "Runs " + have
	}
	return Kept, ""
}

func (f *facts) weakness(r Rule, d inventory.Device, now time.Time) (string, string) {
	row := f.weakRow[d.ID]
	set := f.weak.Sets[row.Set]
	if set == nil {
		if row.Reason != "" {
			return Unknown, row.Reason
		}
		return Unknown, "Nothing is known about its firmware"
	}
	bad, attacked, first := 0, 0, ""
	for _, h := range set.Hits {
		v := f.weak.Vulns[h.ID]
		if v.Exploited == "" && (v.Score == 0 || v.Score < r.Score) ||
			slices.ContainsFunc(f.weak.Accepted, func(a vulns.Accepted) bool { return a.ID == h.ID && (a.Device == "" || a.Device == d.ID) }) {
			continue
		}
		if bad++; first == "" {
			first = h.ID // the worst comes first
		}
		if v.Exploited != "" {
			attacked++
		}
	}
	if bad > 0 {
		text := fmt.Sprintf("Firmware %s has %s", set.Version, first)
		if bad > 1 {
			text += fmt.Sprintf(" and %d more", bad-1)
		}
		if attacked > 0 {
			text += fmt.Sprintf(", %d used in attacks", attacked)
		}
		return Broken, text
	}
	for _, s := range f.weak.Sources {
		if now.Sub(s.Fetched) > fresh {
			return Unknown, "The list of vulnerabilities is of " + day(s.Fetched)
		}
	}
	return Kept, ""
}

func (f *facts) template(d inventory.Device, now time.Time) (string, string) {
	list := f.templates[d.ID]
	if len(list) == 0 {
		return Unknown, "No watched template is about it"
	}
	var bad, unsure []string
	for _, t := range list {
		switch {
		case t.State == templates.Drift || t.State == templates.Checking && t.Count > 0:
			bad = append(bad, t.name)
		case t.Checked.IsZero():
			unsure = append(unsure, "it was not compared with "+t.name+" yet")
		case t.Error != "":
			unsure = append(unsure, "comparing with "+t.name+" failed: "+t.Error)
		case t.Skipped > 0:
			unsure = append(unsure, "a part of "+t.name+" could not be compared")
		case now.Sub(t.Checked) > fresh:
			unsure = append(unsure, "it was last compared with "+t.name+" on "+day(t.Checked))
		}
	}
	switch {
	case len(bad) > 0:
		return Broken, "Differs from " + and(bad)
	case len(unsure) > 0:
		return Unknown, upper(joined(unsure))
	}
	return Kept, ""
}
