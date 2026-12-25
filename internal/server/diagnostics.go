package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/speedtest"
)

// Tests the device runs itself.
//
//	POST /api/v1/devices/{id}/tools/{ping|traceroute|lookup}  {"host","ipv6"}
//	GET  /api/v1/devices/{id}/speedtest                       {"job","results"}
//	POST /api/v1/devices/{id}/speedtest                       {"url","name"}
//	GET  /api/v1/devices/{id}/speedtest/servers?search=
func (s *Server) registerDiagnostics(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("POST /api/v1/devices/{id}/tools/{tool}", s.handleTool)
	h("GET /api/v1/devices/{id}/speedtest", s.handleSpeedState)
	h("POST /api/v1/devices/{id}/speedtest", s.handleSpeedStart)
	h("GET /api/v1/devices/{id}/speedtest/servers", s.handleSpeedServers)
}

// The host ends up in a command on the device, so nothing but names and addresses goes there.
var hostRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,252}$|^[0-9A-Fa-f:][0-9A-Fa-f:.]{1,44}$`)

// cleanHost takes "https://example.com:8443/path" as well: people paste addresses from the browser.
func cleanHost(in string) (string, bool) {
	h := strings.TrimSpace(in)
	if strings.Contains(h, "://") {
		u, err := url.Parse(h)
		if err != nil {
			return "", false
		}
		h = u.Hostname()
	}
	h = strings.Trim(h, "[]")
	return h, hostRe.MatchString(h)
}

func (s *Server) handleTool(w http.ResponseWriter, r *http.Request) {
	d, ok := deviceAs[driver.Diagnoser](s, w, r)
	if !ok {
		return
	}
	var body struct {
		Host string `json:"host"`
		IPv6 bool   `json:"ipv6"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	host, ok := cleanHost(body.Host)
	if !ok {
		writeError(w, http.StatusBadRequest, "Enter a host name or an IP address")
		return
	}
	ctx, cancel := longCall(r, 3*time.Minute) // 30 silent hops take a while
	defer cancel()
	var res any
	var err error
	switch r.PathValue("tool") {
	case "ping":
		res, err = d.Ping(ctx, host, body.IPv6)
	case "traceroute":
		res, err = d.Traceroute(ctx, host, body.IPv6)
	case "lookup":
		res, err = d.Lookup(ctx, host)
	default:
		writeError(w, http.StatusNotFound, "No such tool")
		return
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = ctx.Err()
		}
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSpeedState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.opt.Store.Get(id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.opt.Speed.State(id))
}

func (s *Server) handleSpeedStart(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL, Name string }
	if !readJSON(w, r, &body) {
		return
	}
	err := s.opt.Speed.Start(r.Context(), r.PathValue("id"), strings.TrimSpace(body.URL), strings.TrimSpace(body.Name))
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, struct{}{})
	case errors.Is(err, inventory.ErrNotFound):
		writeStoreError(w, err)
	case errors.Is(err, speedtest.ErrBusy):
		writeError(w, http.StatusConflict, driver.Describe(err))
	case errors.Is(err, driver.ErrUnsupported):
		writeError(w, http.StatusNotFound, "This device does not support it")
	default:
		writeDeviceError(w, err)
	}
}

func (s *Server) handleSpeedServers(w http.ResponseWriter, r *http.Request) {
	d, ok := deviceAs[driver.SpeedTester](s, w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	list, err := d.SpeedServers(ctx, strings.TrimSpace(r.URL.Query().Get("search")))
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
