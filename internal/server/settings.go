package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
)

// Settings pages of a device (generated from what the device publishes, e.g. RutOS OpenAPI).
//
//	GET  /api/v1/devices/{id}/settings/tree
//	GET  /api/v1/devices/{id}/settings/page?m=Network&m=Firewall&m=Port%20Forwards
//	GET  /api/v1/devices/{id}/settings/data?path=/firewall/port_forwards/config[&all=1]
//	POST /api/v1/devices/{id}/settings/data  {"method":"PUT","path":"…","data":{…}}

func (s *Server) configurable(w http.ResponseWriter, r *http.Request) (driver.Configurable, bool) {
	sess, err := s.opt.Monitor.Session(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return nil, false
	}
	c, ok := sess.(driver.Configurable)
	if !ok {
		writeError(w, http.StatusNotFound, "This device has no settings pages here")
		return nil, false
	}
	return c, true
}

func (s *Server) handleSettingsTree(w http.ResponseWriter, r *http.Request) {
	c, ok := s.configurable(w, r)
	if !ok {
		return
	}
	// The first time this may download the device's API specification (a few MB).
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	t, err := c.ConfigTree(ctx)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	c, ok := s.configurable(w, r)
	if !ok {
		return
	}
	menu := r.URL.Query()["m"]
	if len(menu) == 0 {
		writeError(w, http.StatusBadRequest, "Page path missing")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	p, err := c.ConfigPage(ctx, menu)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleSettingsRead(w http.ResponseWriter, r *http.Request) {
	c, ok := s.configurable(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	v, err := c.ConfigRead(ctx, r.URL.Query().Get("path"), r.URL.Query().Get("all") == "1")
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": v})
}

func (s *Server) handleSettingsWrite(w http.ResponseWriter, r *http.Request) {
	c, ok := s.configurable(w, r)
	if !ok {
		return
	}
	var body struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Data   any    `json:"data"`
		// NoUndo: the device is not to take the change back, not even when it cannot be reached after it.
		NoUndo bool `json:"noUndo"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Bad request")
		return
	}
	note(r, body.Method+" "+body.Path)
	// Actions (firmware checks, restarts of services) can take a while on the router.
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	var paths []string
	if !body.NoUndo {
		paths = []string{body.Path}
	}
	v, err := guarded(ctx, c, paths, func(ctx context.Context) (any, error) {
		return c.ConfigWrite(ctx, body.Method, body.Path, body.Data)
	})
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": v})
}

// guarded makes a change of the settings at paths; a device that can takes it back when it cannot be
// reached afterwards. Without paths it is just made.
func guarded(ctx context.Context, dev any, paths []string, change func(context.Context) (any, error)) (any, error) {
	if len(paths) == 0 {
		return change(ctx)
	}
	undo, err := driver.Arm(ctx, dev, paths)
	if err != nil {
		return nil, err
	}
	if undo == nil {
		return change(ctx)
	}
	cctx, cancel := context.WithTimeout(ctx, driver.StepLimit)
	defer cancel()
	v, err := change(cctx)
	if kept := undo.Keep(ctx); kept != nil {
		return nil, kept
	}
	return v, err
}

// writeDeviceError maps driver errors to answers the UI can act on.
func writeDeviceError(w http.ResponseWriter, err error) {
	var we *config.WriteError
	var ae *driver.ArmError
	switch {
	case driver.Undone(err):
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": driver.Describe(err), "undone": true})
	case errors.As(err, &ae): // the UI offers to go without
		writeJSON(w, http.StatusConflict, map[string]any{"error": driver.Describe(err), "noUndo": true})
	case errors.As(err, &we):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": we.Message, "fields": we.Fields})
	case errors.Is(err, config.ErrNotInstalled):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not installed on this device", "notInstalled": true})
	case errors.Is(err, driver.ErrUnreachable), errors.Is(err, driver.ErrAuth):
		writeError(w, http.StatusBadGateway, driver.Describe(err))
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "The device took too long to answer")
	default:
		writeError(w, http.StatusBadGateway, driver.Describe(err))
	}
}
