package server

import (
	"errors"
	"net/http"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/vulns"
)

// Known vulnerabilities of the firmware devices run.
//
//	GET  /api/v1/vulnerabilities                 vulns.Overview; ?device=id: of this one only
//	POST /api/v1/vulnerabilities/check           fetch the list now
//	PUT  /api/v1/vulnerabilities/schedule        {"on": fetch it every day}
//	PUT  /api/v1/vulnerabilities/{cve}/accepted  {"on", "device": "" for all, "note"}: it does not matter here
func (s *Server) registerVulns(mux *routes) {
	x := s.opt.Vulns
	if x == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("GET /api/v1/vulnerabilities", func(w http.ResponseWriter, r *http.Request) {
		v, only := who(r), r.URL.Query().Get("device")
		writeJSON(w, http.StatusOK, x.Overview(func(d inventory.Device) bool {
			return (only == "" || d.ID == only) && (!v.Limited || v.Sees(d.Site))
		}))
	})
	h("POST /api/v1/vulnerabilities/check", func(w http.ResponseWriter, r *http.Request) {
		if err := x.Refresh(); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	h("PUT /api/v1/vulnerabilities/schedule", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if !readJSON(w, r, &in) {
			return
		}
		if err := x.SetOn(in.On); err != nil {
			writeError(w, http.StatusInternalServerError, driver.Describe(err))
			return
		}
		note(r, map[bool]string{true: "Every day", false: "Only by hand"}[in.On])
		w.WriteHeader(http.StatusNoContent)
	})
	h("PUT /api/v1/vulnerabilities/{cve}/accepted", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On           bool
			Device, Note string
		}
		if !readJSON(w, r, &in) {
			return
		}
		v, where := who(r), "all devices"
		if in.Device == "" && v.Limited {
			writeError(w, http.StatusForbidden, "It is for all devices, and you see only some sites")
			return
		}
		if in.Device != "" {
			d, err := s.opt.Store.Get(in.Device)
			if err != nil || !s.sees(v, in.Device, nil) {
				writeStoreError(w, inventory.ErrNotFound)
				return
			}
			where = d.Name
		}
		id := r.PathValue("cve")
		err := x.Accept(vulns.Accepted{ID: id, Device: in.Device, Note: in.Note, By: v.Name}, in.On)
		switch {
		case errors.Is(err, vulns.ErrNotFound):
			writeError(w, http.StatusNotFound, "No such vulnerability")
			return
		case err != nil:
			writeError(w, http.StatusBadRequest, driver.Describe(err))
			return
		}
		note(r, id+", "+where+map[bool]string{true: ": does not matter", false: ": matters again"}[in.On])
		w.WriteHeader(http.StatusNoContent)
	})
}
