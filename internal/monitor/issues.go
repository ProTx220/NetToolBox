package monitor

import (
	"fmt"
	"time"

	"nettoolbox/internal/model"
)

// What needs attention on a device. A measured value counts only after it stayed over its limit for
// issueHold (a router is busy for a moment now and then), and is over only when it went back well
// below it, so a value around the limit does not flap.

const issueHold = time.Minute

// Limits are the values beyond which a device needs attention. The user sets them with the alert rules.
type Limits struct {
	RSRP   float64 // dBm, lower is worse
	CPU    float64 // %
	Load   float64 // 1-minute load average per CPU core
	Memory float64 // %
}

func DefaultLimits() Limits { return Limits{RSRP: -110, CPU: 90, Load: 3, Memory: 90} }

type limit struct {
	kind    string
	text    func(v float64) string
	measure func(s *model.Snapshot) *float64
	bounds  func(l Limits) (enter, leave func(v float64) bool)
}

func above(high, ok float64) (enter, leave func(float64) bool) {
	return func(v float64) bool { return v > high }, func(v float64) bool { return v < ok }
}

var limits = []limit{
	{kind: "signal", text: func(v float64) string { return fmt.Sprintf("Weak signal, RSRP %.0f dBm", v) },
		measure: func(s *model.Snapshot) *float64 { // the best of the modems: a spare one may have no signal
			var best *float64
			for _, m := range s.Modems {
				if m.RSRP != nil && (best == nil || *m.RSRP > *best) {
					best = m.RSRP
				}
			}
			return best
		},
		bounds: func(l Limits) (enter, leave func(float64) bool) {
			return func(v float64) bool { return v < l.RSRP }, func(v float64) bool { return v >= l.RSRP+3 }
		}},
	{kind: "cpu", text: func(v float64) string { return fmt.Sprintf("CPU %.0f%% busy", v) },
		measure: func(s *model.Snapshot) *float64 { return s.Health.CPUPct },
		bounds:  func(l Limits) (enter, leave func(float64) bool) { return above(l.CPU, l.CPU-15) }},
	{kind: "load", text: func(v float64) string { return fmt.Sprintf("High load, %.1f per CPU core", v) },
		measure: func(s *model.Snapshot) *float64 {
			if s.Health.Load1 == nil {
				return nil
			}
			cores := 1
			if s.Facts != nil && s.Facts.CPUCount > 1 {
				cores = s.Facts.CPUCount
			}
			return model.F(*s.Health.Load1 / float64(cores))
		},
		bounds: func(l Limits) (enter, leave func(float64) bool) { return above(l.Load, l.Load*0.8) }},
	{kind: "memory", text: func(v float64) string { return fmt.Sprintf("Memory %.0f%% used", v) },
		measure: func(s *model.Snapshot) *float64 { return s.Health.MemPct },
		bounds:  func(l Limits) (enter, leave func(float64) bool) { return above(l.Memory, l.Memory-5) }},
}

type overLimit struct {
	since  time.Time
	raised bool
}

// watchdog remembers which limits a device is over. It belongs to one device.
type watchdog map[string]*overLimit

func (w watchdog) check(s *model.Snapshot, lim Limits, now time.Time) []model.Issue {
	switch s.State {
	case model.StateOffline:
		return []model.Issue{{Kind: "offline", Level: model.LevelFault, Text: "Not answering", Since: s.Since}}
	case model.StateAuthFailed:
		return []model.Issue{{Kind: "login", Level: model.LevelWarn, Text: "Login refused", Since: s.Since}}
	case model.StateError:
		return []model.Issue{{Kind: "error", Level: model.LevelWarn, Text: "Answers with an error", Since: s.Since}}
	}
	if s.State != model.StateOnline || s.Health == nil {
		return nil
	}
	var out []model.Issue
	for _, l := range limits {
		v := l.measure(s)
		enter, leave := l.bounds(lim)
		o := w[l.kind]
		switch {
		case v == nil:
			delete(w, l.kind)
			continue
		case o == nil && enter(*v):
			o = &overLimit{since: now}
			w[l.kind] = o
		case o != nil && (leave(*v) || !o.raised && !enter(*v)):
			delete(w, l.kind)
			continue
		case o == nil:
			continue
		}
		if !o.raised && now.Sub(o.since) >= issueHold {
			o.raised = true
		}
		if o.raised {
			out = append(out, model.Issue{Kind: l.kind, Level: model.LevelWarn, Text: l.text(*v), Since: o.since})
		}
	}
	return out
}

// missed: nothing was measured, so a value has not "stayed" over its limit.
func (w watchdog) missed() {
	for k, o := range w {
		if !o.raised {
			delete(w, k)
		}
	}
}
