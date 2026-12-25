// Package backups makes backups by a schedule: a backup file of the device, and a version of its
// configuration that shows what changed (package configs or snapshots). The plan of a device is its own,
// or that of its site, or the one for all devices.
package backups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
)

const (
	atOnce   = 4 // devices read at the same time
	checking = 20 * time.Second
)

// After a failure; the last one repeats. A device that does not answer is not tried, but waited for.
var pauses = []time.Duration{10 * time.Minute, 30 * time.Minute, time.Hour}

// Plan says what is kept of which devices, and when.
type Plan struct {
	ID           string    `json:"id"`
	Scope        string    `json:"scope"` // all, site, device
	Site         string    `json:"site,omitempty"`
	DeviceID     string    `json:"deviceId,omitempty"`
	On           bool      `json:"on"` // off for a site or a device: no backups there
	Files        bool      `json:"files"`
	Versions     bool      `json:"versions"`
	Weekly       bool      `json:"weekly"` // else daily
	Weekday      int       `json:"weekday"`
	At           string    `json:"at"` // "03:00", time of the computer NetToolBox runs on
	KeepFiles    int       `json:"keepFiles"`
	KeepVersions int       `json:"keepVersions"`
	Changed      time.Time `json:"changed"` // a plan does not reach back before it was made
}

func defaultPlan() Plan {
	return Plan{ID: "all", Scope: "all", Files: true, Versions: true, At: "03:00", KeepFiles: 14, KeepVersions: 30}
}

func (p Plan) works() bool { return p.On && (p.Files || p.Versions) }

// slot is the last moment the plan named, up to now.
func (p Plan) slot(now time.Time) time.Time {
	t, _ := time.Parse("15:04", p.At)
	for back := range 8 {
		d := time.Date(now.Year(), now.Month(), now.Day()-back, t.Hour(), t.Minute(), 0, 0, now.Location())
		if !d.After(now) && (!p.Weekly || int(d.Weekday()) == p.Weekday) {
			return d
		}
	}
	return time.Time{}
}

func (p Plan) next(now time.Time) time.Time {
	s, days := p.slot(now), 1
	if p.Weekly {
		days = 7
	}
	return time.Date(s.Year(), s.Month(), s.Day()+days, s.Hour(), s.Minute(), 0, 0, s.Location())
}

// state is what is remembered about a device between runs of the app.
type state struct {
	Due         time.Time `json:"due,omitzero"` // work to do since then
	LastOK      time.Time `json:"lastOk,omitzero"`
	LastFile    time.Time `json:"lastFile,omitzero"`
	LastVersion time.Time `json:"lastVersion,omitzero"`
	LastTry     time.Time `json:"lastTry,omitzero"`
	Next        time.Time `json:"next,omitzero"` // after a failure: not before
	Fails       int       `json:"fails,omitempty"`
	Error       string    `json:"error,omitempty"`
	Changed     time.Time `json:"changed,omitzero"` // the last time the configuration was different
	Change      string    `json:"change,omitempty"`
	// NoFiles: with this firmware the device cannot give a backup file, so it is not asked to make one.
	NoFiles string `json:"noFiles,omitempty"`
}

// Settings hold for all plans.
type Settings struct {
	Folder      string `json:"folder"`      // copies go here too; empty: none
	PasswordSet bool   `json:"passwordSet"` // the device encrypts the files with it
}

// Alerter is told about missed backups and changed configurations (alerts.Service).
type Alerter interface {
	Trouble(deviceID, kind, text string, since time.Time)
	Event(deviceID, kind, text string)
}

type Deps struct {
	Box     *secrets.Box
	Store   *inventory.Store
	Monitor *monitor.Manager
	Configs *configs.Store
	Snaps   *snapshots.Service
	Alerts  Alerter
}

type job struct {
	device string
	manual bool
	full   bool       // file and configuration, whatever the plan says
	done   chan error // told how it went; nil when nobody waits
}

type Service struct {
	Deps
	path   string
	files  files
	now    func() time.Time // local time
	answer func(id string) model.State

	mu       sync.Mutex
	plans    []Plan
	folder   string
	password string   // sealed
	left     []string // copies to delete when their folder is back
	devices  map[string]*state
	queue    []job
	running  map[string]context.CancelFunc
	wg       sync.WaitGroup
	wake     chan struct{}
}

const passwordBind = "backups/password"

type saved struct {
	Plans    []Plan            `json:"plans"`
	Folder   string            `json:"folder,omitempty"`
	Password string            `json:"password,omitempty"`
	Left     []string          `json:"left,omitempty"`
	Devices  map[string]*state `json:"devices"`
}

func New(dataDir string, d Deps) (*Service, error) {
	s := &Service{Deps: d, path: filepath.Join(dataDir, "backups.json"), files: files{dir: filepath.Join(dataDir, "backups"), box: d.Box},
		now: time.Now, plans: []Plan{defaultPlan()}, devices: map[string]*state{}, running: map[string]context.CancelFunc{}, wake: make(chan struct{}, 1)}
	s.answer = func(id string) model.State { return s.Monitor.Last(id).State }
	s.files.left = func(path string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.left = append(s.left, path)
		s.saveOrLog()
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f saved
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	s.folder, s.password, s.left = f.Folder, f.Password, f.Left
	if len(f.Plans) > 0 && f.Plans[0].Scope == "all" {
		s.plans = f.Plans
	}
	if f.Devices != nil {
		s.devices = f.Devices
	}
	return s, nil
}

func (s *Service) save() error {
	b, err := json.Marshal(saved{s.plans, s.folder, s.password, s.left, s.devices})
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".tmp", b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(s.path+".tmp", s.path)
}

func (s *Service) saveOrLog() {
	if err := s.save(); err != nil {
		log.Printf("backups: %v", err)
	}
}

// Run follows the schedule until ctx ends; work that has begun is cut short then.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(checking)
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

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// planOf: the device's own plan, its site's, or the one for all.
func (s *Service) planOf(d inventory.Device) Plan {
	best := s.plans[0]
	for _, p := range s.plans {
		if p.Scope == "device" && p.DeviceID == d.ID {
			return p
		}
		if p.Scope == "site" && p.Site == d.Site {
			best = p
		}
	}
	return best
}

// keeps: there is something to back up. The settings of a device behind a controller are kept there.
// A device nobody has talked to yet gets the benefit of the doubt.
func (s *Service) keeps(d inventory.Device) bool {
	if d.Parent != "" {
		return false
	}
	caps := s.Monitor.Last(d.ID).Caps
	return len(caps) == 0 || slices.ContainsFunc(caps, func(c string) bool { return c == "backup" || c == "export" || c == "settings" })
}

// gives: the device has something of what the plan keeps. A UniFi controller has files, but no versions.
func (s *Service) gives(d inventory.Device, p Plan) bool {
	caps := s.Monitor.Last(d.ID).Caps
	return len(caps) == 0 || p.Files && slices.Contains(caps, "backup") ||
		p.Versions && (slices.Contains(caps, "export") || slices.Contains(caps, "settings"))
}

func (s *Service) stateOf(id string) *state {
	st := s.devices[id]
	if st == nil {
		st = &state{}
		s.devices[id] = st
	}
	return st
}

func (s *Service) busy(id string) bool {
	return s.running[id] != nil || slices.ContainsFunc(s.queue, func(j job) bool { return j.device == id })
}

// tick notices what is due, queues what can be done and starts it.
func (s *Service) tick(ctx context.Context) {
	now := s.now()
	type trouble struct {
		id, text string
		since    time.Time
	}
	var said []trouble
	dirty := false
	s.mu.Lock()
	for _, d := range s.Store.List() {
		if !s.keeps(d) {
			continue
		}
		p, st := s.planOf(d), s.stateOf(d.ID)
		if !p.works() || !s.gives(d, p) {
			if !st.Due.IsZero() {
				st.Due, st.Error, st.Fails, st.Next, dirty = time.Time{}, "", 0, time.Time{}, true
				said = append(said, trouble{id: d.ID})
			}
			continue
		}
		if slot := p.slot(now); st.Due.IsZero() && slot.After(p.Changed) && slot.After(d.CreatedAt) && slot.After(st.LastOK) {
			st.Due, dirty = now, true
		}
		if st.Due.IsZero() || s.busy(d.ID) {
			continue
		}
		online := s.answer(d.ID) == model.StateOnline
		if st.Error != "" {
			said = append(said, trouble{d.ID, "Backup failed: " + st.Error, st.Due})
		} else if !online {
			said = append(said, trouble{d.ID, "Backup is waiting for the device to answer", st.Due})
		}
		if online && !now.Before(st.Next) {
			s.queue = append(s.queue, job{device: d.ID})
		}
	}
	for len(s.queue) > 0 && len(s.running) < atOnce && ctx.Err() == nil {
		j := s.queue[0]
		s.queue = s.queue[1:]
		jctx, cancel := context.WithCancel(ctx)
		s.running[j.device] = cancel
		s.wg.Go(func() {
			defer cancel()
			s.work(jctx, j)
			s.poke()
		})
	}
	if dirty {
		s.saveOrLog()
	}
	s.mu.Unlock()
	for _, t := range said {
		s.Alerts.Trouble(t.id, alerts.KindBackup, t.text, t.since.UTC())
	}
}

// work makes the backup of one device.
func (s *Service) work(ctx context.Context, j job) {
	id := j.device
	d, err := s.Store.Get(id)
	s.mu.Lock()
	if err != nil { // removed meanwhile
		delete(s.running, id)
		s.mu.Unlock()
		return
	}
	p, st, folder, sealed := s.planOf(d), *s.stateOf(id), s.folder, s.password
	s.mu.Unlock()
	if j.full || !p.works() { // asked for by hand where nothing is planned
		p.Files, p.Versions = true, true
	}

	var problems []string
	away := false
	fail := func(err error) {
		text := driver.Describe(err)
		if errors.Is(err, context.DeadlineExceeded) {
			text = "The device took too long to answer"
		}
		if c := driver.Classify(err); c == model.StateOffline || c == model.StateAuthFailed {
			away = true // no use in asking for more
		}
		if !slices.Contains(problems, text) {
			problems = append(problems, text)
		}
	}
	sess, err := s.Monitor.Session(id)
	if err != nil {
		fail(err)
		away = true
	}
	facts := model.Facts{}
	if f := s.Monitor.Last(id).Facts; f != nil {
		facts = *f
	}
	// After a failure only what is missing is done again.
	has := func(last time.Time) bool { return !j.manual && !st.Due.IsZero() && !last.Before(st.Due) }

	did, fileOK, versionOK, noFiles := false, false, false, st.NoFiles
	b, canFile := sess.(driver.Backupper)
	if canFile && p.Files && !away && (noFiles == "" || noFiles != facts.Firmware) {
		noFiles = ""
		fileOK, err = s.makeFile(ctx, b, d, facts, sealed, folder, p.KeepFiles, has(st.LastFile))
		if errors.Is(err, driver.ErrUnsupported) {
			noFiles = facts.Firmware
		} else if did = true; err != nil {
			fail(err)
		}
	}
	changed := ""
	if p.Versions && !away {
		if has(st.LastVersion) {
			did = true
		} else if changed, err = s.makeVersion(ctx, sess, d, facts, p.KeepVersions); !errors.Is(err, driver.ErrUnsupported) {
			did, versionOK = true, err == nil
			if err != nil {
				fail(err)
			}
		}
	}
	if !did && !away {
		fail(errors.New("this device cannot give what the plan asks for"))
	}

	now := s.now()
	s.mu.Lock()
	delete(s.running, id)
	x := s.devices[id]
	if x == nil || ctx.Err() != nil { // removed, or the app is closing: it goes on next time
		s.mu.Unlock()
		return
	}
	x.LastTry, x.NoFiles = now, noFiles
	if fileOK {
		x.LastFile = now
	}
	if versionOK {
		x.LastVersion = now
	}
	if changed != "" {
		x.Changed, x.Change = now, changed
	}
	x.Error = strings.Join(problems, "; ")
	if x.Error == "" {
		x.LastOK, x.Due, x.Next, x.Fails = now, time.Time{}, time.Time{}, 0
	} else {
		x.Next = now.Add(pauses[min(x.Fails, len(pauses)-1)])
		x.Fails++
	}
	due, text := x.Due, x.Error
	s.saveOrLog()
	if j.done != nil {
		var err error
		if text != "" {
			err = errors.New(text)
		}
		j.done <- err
	}
	s.mu.Unlock()

	if text == "" {
		s.Alerts.Trouble(id, alerts.KindBackup, "", time.Time{})
	} else {
		log.Printf("backup of %s: %s", d.Name, text)
		if !due.IsZero() { // one asked for by hand is told on the page
			s.Alerts.Trouble(id, alerts.KindBackup, "Backup failed: "+text, due.UTC())
		}
	}
	if changed != "" {
		s.Alerts.Event(id, alerts.KindChange, "Configuration changed: "+changed)
	}
}

// makeFile keeps a new backup file, and its copy in the folder. have: the file is here already, only
// the copy may be missing.
func (s *Service) makeFile(ctx context.Context, b driver.Backupper, d inventory.Device, facts model.Facts, sealed, folder string, keep int, have bool) (made bool, err error) {
	var m File
	if have {
		list := s.files.list(d.ID)
		if len(list) == 0 || list[0].Copy != "" || folder == "" {
			return false, nil
		}
		m = list[0]
	} else {
		password := ""
		if sealed != "" {
			if password, err = s.Box.Unseal(sealed, passwordBind); err != nil {
				return false, err
			}
		}
		bctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		f, err := b.Backup(bctx, password)
		if err != nil {
			return false, err
		}
		if _, plain := b.(driver.PlainBackupper); plain {
			password = "" // none is needed to open it
		}
		if len(f.Data) == 0 {
			return false, errors.New("the device gave an empty backup")
		}
		now := s.now()
		m = File{Taken: now.UTC(), Name: FileName(facts.Model, d.Name, now, strings.TrimPrefix(f.Name, "backup")), Firmware: facts.Firmware}
		if m, err = s.files.save(d.ID, m, f.Data, password); err != nil {
			return false, err
		}
		made = true
	}
	if folder != "" {
		if err := s.copyOut(d, m, folder); err != nil {
			err = fmt.Errorf("the copy was not written to the folder for copies: %w", bare(err))
			return made, errors.Join(err, s.files.prune(d.ID, keep))
		}
	}
	return made, s.files.prune(d.ID, keep)
}

// bare drops the path from a file error: it is long, and said already.
func bare(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func (s *Service) copyOut(d inventory.Device, m File, folder string) error {
	_, data, _, err := s.files.get(d.ID, m.ID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(folder); err != nil { // a drive that is not there must not become a folder
		return err
	}
	name := cleanName(d.Name)
	if name == "" {
		name = d.ID
	}
	dir := filepath.Join(folder, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	to := filepath.Join(dir, m.Name)
	if _, err := os.Stat(to); err == nil { // a namesake, or the second one this minute
		to = filepath.Join(dir, m.ID+"_"+m.Name)
	}
	if err := os.WriteFile(to+".tmp", data, 0o600); err != nil {
		return err
	}
	if err := safefile.Rename(to+".tmp", to); err != nil {
		return err
	}
	s.sweep()
	return s.files.setCopy(d.ID, m.ID, to)
}

// sweep deletes the copies that could not be reached when their backups went.
func (s *Service) sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.left); n > 0 {
		if s.left = slices.DeleteFunc(s.left, dropCopy); len(s.left) != n {
			s.saveOrLog()
		}
	}
}

// makeVersion keeps the configuration when it is new, and says what changed since the one before.
func (s *Service) makeVersion(ctx context.Context, sess driver.Session, d inventory.Device, facts model.Facts, keep int) (changed string, err error) {
	switch dev := sess.(type) {
	case driver.ConfigExporter:
		ectx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		text, ext, err := dev.ExportConfig(ectx)
		if err != nil {
			return "", err
		}
		m, same, err := s.Configs.SaveScheduled(d.ID, text, ext, facts.Firmware, s.now())
		if err != nil {
			return "", err
		}
		if !same && !m.First {
			var parts []string
			if m.Added > 0 {
				parts = append(parts, fmt.Sprintf("%d added", m.Added))
			}
			if m.Removed > 0 {
				parts = append(parts, fmt.Sprintf("%d removed", m.Removed))
			}
			if changed = strings.Join(parts, ", "); changed == "" {
				changed = "order of commands"
			}
		}
		return changed, s.Configs.Prune(d.ID, keep)
	case driver.Configurable:
		m, same, err := s.Snaps.TakeScheduled(ctx, d.ID, snapshots.Label{Name: d.Name, Address: d.Host})
		if err != nil {
			return "", err
		}
		if !same && m.Changes != nil {
			if changed = fmt.Sprintf("%d settings", *m.Changes); *m.Changes == 1 {
				changed = "1 setting"
			}
		}
		return changed, s.Snaps.Prune(d.ID, keep)
	}
	return "", driver.ErrUnsupported
}
