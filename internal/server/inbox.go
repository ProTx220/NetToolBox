package server

import (
	"errors"
	"fmt"
	"net/http"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inbox"
)

// Devices found on the network that are not in the list yet.
//
//	GET  /api/v1/inbox            inbox.Overview
//	POST /api/v1/inbox/search     begins a search; "busy" says when it is over
//	PUT  /api/v1/inbox/settings   {"every": hours, 0 only when asked, "networks", "snmp"}
//	PUT  /api/v1/inbox/ignored    {"ids", "on"}
func (s *Server) registerInbox(mux *routes) {
	x := s.opt.Inbox
	if x == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("GET /api/v1/inbox", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, x.Overview()) })
	h("POST /api/v1/inbox/search", func(w http.ResponseWriter, r *http.Request) {
		if err := x.Search(); err != nil {
			writeError(w, http.StatusConflict, driver.Describe(err))
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	h("PUT /api/v1/inbox/settings", func(w http.ResponseWriter, r *http.Request) {
		var in inbox.Settings
		if !readJSON(w, r, &in) {
			return
		}
		if err := x.Set(in); err != nil {
			writeError(w, http.StatusBadRequest, driver.Describe(err))
			return
		}
		if in.Every == 0 {
			note(r, "only when asked")
		} else {
			note(r, fmt.Sprintf("every %d h", in.Every))
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h("PUT /api/v1/inbox/ignored", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IDs []string
			On  bool
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := x.Ignore(in.IDs, in.On, who(r).Name); errors.Is(err, inbox.ErrNotFound) {
			writeError(w, http.StatusNotFound, driver.Describe(err))
			return
		} else if err != nil {
			writeError(w, http.StatusInternalServerError, driver.Describe(err))
			return
		}
		if in.On {
			note(r, fmt.Sprintf("%d ignored", len(in.IDs)))
		} else {
			note(r, fmt.Sprintf("%d taken back", len(in.IDs)))
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
