package server

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/updates"
)

// Which devices run old firmware, and the hours in which they may be worked on.
//
//	GET    /api/v1/updates                {"every", "devices": [Row], "windows": [Window], "now"}
//	PUT    /api/v1/updates/schedule       {"every": hours}
//	POST   /api/v1/updates/check          {"devices": [ids]} -> {"asked"}
//	POST   /api/v1/windows                Window -> the window
//	PUT    /api/v1/windows/{window}       Window
//	DELETE /api/v1/windows/{window}
//
// Updating them is a job (POST /api/v1/jobs).
func (s *Server) registerUpdates(mux *routes) {
	u := s.opt.Updates
	if u == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	fail := func(w http.ResponseWriter, err error) {
		status := http.StatusBadRequest
		if errors.Is(err, updates.ErrNotFound) || errors.Is(err, inventory.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, driver.Describe(err))
	}
	h("GET /api/v1/updates", func(w http.ResponseWriter, r *http.Request) {
		v, o := who(r), u.Overview()
		if v.Limited {
			o.Devices = slices.DeleteFunc(o.Devices, func(x updates.Row) bool { return !s.sees(v, x.ID, nil) })
			o.Windows = slices.DeleteFunc(o.Windows, func(x updates.Window) bool {
				return len(x.Sites) > 0 && !slices.ContainsFunc(x.Sites, v.Sees)
			})
			for i := range o.Windows {
				o.Windows[i].Sites = slices.DeleteFunc(o.Windows[i].Sites, func(x string) bool { return !v.Sees(x) })
			}
		}
		writeJSON(w, http.StatusOK, struct {
			updates.Overview
			Now string `json:"now"` // the hours of the windows are of this clock
		}{o, time.Now().Format(time.RFC3339)})
	})
	h("PUT /api/v1/updates/schedule", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Every int }
		if !decode(w, r, &in) {
			return
		}
		if err := u.SetEvery(in.Every); err != nil {
			fail(w, err)
			return
		}
		note(r, map[bool]string{true: "Only by hand", false: "Every " + count(in.Every, "hour")}[in.Every == 0])
		w.WriteHeader(http.StatusNoContent)
	})
	h("POST /api/v1/updates/check", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Devices []string }
		if !readJSON(w, r, &in) {
			return
		}
		v := who(r)
		if slices.ContainsFunc(in.Devices, func(id string) bool { return !s.sees(v, id, nil) }) {
			writeStoreError(w, inventory.ErrNotFound)
			return
		}
		n, err := u.Check(in.Devices)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]int{"asked": n})
	})
	save := func(w http.ResponseWriter, r *http.Request, id string, status int) {
		var in updates.Window
		if !readJSON(w, r, &in) {
			return
		}
		in.ID = id
		out, err := u.SaveWindow(in)
		if err != nil {
			fail(w, err)
			return
		}
		note(r, out.Name)
		writeJSON(w, status, out)
	}
	h("POST /api/v1/windows", func(w http.ResponseWriter, r *http.Request) { save(w, r, "", http.StatusCreated) })
	h("PUT /api/v1/windows/{window}", func(w http.ResponseWriter, r *http.Request) {
		save(w, r, r.PathValue("window"), http.StatusOK)
	})
	h("DELETE /api/v1/windows/{window}", func(w http.ResponseWriter, r *http.Request) {
		name, err := u.RemoveWindow(r.PathValue("window"))
		if err != nil {
			fail(w, err)
			return
		}
		note(r, name)
		w.WriteHeader(http.StatusNoContent)
	})
}
