package server

import (
	"encoding/json"
	"net/http"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

// What is done with many devices at once.
func (s *Server) registerFleet(mux *routes) {
	mux.Handle("POST /api/v1/devices/import", s.authed(http.HandlerFunc(s.handleImport)))
	mux.Handle("POST /api/v1/devices/labels", s.authed(http.HandlerFunc(s.handleLabels)))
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

// POST /api/v1/devices/labels {ids, site?, addTags, removeTags}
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
