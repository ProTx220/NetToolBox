package snapshots

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/secrets"
)

// Now stands for the device as it was read last, instead of the id of a saved snapshot.
const Now = "now"

const (
	jobTimeout = 10 * time.Minute
	keepNow    = 30 * time.Minute // how long a reading of the device stays in memory
	restoreAge = 10 * time.Minute // a restore works on ids: they must be fresh
	maxNote    = 200
)

var (
	ErrBusy  = errors.New("the device is being read already")
	ErrStale = errors.New("the device was read too long ago, read it again first")
)

type JobKind string

const (
	JobTake    JobKind = "take"    // read the device and save it
	JobRead    JobKind = "read"    // read the device to compare with it
	JobRestore JobKind = "restore" // put changes back, then read again
)

// Job is the work on one device, the running one or the last.
type Job struct {
	Kind     JobKind   `json:"kind"`
	Running  bool      `json:"running"`
	Phase    string    `json:"phase"` // read | write
	Done     int       `json:"done"`
	Total    int       `json:"total"`
	Error    string    `json:"error,omitempty"`
	Saved    string    `json:"saved,omitempty"` // id of the new snapshot
	Restored *Restored `json:"restored,omitempty"`
}

// NowInfo tells which reading of the device is at hand.
type NowInfo struct {
	ID    string    `json:"id"`
	Taken time.Time `json:"taken"`
}

type State struct {
	Snapshots []Meta   `json:"snapshots"`
	Now       *NowInfo `json:"now,omitempty"`
	Job       *Job     `json:"job,omitempty"`
}

// Source gives the open session of a device (monitor.Manager).
type Source interface {
	Session(id string) (driver.Session, error)
}

type device struct {
	job    *Job
	cancel context.CancelFunc
	now    *Snapshot
}

type Service struct {
	files  fileStore
	source Source

	mu      sync.Mutex
	devices map[string]*device
}

func New(dataDir string, box *secrets.Box, source Source) *Service {
	return &Service{files: fileStore{dir: filepath.Join(dataDir, "snapshots"), box: box}, source: source, devices: map[string]*device{}}
}

// Label is what the list of devices knows about one; it is written into its snapshots.
type Label struct{ Name, Address string }

func (s *Service) entry(id string) *device {
	d := s.devices[id]
	if d == nil {
		d = &device{}
		s.devices[id] = d
	}
	if d.now != nil && time.Since(d.now.Meta.Taken) > keepNow && (d.job == nil || !d.job.Running) {
		d.now = nil
	}
	return d
}

func (s *Service) State(id string) (State, error) {
	list, err := s.files.list(id)
	if err != nil {
		return State{}, err
	}
	st := State{Snapshots: list}
	st.Now, st.Job = s.Progress(id)
	return st, nil
}

// Progress is the cheap part of State, for polling while a job runs.
func (s *Service) Progress(id string) (now *NowInfo, job *Job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.entry(id)
	if d.now != nil {
		now = &NowInfo{d.now.Meta.ID, d.now.Meta.Taken}
	}
	if d.job != nil {
		j := *d.job
		job = &j
	}
	return now, job
}

// begin starts the one job a device can have.
func (s *Service) begin(id string, kind JobKind, work func(ctx context.Context, dev driver.Configurable, sess driver.Session, set func(func(*Job))) error) error {
	sess, err := s.source.Session(id)
	if err != nil {
		return err
	}
	dev, ok := sess.(driver.Configurable)
	if !ok {
		return driver.ErrUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.entry(id)
	if d.job != nil && d.job.Running {
		return ErrBusy
	}
	// Not tied to the request: the page that started it may be closed.
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	job := &Job{Kind: kind, Running: true, Phase: "read"}
	d.job, d.cancel = job, cancel
	set := func(f func(*Job)) {
		s.mu.Lock()
		f(job)
		s.mu.Unlock()
	}
	go func() {
		defer cancel()
		err := work(ctx, dev, sess, set)
		set(func(j *Job) {
			j.Running = false
			switch {
			case err == nil:
			case errors.Is(err, context.Canceled):
				j.Error = "Cancelled"
			case errors.Is(err, context.DeadlineExceeded):
				j.Error = "The device took too long to answer"
			default:
				j.Error = driver.Describe(err)
			}
		})
	}()
	return nil
}

func (s *Service) Cancel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A restore is not cut off in the middle.
	if d := s.devices[id]; d != nil && d.job != nil && d.job.Running && d.job.Phase == "read" {
		d.cancel()
	}
}

// read collects the configuration and keeps it as "now".
func (s *Service) read(ctx context.Context, id string, label Label, dev driver.Configurable, sess driver.Session, set func(func(*Job))) (*Snapshot, error) {
	set(func(j *Job) { j.Phase, j.Done, j.Total = "read", 0, 0 })
	facts, err := sess.Facts(ctx)
	if err != nil {
		return nil, err
	}
	snap, err := Collect(ctx, dev, func(done, total int) { set(func(j *Job) { j.Done, j.Total = done, total }) })
	if err != nil {
		return nil, err
	}
	m := &snap.Meta
	m.Device, m.Address, m.Model, m.Firmware = label.Name, label.Address, facts.Model, facts.Firmware
	if m.ID, err = newID(m.Taken); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.entry(id).now = snap
	s.mu.Unlock()
	return snap, nil
}

// keep saves a snapshot, with the number of changes since the one before.
func (s *Service) keep(id string, snap *Snapshot) error {
	list, err := s.files.list(id)
	if err != nil {
		return err
	}
	for _, m := range list {
		if m.Imported || !m.Taken.Before(snap.Meta.Taken) {
			continue
		}
		if prev, err := s.files.load(id, m.ID); err == nil {
			n := len(Compare(prev, snap).Changes)
			snap.Meta.Prev, snap.Meta.Changes = m.ID, &n
		}
		break
	}
	return s.files.save(id, snap)
}

func cleanNote(n string) string {
	n = strings.Join(strings.Fields(n), " ")
	if utf8.RuneCountInString(n) > maxNote {
		n = string([]rune(n)[:maxNote])
	}
	return n
}

// Take reads the device and saves it.
func (s *Service) Take(id string, label Label, note string) error {
	return s.begin(id, JobTake, func(ctx context.Context, dev driver.Configurable, sess driver.Session, set func(func(*Job))) error {
		snap, err := s.read(ctx, id, label, dev, sess, set)
		if err != nil {
			return err
		}
		saved := *snap // "now" stays as it is
		saved.Meta.Note = cleanNote(note)
		if err := s.keep(id, &saved); err != nil {
			return err
		}
		set(func(j *Job) { j.Saved = saved.Meta.ID })
		return nil
	})
}

// TakeScheduled is Take for the schedule: it waits for the end, and saves nothing when nothing has
// changed since the last snapshot. Then unchanged is set and the last one is given back.
func (s *Service) TakeScheduled(ctx context.Context, id string, label Label) (m Meta, unchanged bool, err error) {
	done := make(chan error, 1)
	err = s.begin(id, JobTake, func(jctx context.Context, dev driver.Configurable, sess driver.Session, set func(func(*Job))) (err error) {
		defer func() { done <- err }()
		snap, err := s.read(jctx, id, label, dev, sess, set)
		if err != nil {
			return err
		}
		saved := *snap
		saved.Meta.Auto = true
		if last := s.last(id); last != nil && len(Compare(last, &saved).Changes) == 0 {
			m, unchanged = last.Meta, true
			return nil
		}
		if err := s.keep(id, &saved); err != nil {
			return err
		}
		m = saved.Meta
		set(func(j *Job) { j.Saved = m.ID })
		return nil
	})
	if err != nil {
		return Meta{}, false, err
	}
	select {
	case err = <-done:
	case <-ctx.Done():
		s.Cancel(id)
		err = <-done
	}
	return m, unchanged, err
}

// last is the newest snapshot taken from the device itself.
func (s *Service) last(id string) *Snapshot {
	list, _ := s.files.list(id)
	for _, m := range list {
		if !m.Imported {
			snap, _ := s.files.load(id, m.ID)
			return snap
		}
	}
	return nil
}

// Prune removes the oldest scheduled snapshots beyond the newest keep. What a person saved, or wrote a
// note on, stays.
func (s *Service) Prune(id string, keep int) error {
	list, err := s.files.list(id)
	if err != nil {
		return err
	}
	n := 0
	for _, m := range list {
		if !m.Auto || m.Note != "" {
			continue
		}
		if n++; n > keep {
			if err := s.files.remove(id, m.ID); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
	}
	return nil
}

// Read reads the device to compare with it; nothing is saved.
func (s *Service) Read(id string, label Label) error {
	return s.begin(id, JobRead, func(ctx context.Context, dev driver.Configurable, sess driver.Session, set func(func(*Job))) error {
		_, err := s.read(ctx, id, label, dev, sess, set)
		return err
	})
}

func (s *Service) get(id, which string) (*Snapshot, error) {
	if which != Now {
		return s.files.load(id, which)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := s.entry(id).now; now != nil {
		return now, nil
	}
	return nil, ErrStale
}

type Result struct {
	From Meta `json:"from"`
	To   Meta `json:"to"`
	Diff
}

func (s *Service) Diff(id, from, to string) (*Result, error) {
	a, err := s.get(id, from)
	if err != nil {
		return nil, err
	}
	b, err := s.get(id, to)
	if err != nil {
		return nil, err
	}
	r := &Result{From: a.Meta, To: b.Meta, Diff: Compare(a, b)}
	if to == Now {
		for i := range r.Changes {
			r.Changes[i].Blocked = blocked(&r.Changes[i])
		}
	}
	return r, nil
}

// PlanRestore: the requests that put the chosen changes back. The numbers belong to the comparison of
// this snapshot with this very reading of the device (now); with another one they would mean other changes.
func (s *Service) PlanRestore(id, from, now string, chosen []int) ([]Step, error) {
	a, err := s.get(id, from)
	if err != nil {
		return nil, err
	}
	b, err := s.get(id, Now)
	if err != nil {
		return nil, err
	}
	if b.Meta.ID != now || time.Since(b.Meta.Taken) > restoreAge {
		return nil, ErrStale
	}
	steps := Plan(Compare(a, b), chosen)
	if len(steps) == 0 {
		return nil, errors.New("none of these changes can be put back")
	}
	return steps, nil
}

// Restore saves the device as it is, puts the chosen changes back and reads the device again.
func (s *Service) Restore(id string, label Label, from, now string, chosen []int, undo bool) error {
	steps, err := s.PlanRestore(id, from, now, chosen)
	if err != nil {
		return err
	}
	before, err := s.get(id, Now)
	if err != nil {
		return err
	}
	return s.begin(id, JobRestore, func(ctx context.Context, dev driver.Configurable, sess driver.Session, set func(func(*Job))) error {
		set(func(j *Job) { j.Phase, j.Total = "write", len(steps) })
		if err := s.keepBefore(id, before); err != nil {
			return err // no way back, no changes
		}
		var guard driver.Undo
		if undo && len(steps) > 0 {
			paths := make([]string, len(steps))
			for i, st := range steps {
				paths[i] = st.path
			}
			var err error
			if guard, err = driver.Arm(ctx, dev, paths); err != nil {
				return err
			}
		}
		res := Apply(ctx, dev, steps, guard, func(done, total int) { set(func(j *Job) { j.Done, j.Total = done, total }) })
		if guard != nil {
			if err := guard.Keep(ctx); err != nil {
				res.Undone = driver.Describe(err)
			}
		}
		s.mu.Lock()
		s.entry(id).now = nil // whatever happens next, the old reading is not true any more
		s.mu.Unlock()
		set(func(j *Job) { j.Restored = &res })
		if res.Undone != "" {
			return nil // it is away now, or about to be
		}
		_, err := s.read(ctx, id, label, dev, sess, set)
		return err
	})
}

func (s *Service) keepBefore(id string, before *Snapshot) error {
	list, err := s.files.list(id)
	if err != nil {
		return err
	}
	for _, m := range list {
		if m.ID == before.Meta.ID {
			return nil // it was taken as a snapshot
		}
	}
	saved := *before
	saved.Meta.Note = "Before a restore"
	return s.keep(id, &saved)
}

func (s *Service) SetNote(id, snap, note string) error {
	return s.files.setNote(id, snap, cleanNote(note))
}

func (s *Service) Delete(id, snap string) error { return s.files.remove(id, snap) }

func (s *Service) Export(id, snap string) (Meta, []byte, error) {
	x, err := s.files.load(id, snap)
	if err != nil {
		return Meta{}, nil, err
	}
	b, err := x.Export()
	return x.Meta, b, err
}

func (s *Service) Import(id string, b []byte) (Meta, error) {
	snap, err := Import(b)
	if err != nil {
		return Meta{}, err
	}
	if snap.Meta.ID, err = newID(snap.Meta.Taken); err != nil {
		return Meta{}, err
	}
	snap.Meta.Note = cleanNote(snap.Meta.Note)
	return snap.Meta, s.files.save(id, snap)
}

// Forget drops everything about a removed device, its snapshots too.
func (s *Service) Forget(id string) error {
	s.mu.Lock()
	if d := s.devices[id]; d != nil && d.cancel != nil {
		d.cancel()
	}
	delete(s.devices, id)
	s.mu.Unlock()
	return s.files.removeAll(id)
}
