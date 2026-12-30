package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

// What is done with many devices at once.
func (s *Server) registerFleet(mux *routes) {
	mux.Handle("POST /api/v1/devices/import", s.authed(http.HandlerFunc(s.handleImport)))
	mux.Handle("POST /api/v1/devices/labels", s.authed(http.HandlerFunc(s.handleLabels)))
	mux.Handle("GET /api/v1/fields", s.authed(http.HandlerFunc(s.handleFields)))
	mux.Handle("POST /api/v1/fields", s.authed(http.HandlerFunc(s.handleSaveField)))
	mux.Handle("PUT /api/v1/fields/order", s.authed(http.HandlerFunc(s.handleOrderFields)))
	mux.Handle("DELETE /api/v1/fields/{field}", s.authed(http.HandlerFunc(s.handleDeleteField)))
}

// POST /api/v1/devices/import {csv, driver, update, dryRun}: what each line of the table does, and
// unless dryRun, does it. Lines with an error are left out; the others go in.
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CSV    string `json:"csv"`
		Driver string `json:"driver"`
		Update bool   `json:"update"`
		DryRun bool   `json:"dryRun"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "The file is too large or not a table")
		return
	}
	res, err := s.opt.Store.Import(body.CSV, inventory.ImportOptions{Driver: body.Driver, Update: body.Update, DryRun: body.DryRun})
	if err != nil {
		writeError(w, http.StatusBadRequest, driver.Describe(err))
		return
	}
	if body.DryRun {
		note(r, "Only a try, nothing was changed")
	} else {
		var ids []string
		for _, row := range res.Rows {
			switch row.Action {
			case "update":
				s.opt.Monitor.Forget(row.ID, false)
				ids = append(ids, row.ID)
			case "add":
				ids = append(ids, row.ID)
			}
		}
		note(r, count(len(ids), "device"))
		s.opt.Monitor.PollSoon(ids)
	}
	writeJSON(w, http.StatusOK, res)
}

// POST /api/v1/devices/labels {ids, site?, group?, addTags, removeTags, fields?}
func (s *Server) handleLabels(w http.ResponseWriter, r *http.Request) {
	var body inventory.Labels
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Bad request")
		return
	}
	list, err := s.opt.Store.Label(body)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	note(r, count(len(list), "device"))
	out := make([]deviceView, 0, len(list))
	for _, d := range list {
		out = append(out, s.view(d))
	}
	writeJSON(w, http.StatusOK, out)
}

type fieldView struct {
	inventory.Field
	Used int `json:"used"` // devices with a value; not told to who does not see them all
}

// GET /api/v1/fields: what the administrator wants to know about every device, in the order it is shown in.
func (s *Server) handleFields(w http.ResponseWriter, r *http.Request) {
	use := s.opt.Store.FieldUse()
	if who(r).Limited {
		use = nil
	}
	out := []fieldView{}
	for _, f := range s.opt.Store.Fields() {
		out = append(out, fieldView{f, use[f.ID]})
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/v1/fields: a new field, or with an id a changed one.
func (s *Server) handleSaveField(w http.ResponseWriter, r *http.Request) {
	var in inventory.Field
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Bad request")
		return
	}
	note(r, in.Name)
	f, err := s.opt.Store.SaveField(in)
	if err != nil {
		writeFieldError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, fieldView{f, s.opt.Store.FieldUse()[f.ID]})
}

// PUT /api/v1/fields/order {ids}
func (s *Server) handleOrderFields(w http.ResponseWriter, r *http.Request) {
	var in struct{ IDs []string }
	if !decode(w, r, &in) {
		return
	}
	if err := s.opt.Store.OrderFields(in.IDs); err != nil {
		writeFieldError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteField(w http.ResponseWriter, r *http.Request) {
	f, err := s.opt.Store.DeleteField(r.PathValue("field"))
	if err != nil {
		writeFieldError(w, err)
		return
	}
	note(r, f.Name)
	w.WriteHeader(http.StatusNoContent)
}

func writeFieldError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, inventory.ErrNoField) {
		status = http.StatusNotFound
	}
	writeError(w, status, driver.Describe(err))
}
