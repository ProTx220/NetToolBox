package server

import (
	"errors"
	"net/http"
	"slices"

	"nettoolbox/internal/bulk"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

// Bulk jobs: one thing done on many devices.
//
//	GET    /api/v1/jobs                              the jobs, newest first, without their devices
//	POST   /api/v1/jobs                              bulk.Spec -> the job
//	GET    /api/v1/jobs/{job}                        with what came of each device
//	GET    /api/v1/jobs/{job}/output/{device}        {"text"}: what the command printed there
//	POST   /api/v1/jobs/{job}/{hold|continue|stop}
//	DELETE /api/v1/jobs/{job}                        one that is over
//	GET    /api/v1/commands, POST, DELETE .../{id}   commands kept to be used again
func (s *Server) registerBulk(mux *routes) {
	b := s.opt.Bulk
	if b == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	answer := func(w http.ResponseWriter, v any, err error) {
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, bulk.ErrNotFound) || errors.Is(err, inventory.ErrNotFound) {
				status = http.StatusNotFound
			}
			writeError(w, status, driver.Describe(err))
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
	h("GET /api/v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		v := who(r)
		writeJSON(w, http.StatusOK, slices.DeleteFunc(b.List(), func(j bulk.Summary) bool { return v.Limited && !s.seesJob(v, j.ID) }))
	})
	h("POST /api/v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		var sp bulk.Spec
		if !readJSON(w, r, &sp) {
			return
		}
		v := who(r)
		if slices.ContainsFunc(sp.Devices, func(id string) bool { return !s.sees(v, id, nil) }) {
			writeStoreError(w, inventory.ErrNotFound)
			return
		}
		note(r, sp.Kind+" on "+count(len(sp.Devices), "device")) // not the command: it may hold a password
		j, err := b.Create(sp, v.Name)
		answer(w, j, err)
	})
	h("GET /api/v1/jobs/{job}", func(w http.ResponseWriter, r *http.Request) {
		j, err := b.Get(r.PathValue("job"))
		answer(w, j, err)
	})
	h("GET /api/v1/jobs/{job}/output/{device}", func(w http.ResponseWriter, r *http.Request) {
		text, err := b.Output(r.PathValue("job"), r.PathValue("device"))
		answer(w, map[string]string{"text": text}, err)
	})
	h("POST /api/v1/jobs/{job}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("job")
		note(r, r.PathValue("action"))
		var err error
		switch r.PathValue("action") {
		case "hold":
			err = b.Hold(id)
		case "continue":
			err = b.Continue(id)
		case "stop":
			err = b.Stop(id)
		default:
			writeError(w, http.StatusNotFound, "No such API endpoint")
			return
		}
		var j *bulk.Job
		if err == nil {
			j, err = b.Get(id)
		}
		answer(w, j, err)
	})
	h("DELETE /api/v1/jobs/{job}", func(w http.ResponseWriter, r *http.Request) {
		if err := b.Remove(r.PathValue("job")); err != nil {
			answer(w, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h("GET /api/v1/commands", func(w http.ResponseWriter, r *http.Request) {
		l, err := b.SavedCommands()
		answer(w, l, err)
	})
	h("POST /api/v1/commands", func(w http.ResponseWriter, r *http.Request) {
		var c bulk.Saved
		if !readJSON(w, r, &c) {
			return
		}
		l, err := b.SaveCommand(c)
		answer(w, l, err)
	})
	h("DELETE /api/v1/commands/{id}", func(w http.ResponseWriter, r *http.Request) {
		l, err := b.RemoveCommand(r.PathValue("id"))
		answer(w, l, err)
	})
}
