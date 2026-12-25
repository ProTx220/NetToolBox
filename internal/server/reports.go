package server

import (
	"errors"
	"net/http"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/reports"
)

// How the devices did over some days.
//
//	GET    /api/v1/reports?from=2026-12-01&to=2026-12-31&site=   reports.Report; site several times, none: all
//	GET    /api/v1/reports/file                                  the same as an HTML file
//	GET    /api/v1/reports/plans                                 what is sent and when; POST adds or (with an id) changes
//	DELETE /api/v1/reports/plans/{plan}
//	POST   /api/v1/reports/plans/{plan}/send                     sends what there is of the period so far
func (s *Server) registerReports(mux *routes) {
	x := s.opt.Reports
	if x == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	const base = "/api/v1/reports"
	fail := func(w http.ResponseWriter, err error) {
		if errors.Is(err, reports.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No such report")
			return
		}
		writeError(w, http.StatusBadRequest, driver.Describe(err))
	}
	build := func(w http.ResponseWriter, r *http.Request) *reports.Report {
		in, v := r.URL.Query(), who(r)
		from, to, err := reports.Days(in.Get("from"), in.Get("to"))
		if err != nil {
			fail(w, err)
			return nil
		}
		q := reports.Query{From: from, To: to, Sites: in["site"]}
		if v.Limited {
			q.Sees = v.Sees
			for _, site := range q.Sites { // or its name would stand in the head of the report
				if !v.Sees(site) {
					writeError(w, http.StatusNotFound, "No such site")
					return nil
				}
			}
		}
		out, err := x.Make(q)
		if err != nil {
			writeError(w, http.StatusInternalServerError, driver.Describe(err))
			return nil
		}
		return out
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
		b, err := out.HTML()
		if err != nil {
			writeError(w, http.StatusInternalServerError, driver.Describe(err))
			return
		}
		writeFile(w, driver.File{Name: out.FileName(), Data: b})
	})
	h("GET "+base+"/plans", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, x.Plans()) })
	h("POST "+base+"/plans", func(w http.ResponseWriter, r *http.Request) {
		var in reports.Plan
		if !readJSON(w, r, &in) {
			return
		}
		out, err := x.SavePlan(in)
		if err != nil {
			fail(w, err)
			return
		}
		note(r, out.Name)
		writeJSON(w, http.StatusOK, out)
	})
	h("DELETE "+base+"/plans/{plan}", func(w http.ResponseWriter, r *http.Request) {
		name, err := x.RemovePlan(r.PathValue("plan"))
		if err != nil {
			fail(w, err)
			return
		}
		note(r, name)
		w.WriteHeader(http.StatusNoContent)
	})
	h("POST "+base+"/plans/{plan}/send", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := longCall(r, 2*time.Minute)
		defer cancel()
		name, err := x.SendNow(ctx, r.PathValue("plan"))
		note(r, name)
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
