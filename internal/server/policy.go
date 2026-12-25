package server

import (
	"errors"
	"net/http"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/policy"
	"nettoolbox/internal/reports"
)

// The rules all devices have to keep, and which do.
//
//	GET    /api/v1/policy?site=                 policy.Report; site several times, none: all
//	GET    /api/v1/policy/file                  the same as an HTML file
//	POST   /api/v1/policy/rules                 policy.Rule: adds it or (with an id) changes it
//	DELETE /api/v1/policy/rules/{rule}
//	PUT    /api/v1/policy/rules/{rule}/except   {"device", "on", "note"}: this device may break it
func (s *Server) registerPolicy(mux *routes) {
	x := s.opt.Policy
	if x == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	const base = "/api/v1/policy"
	fail := func(w http.ResponseWriter, err error) {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No such rule")
			return
		}
		writeError(w, http.StatusBadRequest, driver.Describe(err))
	}
	build := func(w http.ResponseWriter, r *http.Request) *policy.Report {
		q, v := policy.Query{Sites: r.URL.Query()["site"]}, who(r)
		if v.Limited {
			q.Sees = v.Sees
			for _, site := range q.Sites {
				if !v.Sees(site) {
					writeError(w, http.StatusNotFound, "No such site")
					return nil
				}
			}
		}
		return x.Make(q)
	}
	h("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		if out := build(w, r); out != nil {
			writeJSON(w, http.StatusOK, out)
		}
	})
	h("GET "+base+"/file", func(w http.ResponseWriter, r *http.Request) {
		out := build(w, r)
		if out == nil {
			return
		}
		b, err := reports.PolicyHTML(out)
		if err != nil {
			writeError(w, http.StatusInternalServerError, driver.Describe(err))
			return
		}
		writeFile(w, driver.File{Name: "NetToolBox-policy-" + time.Now().Format("2006-01-02") + ".html", Data: b})
	})
	h("POST "+base+"/rules", func(w http.ResponseWriter, r *http.Request) {
		var in policy.Rule
		if !readJSON(w, r, &in) {
			return
		}
		out, err := x.Save(in)
		if err != nil {
			fail(w, err)
			return
		}
		note(r, out.Title())
		writeJSON(w, http.StatusOK, out)
	})
	h("DELETE "+base+"/rules/{rule}", func(w http.ResponseWriter, r *http.Request) {
		out, err := x.Remove(r.PathValue("rule"))
		if err != nil {
			fail(w, err)
			return
		}
		note(r, out.Title())
		w.WriteHeader(http.StatusNoContent)
	})
	h("PUT "+base+"/rules/{rule}/except", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Device, Note string
			On           bool
		}
		if !readJSON(w, r, &in) {
			return
		}
		d, err := s.opt.Store.Get(in.Device)
		if err != nil {
			writeStoreError(w, inventory.ErrNotFound)
			return
		}
		out, err := x.Except(r.PathValue("rule"), policy.Exception{Device: d.ID, Note: in.Note, By: who(r).Name}, in.On)
		if err != nil {
			fail(w, err)
			return
		}
		note(r, d.Name+", "+out.Title()+map[bool]string{true: ": may break it", false: ": has to keep it again"}[in.On])
		w.WriteHeader(http.StatusNoContent)
	})
}
