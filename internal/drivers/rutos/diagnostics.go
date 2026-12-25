package rutos

import (
	"context"
	"net/http"
	"net/netip"
	"strings"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
	"nettoolbox/internal/nettext"
)

const (
	epDiagnostics  = "/api/diagnostics/actions/"
	epSpeedServers = "/api/speedtest/options"
	epSpeedSearch  = "/api/speedtest/actions/refresh"
	epSpeedStart   = "/api/speedtest/actions/start"
	epSpeedStatus  = "/api/speedtest/status"
)

var (
	_ driver.Diagnoser   = (*session)(nil)
	_ driver.SpeedTester = (*session)(nil)
)

// diagnose runs a tool on the router and returns what it printed. A ping is always 5 packets.
func (s *session) diagnose(ctx context.Context, tool string, data map[string]any) (string, error) {
	var v any
	if err := s.c.do(ctx, http.MethodPost, epDiagnostics+tool, map[string]any{"data": data}, &v); err != nil {
		return "", settingsError(err)
	}
	if out, ok := at(v, "response").(string); ok {
		return out, nil
	}
	return text(v), nil
}

func target(host string, ipv6 bool) map[string]any {
	proto := "ipv4"
	if ip, err := netip.ParseAddr(host); err == nil {
		ipv6 = ip.Is6() // an address says itself what it is
	}
	if ipv6 {
		proto = "ipv6"
	}
	return map[string]any{"host": host, "proto": proto}
}

func (s *session) Ping(ctx context.Context, host string, ipv6 bool) (model.Ping, error) {
	out, err := s.diagnose(ctx, "ping", target(host, ipv6))
	if err != nil {
		return model.Ping{}, err
	}
	return nettext.Ping(out), nil
}

func (s *session) Traceroute(ctx context.Context, host string, ipv6 bool) (model.Trace, error) {
	out, err := s.diagnose(ctx, "traceroute", target(host, ipv6))
	if err != nil {
		return model.Trace{}, err
	}
	return nettext.Traceroute(out), nil
}

func (s *session) Lookup(ctx context.Context, host string) (model.Lookup, error) {
	out, err := s.diagnose(ctx, "nslookup", map[string]any{"host": host})
	if err != nil {
		return model.Lookup{}, err
	}
	return nettext.Lookup(out), nil
}

// --- speed test ---

func (s *session) SpeedServers(ctx context.Context, search string) ([]model.SpeedServer, error) {
	var v any
	if search == "" {
		if err := s.c.do(ctx, http.MethodGet, epSpeedServers, nil, &v); err != nil {
			return nil, settingsError(err)
		}
		if list := parseSpeedServers(v); len(list) > 0 {
			return list, nil
		}
		// The router has no list yet: have it fetch one. Without it the router still picks a server itself.
		if err := s.c.do(ctx, http.MethodPost, epSpeedSearch, map[string]any{"data": map[string]any{}}, &v); err != nil {
			return []model.SpeedServer{}, nil
		}
		return parseSpeedServers(v), nil
	}
	err := s.c.do(ctx, http.MethodPost, epSpeedSearch, map[string]any{"data": map[string]any{"search": search}}, &v)
	if err != nil {
		return nil, settingsError(err)
	}
	return parseSpeedServers(v), nil
}

func parseSpeedServers(v any) []model.SpeedServer {
	out := []model.SpeedServer{}
	best := -1
	preferred := false
	for _, e := range anyList(v) {
		sv := model.SpeedServer{URL: text(firstOf(e, "url", "host")), Name: text(at(e, "sponsor")), Km: numPtr(at(e, "distance"))}
		if sv.URL == "" {
			continue
		}
		var place []string
		for _, k := range []string{"name", "country"} {
			if p := text(at(e, k)); p != "" {
				place = append(place, p)
			}
		}
		sv.Place = strings.Join(place, ", ")
		if sv.Name == "" {
			sv.Name = text(firstOf(e, "host", "url"))
		}
		i := len(out)
		out = append(out, sv)
		if n, _ := num(at(e, "preferred")); n >= 1 && !preferred {
			best, preferred = i, true
		}
		if !preferred && (best < 0 || sv.Km != nil && (out[best].Km == nil || *sv.Km < *out[best].Km)) {
			best = i
		}
	}
	if best >= 0 {
		out[best].Selected = true
	}
	return out
}

func (s *session) SpeedStart(ctx context.Context, url string) error {
	data := map[string]any{}
	if url != "" {
		data["url"] = url
	}
	return settingsError(s.c.do(ctx, http.MethodPost, epSpeedStart, map[string]any{"data": data}, nil))
}

func (s *session) SpeedStatus(ctx context.Context) (model.SpeedStatus, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epSpeedStatus, nil, &v); err != nil {
		return model.SpeedStatus{}, settingsError(err)
	}
	return parseSpeedStatus(v), nil
}

func parseSpeedStatus(v any) model.SpeedStatus {
	val := func(key string) float64 {
		n, _ := num(at(v, key))
		return max(n, 0)
	}
	st := model.SpeedStatus{
		Text:       text(at(v, "state")),
		DownBps:    val("avgDownloadSpeed") * 8, // the router counts bytes
		UpBps:      val("avgUploadSpeed") * 8,
		DownBytes:  val("downloaded"),
		UpBytes:    val("uploaded"),
		WAN:        text(at(v, "wan_name")),
		ISP:        text(at(v, "isp")),
		ExternalIP: text(at(v, "external_ip")),
	}
	st.Phase = speedPhase(st)
	return st
}

// speedPhase reads the state, for which the API names no values.
func speedPhase(st model.SpeedStatus) model.SpeedPhase {
	s := strings.ToLower(strings.TrimSpace(st.Text))
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("error", "fail", "timeout", "timed out", "could", "cannot", "unable", "refused", "resolve"):
		return model.SpeedFailed
	case has("finish", "done", "complete", "success", "ended"):
		return model.SpeedDone
	case has("upload"):
		return model.SpeedUpload
	case has("download"):
		return model.SpeedDownload
	case s == "", s == "idle", s == "none", s == "stopped":
		return model.SpeedIdle
	case st.UpBytes > 0:
		return model.SpeedUpload
	case st.DownBytes > 0:
		return model.SpeedDownload
	}
	return model.SpeedConnecting
}
