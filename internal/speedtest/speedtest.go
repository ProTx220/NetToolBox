// Package speedtest follows speed tests that devices run and keeps their results.
package speedtest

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
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
	"nettoolbox/internal/safefile"
)

const keep = 50 // results of one device

var ErrBusy = errors.New("a speed test is running on this device already")

// Sample is the speed at one moment, for the chart. The device tests one direction at a time.
type Sample struct {
	Time time.Time `json:"time"`
	Down *float64  `json:"down,omitempty"` // bit/s
	Up   *float64  `json:"up,omitempty"`
}

// Job is the running test of a device, or the last one.
type Job struct {
	Running bool              `json:"running"`
	Server  string            `json:"server"`
	Started time.Time         `json:"started"`
	Status  model.SpeedStatus `json:"status"`
	Samples []Sample          `json:"samples"`
	Error   string            `json:"error,omitempty"`
}

type State struct {
	Job     *Job                `json:"job"`
	Results []model.SpeedResult `json:"results"` // newest first
}

// Source gives the open session of a device (monitor.Manager).
type Source interface {
	Session(id string) (driver.Session, error)
}

type running struct {
	job    *Job
	cancel context.CancelFunc
}

type Service struct {
	path   string
	source Source

	// Pace of the polling; tests make it faster.
	every, startIn, limit time.Duration

	mu      sync.Mutex
	jobs    map[string]*running
	results map[string][]model.SpeedResult
}

func New(dataDir string, source Source) (*Service, error) {
	s := &Service{
		path: filepath.Join(dataDir, "speedtests.json"), source: source,
		every: 700 * time.Millisecond, startIn: 30 * time.Second, limit: 4 * time.Minute,
		jobs: map[string]*running{}, results: map[string][]model.SpeedResult{},
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Devices map[string][]model.SpeedResult `json:"devices"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if file.Devices != nil {
		s.results = file.Devices
	}
	return s, nil
}

func (s *Service) State(id string) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{Results: append([]model.SpeedResult{}, s.results[id]...)}
	if r := s.jobs[id]; r != nil {
		j := *r.job
		j.Samples = append([]Sample{}, j.Samples...)
		st.Job = &j
	}
	return st
}

// Start begins a test against a server ("" = the device picks one). name is what to call the server.
func (s *Service) Start(ctx context.Context, id, url, name string) error {
	sess, err := s.source.Session(id)
	if err != nil {
		return err
	}
	dev, ok := sess.(driver.SpeedTester)
	if !ok {
		return driver.ErrUnsupported
	}
	if name == "" {
		name = url
	}
	// Not tied to the request: the test goes on when the page that started it is closed.
	jobCtx, cancel := context.WithTimeout(context.Background(), s.limit)
	job := &Job{Running: true, Server: name, Started: time.Now().UTC(), Status: model.SpeedStatus{Phase: model.SpeedConnecting}}

	s.mu.Lock()
	before := s.jobs[id]
	if before != nil && before.job.Running {
		s.mu.Unlock()
		cancel()
		return ErrBusy
	}
	mine := &running{job: job, cancel: cancel}
	s.jobs[id] = mine
	s.mu.Unlock()

	// Until the device has begun, its status may still be about the test before.
	old, err := dev.SpeedStatus(ctx)
	if err == nil {
		err = dev.SpeedStart(ctx, url)
	}
	if err != nil {
		cancel()
		s.mu.Lock()
		if s.jobs[id] == mine {
			s.jobs[id] = before
			if before == nil {
				delete(s.jobs, id)
			}
		}
		s.mu.Unlock()
		return err
	}
	go func() {
		defer cancel()
		res, err := s.follow(jobCtx, dev, job, old)
		s.finish(id, mine, res, err)
	}()
	return nil
}

func (s *Service) follow(ctx context.Context, dev driver.SpeedTester, job *Job, old model.SpeedStatus) (*model.SpeedResult, error) {
	res := &model.SpeedResult{Server: job.Server}
	began := false
	t := time.NewTicker(s.every)
	defer t.Stop()
	var last error
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, ctx.Err()
			}
			if last != nil {
				return nil, fmt.Errorf("lost sight of the test: %w", last)
			}
			return nil, errors.New("the test did not finish in time")
		case <-t.C:
		}
		one, cancel := context.WithTimeout(ctx, 15*time.Second)
		st, err := dev.SpeedStatus(one)
		cancel()
		if err != nil {
			last = err // a full line can make the device hard to reach; the test goes on there
			continue
		}
		last = nil
		if !began {
			if st == old || st.Phase == model.SpeedIdle {
				if time.Since(job.Started) > s.startIn {
					return nil, errors.New("the device did not start the test")
				}
				continue
			}
			began = true
		}
		for _, v := range []struct {
			to   *float64
			from float64
		}{{&res.DownBps, st.DownBps}, {&res.UpBps, st.UpBps}, {&res.DownBytes, st.DownBytes}, {&res.UpBytes, st.UpBytes}} {
			if v.from > 0 {
				*v.to = v.from
			}
		}
		res.WAN, res.ISP, res.ExternalIP = st.WAN, st.ISP, st.ExternalIP

		s.mu.Lock()
		now := time.Now().UTC()
		switch {
		case st.Phase == model.SpeedDownload && st.DownBps > 0:
			job.Samples = append(job.Samples, Sample{Time: now, Down: &st.DownBps})
		case st.Phase == model.SpeedUpload && st.UpBps > 0:
			job.Samples = append(job.Samples, Sample{Time: now, Up: &st.UpBps})
		}
		job.Status = st
		job.Status.DownBps, job.Status.UpBps = res.DownBps, res.UpBps
		job.Status.DownBytes, job.Status.UpBytes = res.DownBytes, res.UpBytes
		s.mu.Unlock()

		switch st.Phase {
		case model.SpeedFailed:
			return nil, fmt.Errorf("the device says “%s”", st.Text)
		case model.SpeedDone, model.SpeedIdle:
			if res.DownBps == 0 && res.UpBps == 0 {
				return nil, errors.New("the test ended without a result")
			}
			res.Time = now
			return res, nil
		}
	}
}

func (s *Service) finish(id string, mine *running, res *model.SpeedResult, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine.job.Running = false
	if err != nil {
		mine.job.Error = driver.Describe(err)
		mine.job.Status.Phase = model.SpeedFailed
		return
	}
	mine.job.Status.Phase = model.SpeedDone
	if s.jobs[id] != mine {
		return // the device was removed meanwhile
	}
	s.results[id] = slices.Insert(s.results[id], 0, *res)
	if len(s.results[id]) > keep {
		s.results[id] = s.results[id][:keep]
	}
	if err := s.save(); err != nil {
		log.Printf("speed test results: %v", err)
	}
}

// Forget drops everything about a removed device.
func (s *Service) Forget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.jobs[id]; r != nil {
		r.cancel()
		delete(s.jobs, id)
	}
	if _, ok := s.results[id]; !ok {
		return nil
	}
	delete(s.results, id)
	return s.save()
}

func (s *Service) save() error {
	b, err := json.Marshal(map[string]any{"devices": s.results})
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(tmp, s.path)
}
