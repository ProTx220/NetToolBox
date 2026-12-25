package server

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

// Alerts: the journal, the rules, the channels and the mutes. New and changed alerts also come over the
// live channel: {"type":"alert", "alert"}.
//
//	GET    /api/v1/alerts?limit=300         {"alerts", "mutes"}
//	GET    /api/v1/alerts/rules             PUT the changed rules
//	GET    /api/v1/alerts/channels          {"types", "channels"}; POST makes or (with an id) changes one
//	POST   /api/v1/alerts/channels/test     sends a message with these settings
//	DELETE /api/v1/alerts/channels/{id}
//	POST   /api/v1/alerts/mutes             {"scope", "site", "deviceId", "until", "note"}
//	DELETE /api/v1/alerts/mutes/{id}
func (s *Server) registerAlerts(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	a := s.opt.Alerts
	if a == nil {
		return
	}
	const base = "/api/v1/alerts"
	fail := func(w http.ResponseWriter, err error) {
		status := http.StatusBadRequest
		if errors.Is(err, alerts.ErrNoChannel) || errors.Is(err, inventory.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, driver.Describe(err))
	}
	h("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || limit < 1 || limit > 2000 {
			limit = 300
		}
		v := who(r)
		list := slices.DeleteFunc(a.List(limit), func(x alerts.Alert) bool { return !s.sees(v, x.DeviceID, &x.Site) })
		mutes := slices.DeleteFunc(a.Mutes(), func(m alerts.Mute) bool { return m.Scope != "all" && !s.seesMute(v, m) })
		writeJSON(w, http.StatusOK, map[string]any{"alerts": list, "mutes": mutes})
	})
	h("GET "+base+"/rules", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, a.Rules()) })
	h("PUT "+base+"/rules", func(w http.ResponseWriter, r *http.Request) {
		var rules []alerts.Rule
		if !readJSON(w, r, &rules) {
			return
		}
		if err := a.SetRules(rules); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, a.Rules())
	})
	h("GET "+base+"/channels", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"types": alerts.ChannelTypes(), "channels": a.Channels()})
	})
	h("POST "+base+"/channels", func(w http.ResponseWriter, r *http.Request) {
		var c alerts.Channel
		if !readJSON(w, r, &c) {
			return
		}
		v, err := a.SaveChannel(c)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	h("POST "+base+"/channels/test", func(w http.ResponseWriter, r *http.Request) {
		var c alerts.Channel
		if !readJSON(w, r, &c) {
			return
		}
		if err := a.Test(r.Context(), c); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h("DELETE "+base+"/channels/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := a.DeleteChannel(r.PathValue("id")); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h("POST "+base+"/mutes", func(w http.ResponseWriter, r *http.Request) {
		var m alerts.Mute
		if !readJSON(w, r, &m) {
			return
		}
		if !s.seesMute(who(r), m) {
			writeError(w, http.StatusForbidden, "Mute only the devices and sites you see")
			return
		}
		note(r, muteText(m))
		m, err := a.AddMute(m)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, m)
	})
	h("DELETE "+base+"/mutes/{id}", func(w http.ResponseWriter, r *http.Request) {
		for _, m := range a.Mutes() {
			if m.ID == r.PathValue("id") {
				if !s.seesMute(who(r), m) {
					writeError(w, http.StatusForbidden, "This mute concerns devices you do not see")
					return
				}
				note(r, muteText(m))
			}
		}
		if err := a.RemoveMute(r.PathValue("id")); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *Server) seesMute(v visitor, m alerts.Mute) bool {
	switch m.Scope {
	case "site":
		return v.Sees(m.Site)
	case "device":
		return s.sees(v, m.DeviceID, nil)
	}
	return !v.Limited
}

func muteText(m alerts.Mute) string {
	switch m.Scope {
	case "site":
		return "Site " + m.Site
	case "device":
		return "One device"
	}
	return "All devices"
}

// expectRestart: this device goes away because of what was just done here; that is no alert.
func (s *Server) expectRestart(r *http.Request) {
	if s.opt.Alerts != nil {
		s.opt.Alerts.ExpectRestart(r.PathValue("id"))
	}
}
