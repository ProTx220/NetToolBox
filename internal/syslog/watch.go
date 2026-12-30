package syslog

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/inventory"
)

// Watch raises an alert when a message has its text.
type Watch struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Text   string            `json:"text,omitempty"`   // anywhere in the program or the message; upper and lower case alike. One on each line: any of them
	Except string            `json:"except,omitempty"` // not when it has one of these, also one on each line
	Level  string            `json:"level,omitempty"`  // at least: warning or error; "": any
	Sites  []string          `json:"sites,omitempty"`  // these and the groups; none of both: all
	Groups []inventory.Group `json:"groups,omitempty"`
	Tags   []string          `json:"tags,omitempty"`   // only devices with one of these
	Count  int               `json:"count,omitempty"`  // only after so many messages of a device; 0 and 1: at once
	Within int               `json:"within,omitempty"` // minutes these have to come in
	Quiet  int               `json:"quiet"`            // minutes without another alert for the same device
	Off    bool              `json:"off,omitempty"`
}

const (
	maxWatches = 100
	maxCount   = 1000
	maxTexts   = 20
	aWeek      = 7 * 24 * 60 // minutes
)

// rule is a watch made ready to be compared with every message.
type rule struct {
	Watch
	any, none []string
}

func rules(list []Watch) []rule {
	out := make([]rule, 0, len(list))
	for _, w := range list {
		out = append(out, rule{w, texts(w.Text), texts(w.Except)})
	}
	return out
}

func texts(s string) []string {
	var out []string
	for l := range strings.SplitSeq(strings.ToLower(s), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// haystack is what the texts are looked for in.
func haystack(app, text string) string { return strings.ToLower(app + " " + text) }

func (w rule) matches(level int, hay string, d inventory.Device) bool {
	in := func(t string) bool { return strings.Contains(hay, t) }
	switch {
	case w.Off, w.Level == "error" && level > 3, w.Level == "warning" && level > 4:
		return false
	case len(w.Sites)+len(w.Groups) > 0 && !d.At(w.Sites, w.Groups):
		return false
	case len(w.Tags) > 0 && !slices.ContainsFunc(w.Tags, func(t string) bool {
		return slices.ContainsFunc(d.Tags, func(o string) bool { return strings.EqualFold(o, t) })
	}):
		return false
	}
	return (len(w.any) == 0 || slices.ContainsFunc(w.any, in)) && !slices.ContainsFunc(w.none, in)
}

// strikes is what a watch remembers of one device.
type strikes struct {
	hits  []time.Time // only when it waits for several
	fired time.Time
}

// hit counts a message that matches; true: this is an alert. Messages in the pause count for the time after it.
func (k *strikes) hit(w Watch, now time.Time) bool {
	if w.Count > 1 {
		from := now.Add(-time.Duration(w.Within) * time.Minute)
		k.hits = slices.DeleteFunc(k.hits, func(t time.Time) bool { return !t.After(from) })
		if k.hits = append(k.hits, now); len(k.hits) > w.Count {
			k.hits = k.hits[len(k.hits)-w.Count:]
		}
		if len(k.hits) < w.Count {
			return false
		}
	}
	if !k.fired.IsZero() && now.Sub(k.fired) < time.Duration(w.Quiet)*time.Minute {
		return false
	}
	k.fired, k.hits = now, nil
	return true
}

func (w Watch) says(text string) string {
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	if w.Count > 1 {
		return fmt.Sprintf("%s, %d times in %d min: %s", w.Name, w.Count, w.Within, text)
	}
	return w.Name + ": " + text
}

var ErrNotFound = errors.New("no such alert text")

func (s *Service) Watches() []Watch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Watch{}, s.watches...)
}

// tidyWatch brings one into order and says what is wrong with it.
func tidyWatch(w Watch) (Watch, error) {
	lines := func(s string) string {
		var out []string
		for l := range strings.SplitSeq(s, "\n") {
			if l = strings.TrimSpace(l); l != "" && !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}
	w.Name, w.Text, w.Except = strings.TrimSpace(w.Name), lines(w.Text), lines(w.Except)
	if w.Count <= 1 {
		w.Count, w.Within = 0, 0
	}
	for _, s := range []string{w.Text, w.Except} {
		list := strings.Split(s, "\n")
		if len(list) > maxTexts {
			return w, fmt.Errorf("give at most %d texts", maxTexts)
		}
		if slices.ContainsFunc(list, func(l string) bool { return utf8.RuneCountInString(l) > 200 }) {
			return w, errors.New("the text is too long")
		}
	}
	switch {
	case !slices.Contains([]string{"", "warning", "error"}, w.Level):
		return w, errors.New("no such level")
	case w.Text == "" && w.Level == "":
		return w, errors.New("say which text or which level: this would be an alert for every message")
	case w.Count < 0 || w.Count > maxCount:
		return w, fmt.Errorf("it can wait for up to %d messages", maxCount)
	case w.Count > 1 && (w.Within < 1 || w.Within > 24*60):
		return w, errors.New("the messages have to come within 1 minute to a day")
	case w.Quiet < 1 || w.Quiet > aWeek:
		return w, errors.New("the pause has to be between 1 minute and a week")
	}
	return w, nil
}

// SaveWatch adds one, or changes the one with its id.
func (s *Service) SaveWatch(w Watch) (Watch, error) {
	w, err := tidyWatch(w)
	if err != nil {
		return w, err
	}
	if w.Name == "" || utf8.RuneCountInString(w.Name) > 60 {
		return w, errors.New("give it a name of up to 60 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.watches)
	if w.ID == "" {
		if len(next) >= maxWatches {
			return w, fmt.Errorf("there are %d already", maxWatches)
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
	if err := s.save(s.set, next); err != nil {
		return w, err
	}
	delete(s.strikes, w.ID) // it is another one now
	return w, nil
}

func (s *Service) DeleteWatch(id string) (Watch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.watches, func(x Watch) bool { return x.ID == id })
	if i < 0 {
		return Watch{}, ErrNotFound
	}
	w := s.watches[i]
	if err := s.save(s.set, slices.Delete(slices.Clone(s.watches), i, i+1)); err != nil {
		return w, err
	}
	delete(s.strikes, id)
	return w, nil
}

// heed gives the alerts a message raises. Called with the lock.
func (s *Service) heed(d inventory.Device, m message, now time.Time) []string {
	if len(s.rules) == 0 {
		return nil
	}
	var out []string
	hay := haystack(m.app, m.text)
	for _, w := range s.rules {
		if !w.matches(m.level, hay, d) {
			continue
		}
		of := s.strikes[w.ID]
		if of == nil {
			of = map[string]*strikes{}
			s.strikes[w.ID] = of
		}
		k := of[d.ID]
		if k == nil {
			k = &strikes{}
			of[d.ID] = k
		}
		if k.hit(w.Watch, now) {
			out = append(out, w.says(m.text))
		}
	}
	return out
}

// Trial is what a watch would have done with the messages that are kept.
type Trial struct {
	Days    int       `json:"days"`    // looked at
	Matches int       `json:"matches"` // messages
	Alerts  int       `json:"alerts"`
	Entries []Entry   `json:"entries"`        // the last ones that match
	Since   time.Time `json:"since,omitzero"` // there was too much to look at: only from here on
}

const (
	tryDays  = 7
	tryMost  = 20000
	tryShown = 5
)

// Try compares a watch, saved or not, with the messages of the last days.
func (s *Service) Try(w Watch) (Trial, error) {
	w, err := tidyWatch(w)
	if err != nil {
		return Trial{}, err
	}
	w.Off = false
	r := rules([]Watch{w})[0]
	s.mu.Lock()
	devices := s.devices // replaced as a whole, never changed
	s.mu.Unlock()
	p, err := s.log.search(Query{Since: s.now().AddDate(0, 0, -tryDays), Limit: tryMost, match: func(l row) bool {
		d, ok := devices[l.device]
		return ok && r.matches(l.level, haystack(l.app, l.text), d)
	}})
	if err != nil {
		return Trial{}, err
	}
	out := Trial{Days: tryDays, Matches: len(p.Entries), Entries: slices.Clone(p.Entries[:min(tryShown, len(p.Entries))])}
	if p.Next != "" {
		out.Since = p.Reached
		if out.Since.IsZero() {
			out.Since = p.Entries[len(p.Entries)-1].Time
		}
	}
	of := map[string]*strikes{}
	for _, e := range slices.Backward(p.Entries) { // the oldest first
		if of[e.Device] == nil {
			of[e.Device] = &strikes{}
		}
		if of[e.Device].hit(w, e.Time) {
			out.Alerts++
		}
	}
	return out, nil
}
