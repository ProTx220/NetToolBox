package rutos

import (
	"encoding/json"
	"testing"

	"nettoolbox/internal/model"
)

func TestSpeedPhase(t *testing.T) {
	for _, c := range []struct {
		state    string
		down, up float64
		want     model.SpeedPhase
	}{
		{"", 0, 0, model.SpeedIdle}, {"connecting", 0, 0, model.SpeedConnecting}, {"DOWNLOADING", 1, 0, model.SpeedDownload},
		{"Uploading", 9, 1, model.SpeedUpload}, {"sending", 9, 1, model.SpeedUpload}, {"finished", 9, 1, model.SpeedDone},
		{"Error: no route", 0, 0, model.SpeedFailed}, {"COULDNT_RESOLVE_HOST", 0, 0, model.SpeedFailed}, {"timeout", 0, 0, model.SpeedFailed},
	} {
		if got := speedPhase(model.SpeedStatus{Text: c.state, DownBytes: c.down, UpBytes: c.up}); got != c.want {
			t.Errorf("%q: %s, want %s", c.state, got, c.want)
		}
	}
}

func TestSpeedServers(t *testing.T) {
	selected := func(raw string) string {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		for _, s := range parseSpeedServers(v) {
			if s.Selected {
				return s.URL
			}
		}
		return ""
	}
	if got := selected(`[{"url":"a","distance":12},{"url":"b","distance":3},{"url":"c","distance":5}]`); got != "b" {
		t.Errorf("nearest: %q", got)
	}
	if got := selected(`[{"url":"b","distance":3},{"url":"c","distance":90,"preferred":1},{"url":"d","distance":1}]`); got != "c" {
		t.Errorf("preferred: %q", got)
	}
	if got := selected(`[]`); got != "" {
		t.Errorf("none: %q", got)
	}
}

func TestToolTarget(t *testing.T) {
	for _, c := range []struct {
		host string
		ipv6 bool
		want string
	}{{"example.com", false, "ipv4"}, {"example.com", true, "ipv6"}, {"2001:db8::1", false, "ipv6"}, {"192.0.2.1", true, "ipv4"}} {
		if got := target(c.host, c.ipv6)["proto"]; got != c.want {
			t.Errorf("%s: %v", c.host, got)
		}
	}
}
