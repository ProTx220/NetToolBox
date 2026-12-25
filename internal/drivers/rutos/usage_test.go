package rutos

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"nettoolbox/internal/model"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestUsagePath(t *testing.T) {
	for src, want := range map[string]string{
		"":                "/api/data_usage/week/status",
		"modem/1-1":       "/api/data_usage/week/modem/1-1/status",
		"modem/1-1/sim/2": "/api/data_usage/week/modem/1-1/sim/2/status",
	} {
		if got, err := usagePath(src, model.UsageWeek); err != nil || got != want {
			t.Errorf("%q: %q %v", src, got, err)
		}
	}
	for _, src := range []string{"modem/../system", "modem/1/sim/x", "x", "modem/"} {
		if _, err := usagePath(src, model.UsageWeek); err == nil {
			t.Errorf("%q is taken", src)
		}
	}
	if _, err := usagePath("", "year"); err == nil {
		t.Error("a period that does not exist")
	}
}

func TestParseUsage(t *testing.T) {
	brief := func(list []model.UsagePoint) string {
		var out []string
		for _, p := range list {
			out = append(out, fmt.Sprintf("%d:%g/%g", p.Time.Unix(), p.Rx, p.Tx))
		}
		return strings.Join(out, " ")
	}
	got := brief(parseUsage(decode(t, `[[1700003600, 20, 2], [1700000000, 10, 1], ["x", 1, 1], [1700007200000, "30", 3]]`)))
	if got != "1700000000:10/1 1700003600:20/2 1700007200:30/3" {
		t.Errorf("rows: %s", got)
	}
	got = brief(parseUsage(decode(t, `{"interval":"day","usage":[{"time":1700000000,"rx":5,"tx":6}]}`)))
	if got != "1700000000:5/6" {
		t.Errorf("wrapped: %s", got)
	}
	if len(parseUsage(decode(t, `[]`))) != 0 || parseUsage(nil) == nil {
		t.Error("empty")
	}
}

func TestParseLimits(t *testing.T) {
	v := decode(t, `[
		{"id":"1","interface":"mob1s1a1","data_limit":1073741824,"data_used":"52428800","due_reset_time":1700000000,"data_warning_enabled":"1","data_warning_limit":900000000,"enabled":"1"},
		{"id":"2","interface":"mob1s2a1","data_limit":0,"data_used":"0","enabled":"0"},
		{"id":"3","interface":"wan","data_limit":5000,"data_used":"10","enabled":"0"}]`)
	l := parseLimits(v)
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	if a := l[0]; a.Label != "SIM 1" || !a.Enabled || a.Limit != 1<<30 || a.Used != 50<<20 || a.Warn != 9e8 || a.ResetsAt == nil || a.ResetsAt.Unix() != 1700000000 {
		t.Errorf("%+v", a)
	}
	if b := l[1]; b.Label != "wan" || b.Enabled || b.Warn != 0 || b.ResetsAt != nil {
		t.Errorf("%+v", b)
	}
	two := parseLimits(decode(t, `[{"interface":"mob1s1a1","data_limit":1},{"interface":"mob2s1a1","data_limit":1}]`))
	if two[1].Label != "Modem 2 · SIM 1" {
		t.Errorf("%+v", two)
	}
}
