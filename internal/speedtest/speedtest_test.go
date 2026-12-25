package speedtest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

type session = driver.Session

type fake struct {
	session
	mu     sync.Mutex
	states []any // model.SpeedStatus or error; the last one stays
	start  error
}

func (f *fake) Session(id string) (driver.Session, error) { return f, nil }
func (f *fake) SpeedServers(context.Context, string) ([]model.SpeedServer, error) {
	return nil, nil
}
func (f *fake) SpeedStart(context.Context, string) error { return f.start }
func (f *fake) SpeedStatus(context.Context) (model.SpeedStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.states[0]
	if len(f.states) > 1 {
		f.states = f.states[1:]
	}
	if err, ok := v.(error); ok {
		return model.SpeedStatus{}, err
	}
	return v.(model.SpeedStatus), nil
}

func service(t *testing.T, dir string, f *fake) *Service {
	t.Helper()
	s, err := New(dir, f)
	if err != nil {
		t.Fatal(err)
	}
	s.every, s.startIn, s.limit = time.Millisecond, 50*time.Millisecond, 2*time.Second
	return s
}

func wait(t *testing.T, s *Service) State {
	t.Helper()
	for range 2000 {
		if st := s.State("d"); st.Job != nil && !st.Job.Running {
			return st
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("still running")
	return State{}
}

func st(p model.SpeedPhase, down, up float64) model.SpeedStatus {
	return model.SpeedStatus{Phase: p, DownBps: down, UpBps: up, Text: string(p)}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	before := st(model.SpeedDone, 9, 9) // of an earlier test: must not be taken for this one
	f := &fake{states: []any{before, before, before, st(model.SpeedConnecting, 0, 0), st(model.SpeedDownload, 40, 0),
		errors.New("timed out"), st(model.SpeedDownload, 50, 0), st(model.SpeedUpload, 50, 10), st(model.SpeedDone, 51, 12)}}
	s := service(t, dir, f)
	if err := s.Start(context.Background(), "d", "http://x", "X"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background(), "d", "", ""); !errors.Is(err, ErrBusy) {
		t.Errorf("second start: %v", err)
	}
	got := wait(t, s)
	if got.Job.Error != "" || len(got.Results) != 1 || len(got.Job.Samples) != 3 {
		t.Fatalf("%+v", got)
	}
	if r := got.Results[0]; r.DownBps != 51 || r.UpBps != 12 || r.Server != "X" || r.Time.IsZero() {
		t.Errorf("%+v", r)
	}

	again := service(t, dir, f)
	if len(again.State("d").Results) != 1 {
		t.Error("results are not kept")
	}
	if err := again.Forget("d"); err != nil || len(service(t, dir, f).State("d").Results) != 0 {
		t.Error("results of a removed device are kept", err)
	}
}

func TestFailures(t *testing.T) {
	idle := st(model.SpeedIdle, 0, 0)
	for _, c := range []struct {
		states []any
		want   string
	}{
		{[]any{idle}, "did not start"},
		{[]any{idle, st(model.SpeedConnecting, 0, 0), st(model.SpeedFailed, 0, 0)}, "says “failed”"},
		{[]any{idle, st(model.SpeedConnecting, 0, 0), idle}, "without a result"},
	} {
		s := service(t, t.TempDir(), &fake{states: c.states})
		if err := s.Start(context.Background(), "d", "", ""); err != nil {
			t.Fatal(err)
		}
		if got := wait(t, s); !strings.Contains(got.Job.Error, c.want) || len(got.Results) != 0 {
			t.Errorf("%s: %+v", c.want, got.Job)
		}
	}

	// Refused: nothing is left running.
	f := &fake{states: []any{idle}, start: errors.New("no such server")}
	s := service(t, t.TempDir(), f)
	if err := s.Start(context.Background(), "d", "", ""); err == nil || s.State("d").Job != nil {
		t.Error("a refused test", err, s.State("d").Job)
	}
}

func TestForgetWhileRunning(t *testing.T) {
	f := &fake{states: []any{st(model.SpeedIdle, 0, 0), st(model.SpeedDownload, 5, 0)}}
	s := service(t, t.TempDir(), f)
	if err := s.Start(context.Background(), "d", "", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := s.Forget("d"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if got := s.State("d"); got.Job != nil || len(got.Results) != 0 {
		t.Errorf("%+v", got)
	}
}
