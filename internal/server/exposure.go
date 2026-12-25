package server

import (
	"errors"
	"net/http"
	"slices"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
)

// Services that are open on the devices, and who can reach them.
//
//	GET  /api/v1/exposure                     exposure.Overview; ?device=id: of this one only
//	POST /api/v1/exposure/check               {"devices": ids, none for all}: ask them now
//	PUT  /api/v1/exposure/{service}/accepted  {"on", "device": "" for all, "reach", "note"}: it may be open that far
func (s *Server) registerExposure(mux *routes) {
	x := s.opt.Exposure
	if x == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("GET /api/v1/exposure", func(w http.ResponseWriter, r *http.Request) {
		v, only := who(r), r.URL.Query().Get("device")
		o := x.Overview(func(d inventory.Device) bool {
			return (only == "" || d.ID == only) && (!v.Limited || v.Sees(d.Site))
		})
		writeJSON(w, http.StatusOK, o)
	})
	h("POST /api/v1/exposure/check", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Devices []string }
		if !readJSON(w, r, &in) {
			return
		}
		v := who(r)
		if slices.ContainsFunc(in.Devices, func(id string) bool { return !s.sees(v, id, nil) }) {
			writeStoreError(w, inventory.ErrNotFound)
			return
		}
		if len(in.Devices) == 0 && v.Limited {
			for _, d := range s.opt.Store.List() {
				if v.Sees(d.Site) {
					in.Devices = append(in.Devices, d.ID)
				}
			}
			if len(in.Devices) == 0 { // or it would be all of them
				writeJSON(w, http.StatusAccepted, map[string]int{"asked": 0})
				return
			}
		}
		writeJSON(w, http.StatusAccepted, map[string]int{"asked": x.Check(in.Devices)})
	})
	h("PUT /api/v1/exposure/{service}/accepted", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On                  bool
			Device, Reach, Note string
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
		id := r.PathValue("service")
		err := x.Accept(exposure.Accepted{Service: id, Device: in.Device, Reach: in.Reach, Note: in.Note, By: v.Name}, in.On)
		switch {
		case errors.Is(err, exposure.ErrNotFound):
			writeError(w, http.StatusNotFound, "No such service")
			return
		case err != nil:
			writeError(w, http.StatusBadRequest, driver.Describe(err))
			return
		}
		note(r, id+", "+where+map[bool]string{true: ": may be open", false: ": counts again"}[in.On])
		w.WriteHeader(http.StatusNoContent)
	})
}
