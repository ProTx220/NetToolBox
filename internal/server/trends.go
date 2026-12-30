package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/reports"
	"nettoolbox/internal/trends"
)

// What was measured on a device over some time.
//
//	GET /api/v1/devices/{id}/trends?from=&to=&port=   Unix milliseconds; port: whose traffic, none: the busiest
//
// The answer comes from what was kept: nothing is asked of the device, and it may be away.
func (s *Server) registerTrends(mux *routes) {
	if s.opt.Trends != nil {
		mux.Handle("GET /api/v1/devices/{id}/trends", s.authed(http.HandlerFunc(s.handleTrends)))
	}
}

type trendsView struct {
	*trends.View
	Outages []reports.Outage `json:"outages"`
	Changes []reports.Change `json:"changes"` // of the firmware
}

func (s *Server) handleTrends(w http.ResponseWriter, r *http.Request) {
	id, q := r.PathValue("id"), r.URL.Query()
	if _, err := s.opt.Store.Get(id); err != nil {
		writeStoreError(w, err)
		return
	}
	from, err := strconv.ParseInt(q.Get("from"), 10, 64)
	to, err2 := strconv.ParseInt(q.Get("to"), 10, 64)
	if err := errors.Join(err, err2); err != nil {
		writeError(w, http.StatusBadRequest, "from and to are times in milliseconds since 1970")
		return
	}
	view, err := s.opt.Trends.View(id, time.UnixMilli(from), time.UnixMilli(to), q.Get("port"))
	if errors.Is(err, trends.ErrSpan) {
		writeError(w, http.StatusBadRequest, driver.Describe(err))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, driver.Describe(err))
		return
	}
	out := trendsView{View: view, Outages: []reports.Outage{}, Changes: []reports.Change{}}
	if s.opt.Reports != nil {
		out.Outages, out.Changes = s.opt.Reports.Events(id, time.UnixMilli(view.From), time.UnixMilli(to))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}
