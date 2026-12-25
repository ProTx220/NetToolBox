package reports

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/backups"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/policy"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/vulns"
)

// Deps are the parts of the app a report tells of. Only Store and Monitor have to be there.
type Deps struct {
	Store   *inventory.Store
	Monitor interface {
		Last(id string) model.Snapshot
		Hub() *monitor.Hub
	}
	// Planned: a maintenance window of the site is open then.
	Planned func(site string, t time.Time) bool
	Alerts  Alerts
	Vulns   interface {
		Overview(func(inventory.Device) bool) vulns.Overview
	}
	Exposure interface {
		Overview(func(inventory.Device) bool) exposure.Overview
	}
	Updates   interface{ Overview() updates.Overview }
	Backups   interface{ Overview() backups.Overview }
	Templates interface{ Overview() templates.Overview }
	Policy    interface {
		Make(policy.Query) *policy.Report
	}
}

type Alerts interface {
	Journal() ([]alerts.Alert, time.Time)
	Limit(kind string) float64
	Channels() []alerts.ChannelView
	SendFile(ctx context.Context, channel string, f alerts.File) error
}

var ErrNotFound = errors.New("no such plan")

// Plan sends a report through a channel after the end of every day, week or month.
type Plan struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Every   string   `json:"every"` // day, week, month
	Hour    int      `json:"hour"`  // on the day after
	Sites   []string `json:"sites,omitempty"`
	Channel string   `json:"channel"`
	Off     bool     `json:"off,omitempty"`

	Done  string    `json:"done,omitempty"` // the first day of the period that was sent last
	Sent  time.Time `json:"sent,omitzero"`
	Error string    `json:"error,omitempty"` // of the last try
	Retry time.Time `json:"retry,omitzero"`
	Tries int       `json:"tries,omitempty"`
}

// Sending is a plan as the page shows it.
type Sending struct {
	Plan
	Next time.Time `json:"next,omitzero"`
}

type Service struct {
	Deps
	dir  string // <data>/reports
	conf string
	now  func() time.Time

	mu      sync.Mutex
	days    map[string]*day // those being written on
	tracks  map[string]*track
	ev      events
	evDirty bool
	news    bool // something in it is worth writing at once
	tidied  string
	plans   []*Plan
	busy    map[string]bool
	wg      sync.WaitGroup
	wake    chan struct{}
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, dir: filepath.Join(dataDir, "reports"), conf: filepath.Join(dataDir, "reports.json"), now: time.Now,
		days: map[string]*day{}, tracks: map[string]*track{}, busy: map[string]bool{}, wake: make(chan struct{}, 1)}
	if err := os.MkdirAll(filepath.Join(s.dir, "days"), 0o700); err != nil {
		return nil, err
	}
	if err := readFile(filepath.Join(s.dir, "events.json"), &s.ev); err != nil {
		return nil, err
	}
	if s.ev.Firmware == nil {
		s.ev.Firmware = map[string]string{}
	}
	return s, readFile(s.conf, &s.plans)
}

// period gives the last whole period of a plan, and when it is to be sent.
func (p *Plan) period(now time.Time) (from, to, at time.Time) {
	hour := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), p.Hour, 0, 0, 0, time.Local)
	}
	to = p.start(now)
	return p.start(to.AddDate(0, 0, -1)), to, hour(to)
}

// start is the beginning of the period t is in.
func (p *Plan) start(t time.Time) time.Time {
	t = midnight(t)
	switch p.Every {
	case "month":
		return t.AddDate(0, 0, 1-t.Day())
	case "week": // from Monday
		return t.AddDate(0, 0, -(int(t.Weekday())+6)%7)
	}
	return t
}

func (p *Plan) after(t time.Time) time.Time { // the period after the one that begins at t
	switch p.Every {
	case "month":
		return t.AddDate(0, 1, 0)
	case "week":
		return t.AddDate(0, 0, 7)
	}
	return t.AddDate(0, 0, 1)
}

func (p *Plan) due(now time.Time) bool {
	from, _, at := p.period(now)
	return !p.Off && !now.Before(at) && p.Done != from.Format(dayForm) && !now.Before(p.Retry)
}

func (p *Plan) next(now time.Time) time.Time {
	from, to, at := p.period(now)
	switch {
	case p.Off:
		return time.Time{}
	case p.Done != from.Format(dayForm):
		if p.Retry.After(at) {
			return p.Retry
		}
		return at
	}
	end := p.after(to)
	return time.Date(end.Year(), end.Month(), end.Day(), p.Hour, 0, 0, 0, time.Local)
}

func (s *Service) Plans() []Sending {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Sending{}
	for _, p := range s.plans {
		out = append(out, Sending{*p, p.next(s.now())})
	}
	slices.SortFunc(out, func(a, b Sending) int { return alerts.Natural(a.Name, b.Name) })
	return out
}

// CanSend: these channels take a file.
func CanSend(kind string) bool { return kind == "email" || kind == "telegram" }

func (s *Service) keep(next []*Plan) error {
	if err := writeFile(s.conf, next); err != nil {
		return err
	}
	s.plans = next
	return nil
}

func (s *Service) SavePlan(in Plan) (Plan, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return in, errors.New("the report needs a name")
	}
	if !slices.Contains([]string{"day", "week", "month"}, in.Every) {
		return in, errors.New("a report comes every day, week or month")
	}
	if in.Hour < 0 || in.Hour > 23 {
		return in, errors.New("the hour is between 0 and 23")
	}
	if !slices.ContainsFunc(s.Alerts.Channels(), func(c alerts.ChannelView) bool { return c.ID == in.Channel && CanSend(c.Type) }) {
		return in, errors.New("choose an e-mail or Telegram channel")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.plans, func(p *Plan) bool { return p.ID == in.ID })
	if in.ID != "" && i < 0 {
		return in, ErrNotFound
	}
	in.Done, in.Sent, in.Error, in.Retry, in.Tries = "", time.Time{}, "", time.Time{}, 0
	next := slices.Clone(s.plans)
	if i >= 0 {
		old := s.plans[i]
		in.Sent = old.Sent
		if old.Every == in.Every && !old.Off {
			in.Done = old.Done
		}
	}
	// What was due before the plan was there is not sent afterwards.
	if from, _, at := in.period(s.now()); in.Done == "" && !s.now().Before(at) {
		in.Done = from.Format(dayForm)
	}
	if i >= 0 {
		next[i] = &in
	} else {
		in.ID = newID()
		next = append(next, &in)
	}
	defer s.poke()
	return in, s.keep(next)
}

func (s *Service) RemovePlan(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.plans, func(p *Plan) bool { return p.ID == id })
	if i < 0 {
		return "", ErrNotFound
	}
	name := s.plans[i].Name
	return name, s.keep(slices.Delete(slices.Clone(s.plans), i, i+1))
}

// SendNow sends what the period that runs has so far. The plan goes on as before.
func (s *Service) SendNow(ctx context.Context, id string) (string, error) {
	s.mu.Lock()
	i := slices.IndexFunc(s.plans, func(p *Plan) bool { return p.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return "", ErrNotFound
	}
	p := *s.plans[i]
	s.mu.Unlock()
	return p.Name, s.send(ctx, p, p.start(s.now()), midnight(s.now()).AddDate(0, 0, 1))
}

func (s *Service) send(ctx context.Context, p Plan, from, to time.Time) error {
	r, err := s.Make(Query{From: from, To: to, Sites: p.Sites})
	if err != nil {
		return err
	}
	page, err := r.HTML()
	if err != nil {
		return err
	}
	return s.Alerts.SendFile(ctx, p.Channel, alerts.File{Subject: cmp.Or(p.Name, "Report") + ", " + r.Period(), Text: r.Text(),
		Name: r.FileName(), Type: "text/html; charset=utf-8", Data: page})
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

var pauses = []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour}

// sendDue sends what is due, without holding up the watching. Only the last period: after a long
// absence nobody wants ten reports at once.
func (s *Service) sendDue(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, x := range s.plans {
		if s.busy[x.ID] || !x.due(now) {
			continue
		}
		p := *x
		from, to, _ := p.period(now)
		s.busy[p.ID] = true
		s.wg.Go(func() {
			sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			err := s.send(sctx, p, from, to)
			if err != nil && ctx.Err() != nil {
				return // the app ends: the next start sends it
			}
			s.sent(p.ID, from, err)
		})
	}
}

func (s *Service) sent(id string, from time.Time, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, id)
	i := slices.IndexFunc(s.plans, func(p *Plan) bool { return p.ID == id })
	if i < 0 {
		return
	}
	p := *s.plans[i]
	if err == nil {
		p.Done, p.Sent, p.Error, p.Retry, p.Tries = from.Format(dayForm), s.now().UTC(), "", time.Time{}, 0
	} else {
		log.Printf("reports: %s: %v", p.Name, err)
		p.Error, p.Retry = err.Error(), s.now().Add(pauses[min(p.Tries, len(pauses)-1)]).UTC()
		p.Tries++
	}
	next := slices.Clone(s.plans)
	next[i] = &p
	if err := s.keep(next); err != nil {
		log.Printf("reports: %v", err)
		s.plans = next // or it would be sent again and again
	}
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Period names the days: "December 2026", "14–20 December 2026".
func (r *Report) Period() string {
	a, b, err := Days(r.From, r.To)
	if err != nil {
		return r.From + " – " + r.To
	}
	last := b.AddDate(0, 0, -1)
	switch {
	case a.Equal(last):
		return a.Format("2 January 2006")
	case a.Day() == 1 && b.Equal(a.AddDate(0, 1, 0)):
		return a.Format("January 2006")
	case a.Year() == last.Year() && a.Month() == last.Month():
		return fmt.Sprintf("%d–%s", a.Day(), last.Format("2 January 2006"))
	case a.Year() == last.Year():
		return a.Format("2 January") + " – " + last.Format("2 January 2006")
	}
	return a.Format("2 January 2006") + " – " + last.Format("2 January 2006")
}

func (r *Report) FileName() string {
	name := r.From + "_" + r.To
	if r.From == r.To {
		name = r.From
	}
	return "NetToolBox-report-" + name + ".html"
}
