package backups

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

// DeviceState is what the page shows about a device.
type DeviceState struct {
	ID      string    `json:"id"`
	Plan    string    `json:"plan"`          // id of the plan it follows
	Next    time.Time `json:"next,omitzero"` // absent: nothing is planned
	LastOK  time.Time `json:"lastOk,omitzero"`
	Status  string    `json:"status"` // "", queued, running, waiting (for the device), failed
	Error   string    `json:"error,omitempty"`
	Retry   time.Time `json:"retry,omitzero"`
	Changed time.Time `json:"changed,omitzero"`
	Change  string    `json:"change,omitempty"`
	NoFiles bool      `json:"noFiles,omitempty"`
	Files   int       `json:"files"`
	Size    int64     `json:"size"`
}

type Overview struct {
	Plans    []Plan        `json:"plans"`
	Settings Settings      `json:"settings"`
	Devices  []DeviceState `json:"devices"`
	Now      time.Time     `json:"now"` // in the zone the plans are in
}

func (s *Service) Overview() Overview {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	o := Overview{Plans: slices.Clone(s.plans), Settings: Settings{Folder: s.folder, PasswordSet: s.password != ""},
		Devices: []DeviceState{}, Now: now.Truncate(time.Second)}
	for _, d := range s.Store.List() {
		if !s.keeps(d) {
			continue
		}
		p, st := s.planOf(d), state{}
		if x := s.devices[d.ID]; x != nil {
			st = *x
		}
		v := DeviceState{ID: d.ID, Plan: p.ID, LastOK: st.LastOK, Error: st.Error, Changed: st.Changed, Change: st.Change, NoFiles: st.NoFiles != ""}
		if p.works() {
			v.Next = p.next(now)
		}
		switch {
		case s.running[d.ID] != nil:
			v.Status = "running"
		case s.busy(d.ID):
			v.Status = "queued"
		case !st.Due.IsZero() && s.answer(d.ID) != model.StateOnline:
			v.Status = "waiting"
		case st.Error != "":
			v.Status = "failed"
			if !st.Due.IsZero() {
				v.Retry = st.Next
			}
		case !st.Due.IsZero() && now.Before(st.Next): // put off (Stop)
			v.Next = st.Next
		case !st.Due.IsZero(): // the clock takes it in a moment
			v.Status = "queued"
		}
		for _, f := range s.files.list(d.ID) {
			v.Files++
			v.Size += int64(f.Size)
		}
		o.Devices = append(o.Devices, v)
	}
	return o
}

// SetPlan makes or changes the plan of a site, a device or all.
func (s *Service) SetPlan(p Plan) (Plan, error) {
	switch p.Scope {
	case "all":
		p.Site, p.DeviceID = "", ""
	case "site":
		p.DeviceID = ""
		if p.Site = strings.TrimSpace(p.Site); p.Site == "" {
			return p, errors.New("choose a site")
		}
	case "device":
		p.Site = ""
		if _, err := s.Store.Get(p.DeviceID); err != nil {
			return p, err
		}
	default:
		return p, errors.New("choose what the plan is for")
	}
	t, err := time.Parse("15:04", p.At)
	switch {
	case err != nil:
		return p, errors.New("the time has to look like 03:00")
	case p.On && !p.Files && !p.Versions:
		return p, errors.New("choose what to keep")
	case p.KeepFiles < 1 || p.KeepFiles > 1000 || p.KeepVersions < 1 || p.KeepVersions > 1000:
		return p, errors.New("between 1 and 1000 can be kept")
	case p.Weekday < 0 || p.Weekday > 6:
		return p, errors.New("no such day")
	}
	p.At, p.Changed = t.Format("15:04"), s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.plans
	s.plans = slices.Clone(old)
	i := slices.IndexFunc(old, func(o Plan) bool { return o.Scope == p.Scope && o.Site == p.Site && o.DeviceID == p.DeviceID })
	if i >= 0 {
		o := old[i]
		p.ID = o.ID
		if o.On && p.On && o.At == p.At && o.Weekly == p.Weekly && o.Weekday == p.Weekday {
			p.Changed = o.Changed // the times are the same, so nothing starts over
		}
		s.plans[i] = p
	} else {
		b := make([]byte, 6)
		rand.Read(b)
		p.ID = hex.EncodeToString(b)
		s.plans = append(s.plans, p)
	}
	if err := s.save(); err != nil {
		s.plans = old
		return p, err
	}
	s.poke()
	return p, nil
}

// RemovePlan: its devices go back to the plan above.
func (s *Service) RemovePlan(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.plans, func(p Plan) bool { return p.ID == id })
	if i < 0 || s.plans[i].Scope == "all" {
		return ErrNotFound
	}
	old := s.plans
	s.plans = slices.Delete(slices.Clone(old), i, i+1)
	if err := s.save(); err != nil {
		s.plans = old
		return err
	}
	s.poke()
	return nil
}

// SetSettings: a nil password keeps the one that is set, an empty one removes it.
func (s *Service) SetSettings(folder string, password *string) error {
	if folder = strings.TrimSpace(folder); folder != "" {
		if !filepath.IsAbs(folder) {
			return errors.New("give the whole path of the folder")
		}
		folder = filepath.Clean(folder)
		if st, err := os.Stat(folder); err != nil || !st.IsDir() {
			return errors.New("there is no such folder on the computer NetToolBox runs on")
		}
		f, err := os.CreateTemp(folder, ".nettoolbox-*")
		if err != nil {
			return errors.New("NetToolBox may not write into this folder")
		}
		f.Close()
		os.Remove(f.Name())
	}
	sealed := ""
	if password != nil && *password != "" {
		if strings.ContainsAny(*password, "\r\n") {
			return errors.New("the password has to be one line")
		}
		var err error
		if sealed, err = s.Box.Seal(*password, passwordBind); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	oldFolder, oldPassword := s.folder, s.password
	s.folder = folder
	if password != nil {
		s.password = sealed
	}
	if err := s.save(); err != nil {
		s.folder, s.password = oldFolder, oldPassword
		return err
	}
	return nil
}

// Start queues backups now; no ids means every device that has a plan. It says how many were queued.
func (s *Service) Start(ids []string) (int, error) {
	var list []inventory.Device
	for _, id := range ids {
		d, err := s.Store.Get(id)
		if err != nil {
			return 0, err
		}
		list = append(list, d)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) == 0 {
		for _, d := range s.Store.List() {
			if s.planOf(d).works() && s.keeps(d) {
				list = append(list, d)
			}
		}
	}
	n := 0
	for _, d := range list {
		if !s.busy(d.ID) {
			s.stateOf(d.ID)
			s.queue = append(s.queue, job{device: d.ID, manual: true})
			n++
		}
	}
	s.poke()
	return n, nil
}

// Make backs a device up now, file and configuration whatever its plan keeps, and waits for the end.
func (s *Service) Make(ctx context.Context, id string) error {
	if _, err := s.Store.Get(id); err != nil {
		return err
	}
	done := make(chan error, 1)
	for asked := false; ; {
		s.mu.Lock()
		busy := s.busy(id)
		if !asked && !busy { // one that is under way may have begun before what the caller cares for
			s.stateOf(id)
			s.queue = append(s.queue, job{device: id, manual: true, full: true, done: done})
			asked, busy = true, true
			s.poke()
		}
		s.mu.Unlock()
		select {
		case err := <-done:
			return err
		default:
		}
		if !busy { // taken out of the queue, or the device was removed
			return errors.New("the backup was stopped before it was made")
		}
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Stop empties the queue; what is being read is finished. Scheduled work that is left waits an hour.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = nil
	later := s.now().Add(time.Hour)
	for id, st := range s.devices {
		if !st.Due.IsZero() && s.running[id] == nil && st.Next.Before(later) {
			st.Next = later
		}
	}
	s.saveOrLog()
}

func (s *Service) Files(device string) []File {
	if l := s.files.list(device); l != nil {
		return l
	}
	return []File{}
}

// File gives a backup and the password it is encrypted with.
func (s *Service) File(device, id string) (File, []byte, string, error) {
	return s.files.get(device, id)
}

func (s *Service) RemoveFile(device, id string) error { return s.files.remove(device, id) }

// Forget drops everything about a removed device. Copies outside stay.
func (s *Service) Forget(id string) error {
	s.mu.Lock()
	if stop := s.running[id]; stop != nil {
		stop()
	}
	s.queue = slices.DeleteFunc(s.queue, func(j job) bool { return j.device == id })
	delete(s.devices, id)
	s.plans = slices.DeleteFunc(slices.Clone(s.plans), func(p Plan) bool { return p.Scope == "device" && p.DeviceID == id })
	err := s.save()
	s.mu.Unlock()
	return errors.Join(err, s.files.forget(id))
}
