// Package bulk does one thing on many devices: runs commands, restarts them or updates their firmware.
// It goes in waves (one device, a tenth of them, the rest), stops beginning new ones when too many
// fail, and writes down what came of each device.
package bulk

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/terminal"
	"nettoolbox/internal/topology"
)

const (
	Command  = "command"
	Reboot   = "reboot"
	Firmware = "firmware"
	Template = "template" // brings the devices to a template of their settings
)

// States of a job.
const (
	Scheduled = "scheduled"
	Running   = "running"
	Held      = "held"    // begins no new device until someone says so
	Stopped   = "stopped" // by a person, for good
	Done      = "done"
)

// States of a device in a job; Running and Done as above.
const (
	Waiting = "waiting"
	Skipped = "skipped" // nothing was to be done, or it does not answer; no failure
	Failed  = "failed"
	Left    = "left" // the job was stopped before its turn
)

const (
	keepJobs = 100
	// A job whose hour passed while the app was closed is not begun by itself after so long: a firmware
	// update of the night must not run when the computer is turned on in the morning.
	lateBy = 15 * time.Minute
)

// Spec is what a person asks for.
type Spec struct {
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Devices []string `json:"devices,omitempty"`

	Command string `json:"command,omitempty"`
	Timeout int    `json:"timeout,omitempty"` // seconds for the command on one device

	KeepSettings bool `json:"keepSettings,omitempty"` // firmware
	BackupFirst  bool `json:"backupFirst,omitempty"`

	Template string `json:"template,omitempty"` // its id

	// Undo: a device that cannot be reached after a command or a template takes the changes back by itself,
	// when it can do that (driver.Undoer).
	Undo bool `json:"undo,omitempty"`

	Careful bool `json:"careful"` // in waves
	Ask     bool `json:"ask"`     // hold after every wave but the last
	AtOnce  int  `json:"atOnce"`
	Allowed int  `json:"allowed"` // so many may fail before the job holds

	Start time.Time `json:"start,omitzero"` // now, when absent
	Until time.Time `json:"until,omitzero"` // no device is begun after it
	// Windowed: each device is begun only while a maintenance window of its site is open, over as many
	// nights as it takes.
	Windowed bool `json:"windowed,omitempty"`
}

type Item struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Site   string    `json:"site,omitempty"`
	State  string    `json:"state"`
	Text   string    `json:"text,omitempty"`
	Output bool      `json:"output,omitempty"` // the device printed something
	Began  time.Time `json:"began,omitzero"`
	Ended  time.Time `json:"ended,omitzero"`
	// After: those of the job that go down with this one, and so have to be through before it.
	After []string `json:"after,omitempty"`
}

type Job struct {
	Spec
	ID      string    `json:"id"`
	By      string    `json:"by,omitempty"`     // who made it
	Driver  string    `json:"driver,omitempty"` // of a command: every device has the same
	Rev     int       `json:"rev,omitempty"`    // of the template, as it was when the job was made
	Created time.Time `json:"created"`
	Began   time.Time `json:"began,omitzero"`
	Ended   time.Time `json:"ended,omitzero"`
	State   string    `json:"state"`
	Reason  string    `json:"reason,omitempty"` // why it holds
	Wave    int       `json:"wave"`
	Waves   []int     `json:"waves"` // how many devices are through at the end of each
	Forgave int       `json:"forgave,omitempty"`
	Next    time.Time `json:"next,omitzero"` // no window is open; the next one opens then
	Items   []Item    `json:"items,omitempty"`
}

func (j *Job) count(state string) (n int) {
	for i := range j.Items {
		if j.Items[i].State == state {
			n++
		}
	}
	return n
}

func (j *Job) over() bool { return j.State == Done || j.State == Stopped }

func (j *Job) clone() *Job {
	c := *j
	c.Items, c.Waves = slices.Clone(j.Items), slices.Clone(j.Waves)
	return &c
}

// waves: one device, a tenth of them, all.
func waves(n int, careful bool) []int {
	if !careful || n < 2 {
		return []int{n}
	}
	second := 1 + (n+9)/10
	if second >= n {
		return []int{1, n}
	}
	return []int{1, second, n}
}

// Alerter is told about devices a job failed on, and about restarts that are no trouble (alerts.Service).
type Alerter interface {
	ExpectRestart(deviceID string)
	Event(deviceID, kind, text string)
}

// Templates knows how the settings of devices have to be (templates.Service).
type Templates interface {
	// Fits gives the name and the revision of a template that is for all these devices.
	Fits(id string, devices []inventory.Device) (name string, rev int, err error)
	// Apply changes what differs. skip: there was nothing to change, or nothing that can be.
	Apply(ctx, stop context.Context, id string, rev int, d inventory.Device, undo bool, backup func() error, say func(string)) (text, output string, skip bool, err error)
}

// Windows knows the hours in which devices may be worked on (updates.Service).
type Windows interface {
	// When: may something be begun on a device of this site now, and if not, when next. ok: it has a window.
	When(site string, t time.Time) (open bool, next time.Time, ok bool)
	// Within: a window of the site is open, if only for a moment more.
	Within(site string, t time.Time) bool
}

type Deps struct {
	Templates Templates
	Windows   Windows
	// Tree says who goes down with whom. May be nil.
	Tree    func() *topology.Tree
	Box     *secrets.Box
	Store   *inventory.Store
	Monitor *monitor.Manager
	Alerts  Alerter
	Keys    *terminal.Keys
	// Backup makes a backup of a device and waits for it.
	Backup func(ctx context.Context, deviceID string) error
}

type Service struct {
	Deps
	files files
	now   func() time.Time
	act   func(ctx, stop context.Context, j *Job, d inventory.Device, say func(string)) result // tests put their own
	pace  time.Duration                                                                        // between looks at a device that is busy

	mu    sync.Mutex
	jobs  []*Job                        // newest first
	stops map[string]context.CancelFunc // job -> cuts short what may be cut short
	ctxs  map[string]context.Context    // job -> what stops cancels
	busy  map[string]bool               // devices some job works on
	wg    sync.WaitGroup
	wake  chan struct{}
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, files: newFiles(dataDir, d.Box), now: time.Now, pace: 2 * time.Second,
		stops: map[string]context.CancelFunc{}, ctxs: map[string]context.Context{}, busy: map[string]bool{}, wake: make(chan struct{}, 1)}
	s.act = s.perform
	s.jobs = s.files.load()
	for _, j := range s.jobs {
		cut := false
		for i := range j.Items {
			if it := &j.Items[i]; it.State == Running {
				it.State, it.Text, it.Ended, cut = Failed, "NetToolBox was closed while this was under way; look at the device", s.now().UTC(), true
			}
		}
		if j.State == Running && (cut || !j.Windowed) { // one that waits for its hours goes on waiting
			j.State, j.Reason, cut = Held, "NetToolBox was closed while the job ran", true
		}
		if cut {
			if j.State == Stopped {
				j.Ended = s.now().UTC()
			}
			s.save(j)
		}
	}
	return s, nil
}

func (s *Service) save(j *Job) {
	if err := s.files.save(j); err != nil {
		log.Printf("bulk job %s: %v", j.ID, err)
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run works on the jobs until ctx ends. What is under way then is marked at the next start.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

func (s *Service) tick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range slices.Backward(slices.Clone(s.jobs)) { // the oldest first; step may drop some
		if before := j.State; s.step(ctx, j) || before != j.State {
			s.save(j)
		}
	}
}

func (j *Job) hold(reason string) { j.State, j.Reason = Held, reason }

func devices(n int) string {
	if n == 1 {
		return "1 device"
	}
	return fmt.Sprintf("%d devices", n)
}

// step moves a job on; true when it has to be saved. Called with s.mu held.
func (s *Service) step(ctx context.Context, j *Job) (changed bool) {
	now := s.now()
	if j.State == Scheduled && !now.Before(j.Start) {
		if !j.Start.IsZero() && now.Sub(j.Start) > lateBy && j.Until.IsZero() && !j.Windowed {
			j.hold("NetToolBox was not running when the job was to begin")
			return true
		}
		j.State, j.Began = Running, now.UTC()
		changed = true
	}
	if j.State == Scheduled || !j.Ended.IsZero() {
		return changed
	}
	running, waiting, failed := j.count(Running), j.count(Waiting), j.count(Failed)
	if running == 0 && (waiting == 0 || j.State == Stopped) {
		if j.State != Stopped {
			j.State, j.Reason = Done, ""
		}
		j.Ended = now.UTC()
		if stop := s.stops[j.ID]; stop != nil {
			stop()
			delete(s.stops, j.ID)
			delete(s.ctxs, j.ID)
		}
		s.prune()
		return true
	}
	if j.State != Running || waiting == 0 {
		return changed
	}
	through := j.count(Done) + failed
	switch {
	case failed-j.Forgave > j.Allowed:
		j.hold(devices(failed) + " failed")
		return true
	case !j.Until.IsZero() && now.After(j.Until):
		j.hold("The time for it is over")
		return true
	}
	for j.Wave < len(j.Waves)-1 && through >= j.Waves[j.Wave] && running == 0 {
		j.Wave++
		changed = true
		if j.Ask {
			j.hold(devices(through) + " done; look if all is well")
			return true
		}
	}
	if !j.Next.IsZero() {
		j.Next = time.Time{}
	}
	var tree *topology.Tree
	if s.Tree != nil && j.restarts() {
		tree = s.Tree()
	}
	state := map[string]string{}
	for i := range j.Items {
		state[j.Items[i].ID] = j.Items[i].State
	}
	pending := func(id string) bool { return state[id] == Waiting || state[id] == Running }
	var next time.Time
	// A device that was skipped tells nothing about the others, so another one takes its place in the wave.
	for i := range j.Items {
		if running >= j.AtOnce || through+running >= j.Waves[j.Wave] {
			break
		}
		it := &j.Items[i]
		if it.State != Waiting || s.busy[it.ID] {
			continue
		}
		if j.Windowed {
			site := s.site(it)
			open, at, ok := s.Windows.When(site, now)
			if !ok {
				j.hold(noWindow(site))
				return true
			}
			if !open {
				if next.IsZero() || at.Before(next) {
					next = at
				}
				continue
			}
		}
		if slices.ContainsFunc(it.After, pending) {
			continue
		}
		if tree != nil && slices.ContainsFunc(tree.Related(it.ID), func(id string) bool { return s.busy[id] }) {
			continue // it would cut off what is being done there, or be cut off itself
		}
		it.State, it.Text, it.Began = Running, "", now.UTC()
		state[it.ID] = Running
		running++
		changed = true
		s.begin(ctx, j, i)
	}
	if running == 0 {
		j.Next = next.UTC()
		if next.IsZero() {
			j.Next = next
		}
	}
	return changed
}

// restarts: the job takes devices down, and those behind them too.
func (j *Job) restarts() bool { return j.Kind == Reboot || j.Kind == Firmware }

// site the device is at now; it may have been moved since the job was made.
func (s *Service) site(it *Item) string {
	if d, err := s.Store.Get(it.ID); err == nil {
		return d.Site
	}
	return it.Site
}

func noWindow(site string) string {
	if site == "" {
		return "There is no maintenance window for devices without a site"
	}
	return "There is no maintenance window for " + site
}

type result struct {
	state, text, output string
}

func (s *Service) begin(ctx context.Context, j *Job, i int) {
	id := j.Items[i].ID
	s.busy[id] = true
	stop := s.ctxs[j.ID]
	if stop == nil {
		var cancel context.CancelFunc
		stop, cancel = context.WithCancel(ctx)
		s.ctxs[j.ID], s.stops[j.ID] = stop, cancel
	}
	work := j.clone() // the job goes on changing meanwhile
	s.wg.Go(func() {
		var r result
		if d, err := s.Store.Get(id); err != nil {
			r = result{state: Skipped, text: "Removed from NetToolBox"}
		} else {
			r = s.act(ctx, stop, work, d, func(text string) {
				s.mu.Lock()
				j.Items[i].Text = text
				s.mu.Unlock()
			})
		}
		if ctx.Err() != nil {
			s.mu.Lock()
			delete(s.busy, id)
			s.mu.Unlock()
			return // the app is closing: nobody knows how it ended
		}
		out := false
		if r.output != "" {
			if err := s.files.saveOutput(j.ID, id, r.output); err != nil {
				log.Printf("bulk job %s: %v", j.ID, err)
			} else {
				out = true
			}
		}
		s.mu.Lock()
		it := &j.Items[i]
		it.State, it.Text, it.Output, it.Ended = r.state, r.text, out, s.now().UTC()
		if r.state == Waiting { // put off
			it.Began, it.Ended = time.Time{}, time.Time{}
			if j.State == Stopped {
				it.State = Left
			}
		}
		delete(s.busy, id)
		s.save(j)
		s.mu.Unlock()
		if r.state == Failed {
			s.Alerts.Event(id, "job", kindName(j.Kind)+" failed: "+r.text)
		}
		s.poke()
	})
}

func kindName(kind string) string {
	switch kind {
	case Reboot:
		return "Reboot"
	case Firmware:
		return "Firmware update"
	case Template:
		return "Template"
	}
	return "Command"
}

// prune drops the oldest finished jobs. Called with s.mu held.
func (s *Service) prune() {
	n := 0
	s.jobs = slices.DeleteFunc(s.jobs, func(j *Job) bool {
		if j.Ended.IsZero() {
			return false
		}
		if n++; n <= keepJobs {
			return false
		}
		return s.files.remove(j.ID) == nil
	})
}

var ErrNotFound = errors.New("no such job")

// Create checks a job and starts it, or puts it on the clock.
func undoes(id string) bool {
	d, ok := driver.Get(id)
	return ok && d.Info().Undo
}

func (s *Service) Create(sp Spec, by string) (*Job, error) {
	j := &Job{Spec: sp, By: by, Created: s.now().UTC(), State: Scheduled}
	seen := map[string]bool{}
	var list []inventory.Device
	for _, id := range sp.Devices {
		if seen[id] {
			continue
		}
		seen[id] = true
		d, err := s.Store.Get(id)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
		j.Items = append(j.Items, Item{ID: d.ID, Name: d.Name, Site: d.Site, State: Waiting})
	}
	j.Devices = nil // the items say it
	if len(list) == 0 {
		return nil, errors.New("choose devices")
	}
	switch sp.Kind {
	case Command:
		j.Command = strings.TrimSpace(strings.ReplaceAll(sp.Command, "\r\n", "\n"))
		if j.Command == "" {
			return nil, errors.New("write a command")
		}
		if len(j.Command) > 32<<10 {
			return nil, errors.New("the command is too long")
		}
		j.Driver = list[0].Driver
		for _, d := range list {
			if d.Driver != j.Driver {
				return nil, errors.New("these devices understand different commands: choose devices of one kind")
			}
		}
		if err := s.Store.Filler().Check(j.Command); err != nil {
			return nil, err
		}
		if j.Timeout == 0 {
			j.Timeout = 60
		}
		if j.Timeout < 5 || j.Timeout > 3600 {
			return nil, errors.New("a command may take from 5 seconds to an hour")
		}
	case Reboot, Firmware:
		j.Command, j.Timeout = "", 0
	case Template:
		j.Command, j.Timeout = "", 0
		name, rev, err := s.Templates.Fits(sp.Template, list)
		if err != nil {
			return nil, err
		}
		if j.Rev = rev; strings.TrimSpace(j.Title) == "" {
			j.Title = name
		}
	default:
		return nil, errors.New("choose what to do")
	}
	if j.Kind != Firmware {
		j.KeepSettings = false
	}
	if j.Kind != Template {
		j.Template = ""
	}
	if j.Kind != Template && j.Kind != Command {
		j.Undo = false
	}
	if j.Kind == Command && j.Undo && !undoes(j.Driver) { // nobody shall count on it in vain
		return nil, errors.New("these devices cannot take changes back by themselves")
	}
	if j.AtOnce == 0 {
		j.AtOnce = 5
	}
	if j.AtOnce < 1 || j.AtOnce > 50 {
		return nil, errors.New("from 1 to 50 devices at once")
	}
	if j.Allowed < 0 {
		return nil, errors.New("the number of failures cannot be negative")
	}
	if !j.Until.IsZero() && (!j.Until.After(s.now()) || !j.Until.After(j.Start)) {
		return nil, errors.New("the end has to be after the beginning")
	}
	if !j.Start.IsZero() && j.Start.Before(s.now().Add(-time.Minute)) {
		return nil, errors.New("the beginning is in the past")
	}
	if !j.Careful {
		j.Ask = false
	}
	if j.Windowed {
		if !j.Until.IsZero() {
			return nil, errors.New("the maintenance windows say when to end")
		}
		for i := range j.Items {
			if _, _, ok := s.Windows.When(j.Items[i].Site, s.now()); !ok {
				return nil, errors.New(noWindow(j.Items[i].Site))
			}
		}
	}
	if s.Tree != nil && j.restarts() {
		by, ids := map[string]Item{}, []string{}
		for _, it := range j.Items {
			by[it.ID] = it
			ids = append(ids, it.ID)
		}
		order, after := s.Tree().Order(ids)
		for i, id := range order {
			j.Items[i] = by[id]
			j.Items[i].After = after[id]
		}
	}
	j.Waves = waves(len(list), j.Careful)
	if r := []rune(strings.TrimSpace(j.Title)); len(r) > 80 {
		j.Title = string(r[:80])
	} else {
		j.Title = string(r)
	}
	if j.Title == "" {
		j.Title = kindName(j.Kind)
		if j.Kind == Command {
			first, _, _ := strings.Cut(j.Command, "\n")
			if r := []rune(first); len(r) > 60 {
				first = string(r[:60]) + "…"
			}
			j.Title = first
		}
	}
	b := make([]byte, 4)
	rand.Read(b)
	j.ID = j.Created.Format("20060102T150405") + "-" + hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.files.save(j); err != nil {
		return nil, err
	}
	s.jobs = append([]*Job{j}, s.jobs...)
	s.poke()
	return j.clone(), nil
}

func (s *Service) find(id string) *Job {
	for _, j := range s.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// Get gives a job with its devices.
func (s *Service) Get(id string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.find(id); j != nil {
		return j.clone(), nil
	}
	return nil, ErrNotFound
}

// Summary is a job in the list.
type Summary struct {
	Job
	Counts map[string]int `json:"counts"`
}

func (s *Service) List() []Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Summary{}
	for _, j := range s.jobs {
		v := Summary{Job: *j, Counts: map[string]int{}}
		v.Items, v.Waves, v.Command = nil, slices.Clone(j.Waves), ""
		for _, it := range j.Items {
			v.Counts[it.State]++
		}
		out = append(out, v)
	}
	return out
}

func (s *Service) Output(job, device string) (string, error) { return s.files.output(job, device) }

// Hold keeps a job from beginning new devices; those under way are finished.
func (s *Service) Hold(id string) error {
	return s.change(id, func(j *Job) error {
		if j.State != Running {
			return errors.New("the job is not running")
		}
		j.hold("Paused")
		return nil
	})
}

// Continue goes on with a job that holds, or begins a scheduled one now. Failures up to now are forgiven.
func (s *Service) Continue(id string) error {
	return s.change(id, func(j *Job) error {
		switch j.State {
		case Held:
		case Scheduled:
			j.Start = time.Time{}
		default:
			return errors.New("the job is not waiting")
		}
		if now := s.now(); !j.Until.IsZero() && now.After(j.Until) {
			j.Until = time.Time{}
		}
		if j.Began.IsZero() {
			j.Began = s.now().UTC()
		}
		j.State, j.Reason, j.Forgave = Running, "", j.count(Failed)
		return nil
	})
}

// Stop ends a job. A download is broken off; a command that was sent and a restart that has begun are
// waited for.
func (s *Service) Stop(id string) error {
	return s.change(id, func(j *Job) error {
		if j.over() {
			return errors.New("the job is over")
		}
		j.State, j.Reason = Stopped, ""
		for i := range j.Items {
			if j.Items[i].State == Waiting {
				j.Items[i].State = Left
			}
		}
		if stop := s.stops[j.ID]; stop != nil {
			stop()
		}
		return nil
	})
}

func (s *Service) change(id string, f func(j *Job) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.find(id)
	if j == nil {
		return ErrNotFound
	}
	if err := f(j); err != nil {
		return err
	}
	s.poke()
	return s.files.save(j)
}

// Remove forgets a job that is over.
func (s *Service) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.find(id)
	if j == nil {
		return ErrNotFound
	}
	if j.Ended.IsZero() {
		return errors.New("stop the job first")
	}
	if err := s.files.remove(id); err != nil {
		return err
	}
	s.jobs = slices.DeleteFunc(s.jobs, func(x *Job) bool { return x == j })
	return nil
}

// Saved is a command kept to be used again.
type Saved struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Text   string `json:"text"`
}

func (s *Service) SavedCommands() ([]Saved, error) { return s.files.commands() }

// SaveCommand keeps a command; one with the same name for the same kind of device is replaced.
func (s *Service) SaveCommand(c Saved) ([]Saved, error) {
	c.Name, c.Text = strings.TrimSpace(c.Name), strings.TrimSpace(c.Text)
	if c.Name == "" || c.Text == "" {
		return nil, errors.New("a saved command needs a name and a text")
	}
	if !slices.ContainsFunc(driver.All(), func(i driver.Info) bool { return i.ID == c.Driver }) {
		return nil, errors.New("choose what devices it is for")
	}
	b := make([]byte, 6)
	rand.Read(b)
	c.ID = hex.EncodeToString(b)
	return s.files.changeCommands(func(l []Saved) []Saved {
		l = slices.DeleteFunc(l, func(o Saved) bool { return o.Driver == c.Driver && strings.EqualFold(o.Name, c.Name) })
		return append(l, c)
	})
}

func (s *Service) RemoveCommand(id string) ([]Saved, error) {
	return s.files.changeCommands(func(l []Saved) []Saved {
		return slices.DeleteFunc(l, func(o Saved) bool { return o.ID == id })
	})
}
