package server

import (
	"errors"
	"net/http"
	"time"

	"nettoolbox/internal/backups"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

// Versions of the configuration a device writes as text (a RouterOS export), and what changed.
//
//	GET    /api/v1/devices/{id}/configs                   {"versions"}, newest first
//	POST   /api/v1/devices/{id}/configs     {"note"}      export now and keep -> {"version", "unchanged"}
//	GET    /api/v1/devices/{id}/configs/diff?from=ID&to=ID|now
//	GET    /api/v1/devices/{id}/configs/{cid}/file
//	DELETE /api/v1/devices/{id}/configs/{cid}
//
// Saved versions are read without the device; "now" and saving need it to answer.
func (s *Server) registerConfigs(mux *routes) {
	h := func(pattern string, f func(http.ResponseWriter, *http.Request, inventory.Device)) {
		mux.Handle(pattern, s.authed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			d, err := s.opt.Store.Get(r.PathValue("id"))
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if s.opt.Configs == nil {
				writeError(w, http.StatusNotFound, "No configuration history here")
				return
			}
			f(w, r, d)
		})))
	}
	const base = "/api/v1/devices/{id}/configs"
	h("GET "+base, s.handleConfigs)
	h("POST "+base, s.handleConfigSave)
	h("GET "+base+"/diff", s.handleConfigDiff)
	h("GET "+base+"/{cid}/file", s.handleConfigFile)
	h("DELETE "+base+"/{cid}", s.handleConfigDelete)
}

func writeConfigError(w http.ResponseWriter, err error) {
	if errors.Is(err, configs.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such version")
		return
	}
	writeDeviceError(w, err)
}

func (s *Server) handleConfigs(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	list, err := s.opt.Configs.List(d.ID)
	if err != nil {
		writeConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": list})
}

// exportNow asks the device for its configuration.
func (s *Server) exportNow(w http.ResponseWriter, r *http.Request) (text, ext string, ok bool) {
	ex, ok := deviceAs[driver.ConfigExporter](s, w, r)
	if !ok {
		return "", "", false
	}
	ctx, cancel := longCall(r, 2*time.Minute)
	defer cancel()
	text, ext, err := ex.ExportConfig(ctx)
	if err != nil {
		writeDeviceError(w, err)
		return "", "", false
	}
	return text, ext, true
}

func (s *Server) handleConfigSave(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	var body struct {
		Note string `json:"note"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	text, ext, ok := s.exportNow(w, r)
	if !ok {
		return
	}
	firmware := ""
	if f := s.opt.Monitor.Last(d.ID).Facts; f != nil {
		firmware = f.Firmware
	}
	m, unchanged, err := s.opt.Configs.Save(d.ID, text, ext, firmware, body.Note, time.Now())
	if err != nil {
		writeConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": m, "unchanged": unchanged})
}

func (s *Server) handleConfigDiff(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	q := r.URL.Query()
	from, fromText, err := s.opt.Configs.Get(d.ID, q.Get("from"))
	if err != nil {
		writeConfigError(w, err)
		return
	}
	var to *configs.Meta
	var toText string
	if q.Get("to") == "now" {
		var ok bool
		if toText, _, ok = s.exportNow(w, r); !ok {
			return
		}
	} else {
		m, text, err := s.opt.Configs.Get(d.ID, q.Get("to"))
		if err != nil {
			writeConfigError(w, err)
			return
		}
		to, toText = &m, text
	}
	// Older first, whichever way they were asked for.
	if to != nil && to.Taken.Before(from.Taken) {
		from, *to = *to, from
		fromText, toText = toText, fromText
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "diff": configs.Diff(fromText, toText)})
}

func (s *Server) handleConfigFile(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	m, text, err := s.opt.Configs.Get(d.ID, r.PathValue("cid"))
	if err != nil {
		writeConfigError(w, err)
		return
	}
	model := ""
	if f := s.opt.Monitor.Last(d.ID).Facts; f != nil {
		model = f.Model
	}
	writeFile(w, driver.File{Name: backups.FileName(model, d.Name, m.Taken.Local(), m.Ext), Data: []byte(text)})
}

func (s *Server) handleConfigDelete(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	if err := s.opt.Configs.Remove(d.ID, r.PathValue("cid")); err != nil {
		writeConfigError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
