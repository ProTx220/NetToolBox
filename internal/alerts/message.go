package alerts

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// line is one alert in a message: begun, over, or both when the channel was away in between.
type line struct {
	Alert
	begun, over bool
}

type message struct {
	subject string // one short sentence, for subjects and titles
	body    string // the same with all there is to say; may be the subject itself
	lines   []line
	test    bool
	file    *File
}

var kindText = map[string]struct{ now, many, over string }{
	"offline":      {"not answering", "Not answering", "answers again"},
	"login":        {"login refused", "Login refused", "login works again"},
	"error":        {"answers with an error", "Answer with an error", "works again"},
	"signal":       {"", "Weak signal", "signal is good again"},
	"cpu":          {"", "CPU busy", "CPU load is normal again"},
	"load":         {"", "High load", "load is normal again"},
	"memory":       {"", "Memory nearly full", "memory is fine again"},
	kindRestart:    {"restarted", "Restarted", ""},
	KindBackup:     {"", "Backup missed", "backup made again"},
	KindChange:     {"", "Configuration changed", ""},
	KindDrift:      {"", "Settings differ from the template", "settings match the template again"},
	KindJob:        {"", "Bulk job failed", ""},
	KindLog:        {"", "Found in the log", ""},
	KindFound:      {"", "Found on the network", ""},
	KindPort:       {"", "Port to another device down", "the port is up again"},
	KindVulnerable: {"", "Serious vulnerabilities", "no serious vulnerabilities any more"},
	KindExposed:    {"", "Open to the internet", "not open to the internet any more"},
}

const maxNames = 30

// KindName is what a kind of alert is called, many of them at once.
func KindName(kind string) string { return cmp.Or(kindText[kind].many, kind) }

// Natural compares names the way people count: Shop2 before Shop10.
func Natural(a, b string) int { return natural(a, b) }

func compose(lines []line, now time.Time) message {
	m := message{lines: lines}
	if len(lines) == 1 {
		m.subject = lines[0].Device + ": " + phrase(lines[0], now)
		m.body = where(lines[0]) + ": " + phrase(lines[0], now)
		return m
	}
	// Many at once is one event (a site lost its power): one line for each kind.
	type group struct {
		title string
		lines []line
	}
	var groups []*group
	add := func(title string, l line) {
		for _, g := range groups {
			if g.title == title {
				g.lines = append(g.lines, l)
				return
			}
		}
		groups = append(groups, &group{title, []line{l}})
	}
	begun, over := 0, 0
	for _, l := range lines {
		k := kindText[l.Kind]
		switch {
		case l.begun && l.over:
			add(k.many+", over by now", l)
			over++
		case l.over:
			add(sentence(k.over), l)
			over++
		default:
			add(k.many, l)
			begun++
		}
	}
	var b strings.Builder
	for i, g := range groups {
		slices.SortStableFunc(g.lines, func(x, y line) int {
			return cmp.Or(natural(x.Site, y.Site), natural(x.Device, y.Device))
		})
		site := g.lines[0].Site
		if g.lines[len(g.lines)-1].Site != site {
			site = ""
		}
		names := []string{}
		for _, l := range g.lines[:min(len(g.lines), maxNames)] {
			if site != "" { // said once for all
				names = append(names, l.Device)
			} else {
				names = append(names, where(l))
			}
		}
		if site != "" {
			g.title += " in " + site
		}
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s (%d): %s", g.title, len(g.lines), strings.Join(names, ", "))
		if n := len(g.lines) - len(names); n > 0 {
			fmt.Fprintf(&b, " and %d more", n)
		}
	}
	m.body = b.String()
	switch {
	case len(groups) == 1:
		m.subject = fmt.Sprintf("%s: %d devices", groups[0].title, len(lines))
	case begun == 0:
		m.subject = fmt.Sprintf("%d alerts are over", over)
	case over == 0:
		m.subject = fmt.Sprintf("%d new alerts", begun)
	default:
		m.subject = fmt.Sprintf("%d new alerts, %d over", begun, over)
	}
	return m
}

// popup is the message as a notification of the system: a title, a text and the page that says more.
func popup(m message) (title, text, path string) {
	switch {
	case m.test:
		return "NetToolBox", m.body, pageAll
	case len(m.lines) == 1:
		l := m.lines[0]
		return where(l), sentence(strings.TrimPrefix(m.body, where(l)+": ")), page(l.Alert)
	}
	return sentence(m.subject), m.body, pageAll
}

const pageAll = "/alerts"

// page is where the UI says more about an alert, as its journal does it.
func page(a Alert) string {
	switch {
	case a.Kind == KindFound:
		return "/found"
	case a.DeviceID == "":
		return pageAll
	case a.Kind == KindVulnerable:
		return "/updates/vulnerabilities/" + a.DeviceID
	case a.Kind == KindExposed:
		return "/updates/services/" + a.DeviceID
	case a.Kind == KindLog:
		return "/logs/messages/" + a.DeviceID
	}
	return "/devices/" + a.DeviceID
}

func where(l line) string {
	if l.Site != "" {
		return l.Device + " (" + l.Site + ")"
	}
	return l.Device
}

func phrase(l line, now time.Time) string {
	k := kindText[l.Kind]
	what := k.now
	if what == "" { // a measured value says how much
		what = strings.ToLower(l.Text[:1]) + l.Text[1:]
		if strings.HasPrefix(l.Text, "CPU") {
			what = l.Text
		}
	}
	switch {
	case l.Kind == kindRestart:
		return what + " at " + clock(l.Start, now)
	case l.Kind == KindLog:
		return l.Text + " (at " + clock(l.Start, now) + ")" // the name somebody gave it, and the message
	case l.Kind == KindJob:
		return what + " at " + clock(l.Start, now)
	case l.Kind == KindChange, l.Kind == KindFound, (l.Kind == KindVulnerable || l.Kind == KindExposed) && !l.over:
		return what + ", noticed at " + clock(l.Start, now)
	case l.begun && l.over:
		return fmt.Sprintf("%s from %s to %s, over by now", what, clock(l.Start, now), clock(l.End, now))
	case l.over:
		return k.over + " after " + lasted(l.End.Sub(l.Start))
	}
	return what + " since " + clock(l.Start, now)
}

func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("2 Jan 15:04")
}

func lasted(d time.Duration) string {
	min := int(d.Round(time.Minute).Minutes())
	switch {
	case min < 1:
		return "less than a minute"
	case min < 60:
		return fmt.Sprintf("%d min", min)
	case min < 48*60:
		return fmt.Sprintf("%d h %d min", min/60, min%60)
	}
	return fmt.Sprintf("%d days", min/1440)
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// clip shortens a text to at most n bytes without cutting a letter in half.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := 0
	for i := range s {
		if i > n-3 {
			break
		}
		cut = i
	}
	return s[:cut] + "…"
}

// natural compares names the way people count: Shop2 before Shop10.
func natural(a, b string) int {
	digits := func(s string) (n, rest string) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return strings.TrimLeft(s[:i], "0"), s[i:]
	}
	x, y := strings.ToLower(a), strings.ToLower(b)
	for x != "" && y != "" {
		if x[0] >= '0' && x[0] <= '9' && y[0] >= '0' && y[0] <= '9' {
			n, xr := digits(x)
			m, yr := digits(y)
			if c := cmp.Or(cmp.Compare(len(n), len(m)), cmp.Compare(n, m)); c != 0 {
				return c
			}
			x, y = xr, yr
			continue
		}
		if x[0] != y[0] {
			return cmp.Compare(x[0], y[0])
		}
		x, y = x[1:], y[1:]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(a, b))
}
