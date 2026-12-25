package updates

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

// Window is a time of the week in which devices may be restarted and updated. The hours are those of the
// computer NetToolBox runs on.
type Window struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Days  []int    `json:"days"` // on which it begins; 0 is Sunday
	From  string   `json:"from"` // "01:00"
	To    string   `json:"to"`   // "05:00"; not after From: on the next day
	Sites []string `json:"sites,omitempty"`
	Quiet bool     `json:"quiet,omitempty"` // alerts of these sites are not passed on while it is open
	// Next is when it opens; the beginning of this one while it is open. Not kept.
	Next time.Time `json:"next,omitzero"`
	Open bool      `json:"open,omitempty"`
}

const (
	// Lead: nothing is begun so shortly before a window ends, as an update takes its time.
	Lead       = 15 * time.Minute
	shortest   = 30 * time.Minute
	maxWindows = 100
)

func clock(s string) (h, m int, err error) {
	t, err := time.Parse("15:04", s)
	return t.Hour(), t.Minute(), err
}

// on gives the window that begins on the day of t. Every time.Date is of its own, for the nights when
// the clocks are changed.
func (w Window) on(t time.Time) (from, to time.Time, ok bool) {
	if !slices.Contains(w.Days, int(t.Weekday())) {
		return from, to, false
	}
	fh, fm, _ := clock(w.From)
	th, tm, _ := clock(w.To)
	day := t.Day()
	from = time.Date(t.Year(), t.Month(), day, fh, fm, 0, 0, t.Location())
	if th*60+tm <= fh*60+fm {
		day++
	}
	return from, time.Date(t.Year(), t.Month(), day, th, tm, 0, 0, t.Location()), true
}

// now gives the window that is open at t, or the next one.
func (w Window) now(t time.Time) (from, to time.Time, ok bool) {
	for d := -1; d <= 8; d++ {
		from, to, ok = w.on(time.Date(t.Year(), t.Month(), t.Day()+d, 12, 0, 0, 0, t.Location()))
		if ok && t.Before(to) {
			return from, to, true
		}
	}
	return from, to, false
}

// windowsFor: those that name the site; those for all when none does. Called with the lock.
func (s *Service) windowsFor(site string) []Window {
	var own, all []Window
	for _, w := range s.st.Windows {
		switch {
		case len(w.Sites) == 0:
			all = append(all, w)
		case slices.Contains(w.Sites, site):
			own = append(own, w)
		}
	}
	if len(own) > 0 {
		return own
	}
	return all
}

// When tells whether something may be begun on a device of this site now, and if not, when next.
// ok is false when no window is for it.
func (s *Service) When(site string, t time.Time) (open bool, next time.Time, ok bool) {
	t = t.Local()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.windowsFor(site) {
		from, to, has := w.now(t)
		if has && !t.Before(to.Add(-Lead)) { // it is as good as over
			from, _, has = w.now(to)
		}
		if !has {
			continue
		}
		if !from.After(t) {
			return true, from, true
		}
		if !ok || from.Before(next) {
			next, ok = from, true
		}
	}
	return false, next, ok
}

// Within: a window of the site is open at t, if only for a moment more.
func (s *Service) Within(site string, t time.Time) bool {
	t = t.Local()
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.windowsFor(site), func(w Window) bool {
		from, _, ok := w.now(t)
		return ok && !from.After(t)
	})
}

// Quiet: a window is open here in which nobody wants to be told of alerts.
func (s *Service) Quiet(site string, t time.Time) bool {
	t = t.Local()
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.windowsFor(site), func(w Window) bool {
		from, _, ok := w.now(t)
		return ok && w.Quiet && !from.After(t)
	})
}

func (s *Service) Windows() []Window {
	now := s.now().Local()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Window{}
	for _, w := range s.st.Windows {
		w.Days, w.Sites = slices.Clone(w.Days), slices.Clone(w.Sites)
		if from, _, ok := w.now(now); ok {
			w.Next, w.Open = from, !from.After(now)
		}
		out = append(out, w)
	}
	return out
}

// SaveWindow adds a window, or changes the one with its id.
func (s *Service) SaveWindow(w Window) (Window, error) {
	w.Name, w.Next, w.Open = strings.TrimSpace(w.Name), time.Time{}, false
	slices.Sort(w.Days)
	w.Days = slices.Compact(w.Days)
	slices.Sort(w.Sites)
	w.Sites = slices.Compact(slices.DeleteFunc(w.Sites, func(x string) bool { return x == "" }))
	fh, fm, err1 := clock(w.From)
	th, tm, err2 := clock(w.To)
	long := time.Duration((th*60+tm-fh*60-fm+24*60)%(24*60)) * time.Minute
	switch {
	case w.Name == "":
		return w, errors.New("give the window a name")
	case len([]rune(w.Name)) > 60:
		return w, errors.New("the name is too long")
	case len(w.Days) == 0:
		return w, errors.New("choose the days on which the window begins")
	case w.Days[0] < 0 || w.Days[len(w.Days)-1] > 6:
		return w, errors.New("there is no such day")
	case err1 != nil || err2 != nil:
		return w, errors.New("say from what hour to what hour the window is open")
	case w.From != w.To && long < shortest: // the same hour: a whole day
		return w, errors.New("a window has to be open for half an hour at least")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.Clone(s.st.Windows)
	if w.ID == "" {
		if len(list) >= maxWindows {
			return w, errors.New("there are too many windows")
		}
		b := make([]byte, 6)
		rand.Read(b)
		w.ID = hex.EncodeToString(b)
		list = append(list, w)
	} else if i := slices.IndexFunc(list, func(x Window) bool { return x.ID == w.ID }); i >= 0 {
		list[i] = w
	} else {
		return w, ErrNotFound
	}
	slices.SortStableFunc(list, func(a, b Window) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return w, s.keep(func(st *state) { st.Windows = list })
}

func (s *Service) RemoveWindow(id string) (name string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.st.Windows, func(x Window) bool { return x.ID == id })
	if i < 0 {
		return "", ErrNotFound
	}
	name = s.st.Windows[i].Name
	list := slices.Delete(slices.Clone(s.st.Windows), i, i+1)
	return name, s.keep(func(st *state) { st.Windows = list })
}
