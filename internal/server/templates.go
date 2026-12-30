package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/templates"
)

// Templates of settings, and the devices that differ from them.
//
//	GET    /api/v1/templates                              {"every", "templates": [Summary]}
//	PUT    /api/v1/templates/schedule                     {"every": hours}
//	POST   /api/v1/templates                              Template -> the template
//	GET    /api/v1/templates/{template}                   {"template", "devices": [Row]}
//	PUT    /api/v1/templates/{template}                   Template
//	DELETE /api/v1/templates/{template}
//	POST   /api/v1/templates/{template}/check             {"devices": [ids]} -> {"asked"}
//	GET    /api/v1/templates/{template}/found/{device}    what differs there
//
// Bringing devices to a template is a job (POST /api/v1/jobs).
func (s *Server) registerTemplates(mux *routes) {
	t := s.opt.Templates
	if t == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	fail := func(w http.ResponseWriter, err error) {
		status := http.StatusBadRequest
		if errors.Is(err, templates.ErrNotFound) || errors.Is(err, inventory.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, driver.Describe(err))
	}
	// Someone limited to some sites sees a template only when it is for a device of theirs, and only those.
	narrow := func(v visitor, scope *templates.Scope, rows []templates.Row) []templates.Row {
		if !v.Limited {
			return rows
		}
		sees := func(id string) bool { return s.sees(v, id, nil) }
		scope.Sites = slices.DeleteFunc(slices.Clone(scope.Sites), func(x string) bool { return !v.Sees(x) })
		scope.Groups = slices.DeleteFunc(slices.Clone(scope.Groups), func(g inventory.Group) bool { return !v.Sees(g.Site) })
		scope.Devices = slices.DeleteFunc(slices.Clone(scope.Devices), func(id string) bool { return !sees(id) })
		return slices.DeleteFunc(rows, func(r templates.Row) bool { return !sees(r.ID) })
	}
	h("GET /api/v1/templates", func(w http.ResponseWriter, r *http.Request) {
		v, o := who(r), t.Overview()
		for i := range o.Templates {
			m := &o.Templates[i]
			m.Devices = narrow(v, &m.Scope, m.Devices)
			m.Picked = len(m.Scope.Devices)
		}
		if v.Limited {
			o.Templates = slices.DeleteFunc(o.Templates, func(m templates.Summary) bool { return len(m.Devices) == 0 })
		}
		writeJSON(w, http.StatusOK, o)
	})
	h("PUT /api/v1/templates/schedule", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Every int }
		if !decode(w, r, &in) {
			return
		}
		if err := t.SetEvery(in.Every); err != nil {
			fail(w, err)
			return
		}
		note(r, map[bool]string{true: "Only by hand", false: "Every " + count(in.Every, "hour")}[in.Every == 0])
		w.WriteHeader(http.StatusNoContent)
	})
	save := func(w http.ResponseWriter, r *http.Request, id string, status int) {
		var in templates.Template
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20) // the fields come with their choices
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "Bad request")
			return
		}
		in.ID = id
		out, err := t.Save(in, who(r).Name)
		if err != nil {
			fail(w, err)
			return
		}
		note(r, out.Name)
		writeJSON(w, status, out)
	}
	h("POST /api/v1/templates", func(w http.ResponseWriter, r *http.Request) { save(w, r, "", http.StatusCreated) })
	h("PUT /api/v1/templates/{template}", func(w http.ResponseWriter, r *http.Request) {
		save(w, r, r.PathValue("template"), http.StatusOK)
	})
	h("GET /api/v1/templates/{template}", func(w http.ResponseWriter, r *http.Request) {
		v := who(r)
		out, rows, err := t.Get(r.PathValue("template"))
		if err == nil {
			if rows = narrow(v, &out.Scope, rows); v.Limited && len(rows) == 0 {
				err = templates.ErrNotFound
			}
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"template": out, "devices": rows})
	})
	h("DELETE /api/v1/templates/{template}", func(w http.ResponseWriter, r *http.Request) {
		name, err := t.Remove(r.PathValue("template"))
		if err != nil {
			fail(w, err)
			return
		}
		note(r, name)
		w.WriteHeader(http.StatusNoContent)
	})
	h("POST /api/v1/templates/{template}/check", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Devices []string }
		if !readJSON(w, r, &in) {
			return
		}
		v := who(r)
		if slices.ContainsFunc(in.Devices, func(id string) bool { return !s.sees(v, id, nil) }) {
			writeStoreError(w, inventory.ErrNotFound)
			return
		}
		n, err := t.Check(r.PathValue("template"), in.Devices)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]int{"asked": n})
	})
	h("GET /api/v1/templates/{template}/found/{device}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("device")
		if !s.sees(who(r), id, nil) {
			writeStoreError(w, inventory.ErrNotFound)
			return
		}
		f, err := t.Found(r.PathValue("template"), id)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, f)
	})
}
