package rutos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

const epDataLimits = "/api/data_limit/status"

var _ driver.UsageReader = (*session)(nil)

// RutOS counts mobile data: in all, per modem and per SIM card.
var usageSource = regexp.MustCompile(`^(modem/[A-Za-z0-9._-]{1,32}(/sim/[1-9])?)?$`)

func usagePath(source string, p model.UsagePeriod) (string, error) {
	if !p.Valid() || !usageSource.MatchString(source) {
		return "", &config.WriteError{Message: "No such data usage source"}
	}
	if source != "" {
		source += "/"
	}
	return "/api/data_usage/" + string(p) + "/" + source + "status", nil
}

func (s *session) UsageSources(ctx context.Context) ([]model.UsageSource, error) {
	modems, err := s.Modems(ctx)
	if err != nil && !errors.Is(err, driver.ErrUnsupported) {
		return nil, err
	}
	modems = slices.DeleteFunc(modems, func(m model.Modem) bool { return !usageSource.MatchString("modem/" + m.ID) })
	// A SIM slot the device does not have answers with an error: ask which ones it has.
	const slots = 2
	has := make([]bool, len(modems)*slots)
	var wg sync.WaitGroup
	for i, m := range modems {
		for n := range slots {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p, _ := usagePath(fmt.Sprintf("modem/%s/sim/%d", m.ID, n+1), model.UsageDay)
				has[i*slots+n] = s.c.do(ctx, http.MethodGet, p, nil, nil) == nil
			}()
		}
	}
	wg.Wait()

	out := []model.UsageSource{{ID: "", Label: "All mobile data"}}
	for i, m := range modems {
		id, name := "modem/"+m.ID, m.Name
		switch {
		case len(modems) == 1:
			name = "Modem"
		case name == "":
			name = "Modem " + m.ID
		}
		out = append(out, model.UsageSource{ID: id, Label: name})
		for n := range slots {
			if has[i*slots+n] {
				out = append(out, model.UsageSource{ID: fmt.Sprintf("%s/sim/%d", id, n+1), Label: fmt.Sprintf("SIM %d", n+1), Of: id})
			}
		}
	}
	return out, nil
}

func (s *session) Usage(ctx context.Context, source string, p model.UsagePeriod) ([]model.UsagePoint, error) {
	path, err := usagePath(source, p)
	if err != nil {
		return nil, err
	}
	var v any
	if err := s.c.do(ctx, http.MethodGet, path, nil, &v); err != nil {
		return nil, settingsError(err)
	}
	return parseUsage(v), nil
}

// parseUsage reads [[time, rx, tx], ...]; newer firmware wraps it as {"usage": [...]}.
func parseUsage(v any) []model.UsagePoint {
	if u := at(v, "usage"); u != nil {
		v = u
	}
	out := []model.UsagePoint{}
	for _, e := range anyList(v) {
		var t, rx, tx float64
		var ok1, ok2, ok3 bool
		if row := anyList(e); len(row) >= 3 {
			t, ok1 = num(row[0])
			rx, ok2 = num(row[1])
			tx, ok3 = num(row[2])
		} else {
			t, ok1 = num(firstOf(e, "time", "timestamp", "date"))
			rx, ok2 = num(firstOf(e, "rx", "received", "rx_bytes"))
			tx, ok3 = num(firstOf(e, "tx", "sent", "tx_bytes"))
		}
		if !ok1 || t <= 0 || !ok2 && !ok3 {
			continue
		}
		if t > 1e11 { // milliseconds
			t /= 1000
		}
		out = append(out, model.UsagePoint{Time: time.Unix(int64(t), 0).UTC(), Rx: max(rx, 0), Tx: max(tx, 0)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func (s *session) UsageLimits(ctx context.Context) ([]model.UsageLimit, error) {
	var v any
	err := s.c.do(ctx, http.MethodGet, epDataLimits, nil, &v)
	if err != nil {
		if err = settingsError(err); errors.Is(err, config.ErrNotInstalled) {
			return []model.UsageLimit{}, nil
		}
		return nil, err
	}
	return parseLimits(v), nil
}

var mobileIface = regexp.MustCompile(`^mob(\d+)s(\d+)a\d+$`)

func parseLimits(v any) []model.UsageLimit {
	list := anyList(v)
	if list == nil && v != nil {
		list = []any{v}
	}
	modems := map[string]bool{}
	for _, e := range list {
		if m := mobileIface.FindStringSubmatch(text(at(e, "interface"))); m != nil {
			modems[m[1]] = true
		}
	}
	out := []model.UsageLimit{}
	for _, e := range list {
		iface := text(at(e, "interface"))
		l := model.UsageLimit{Label: iface, Enabled: flag(e, "enabled")}
		if m := mobileIface.FindStringSubmatch(iface); m != nil {
			l.Label = "SIM " + m[2]
			if len(modems) > 1 {
				l.Label = "Modem " + m[1] + " · " + l.Label
			}
		}
		l.Limit, _ = num(at(e, "data_limit"))
		l.Used, _ = num(at(e, "data_used"))
		if flag(e, "data_warning_enabled") {
			l.Warn, _ = num(at(e, "data_warning_limit"))
		}
		if t, ok := num(at(e, "due_reset_time")); ok && t > 0 {
			r := time.Unix(int64(t), 0).UTC()
			l.ResetsAt = &r
		}
		if l.Label == "" || l.Limit <= 0 {
			continue
		}
		out = append(out, l)
	}
	return out
}
