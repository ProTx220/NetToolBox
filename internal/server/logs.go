package server

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/syslog"
)

// What devices send by syslog and as SNMP traps.
//
//	GET    /api/v1/logs                   syslog.Page, newest first: ?device= &q= &level= &since= &until= &cursor= &limit=
//	GET    /api/v1/logs/state             syslog.State: who has sent something
//	GET    /api/v1/logs/receiver          syslog.Receiver; PUT syslog.Settings
//	GET    /api/v1/logs/watches           the texts that raise an alert; POST adds or (with an id) changes one
//	POST   /api/v1/logs/watches/try       syslog.Trial: what one would have done with the messages that are kept
//	DELETE /api/v1/logs/watches/{watch}
func (s *Server) registerLogs(mux *routes) {
	x := s.opt.Syslog
	if x == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	const base = "/api/v1/logs"
	fail := func(w http.ResponseWriter, err error) {
		if errors.Is(err, syslog.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No such alert text")
			return
		}
		writeError(w, http.StatusBadRequest, driver.Describe(err))
	}
	h("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		v, in := who(r), r.URL.Query()
		// Asked for every line of the log: once for each device is enough. Those that were removed are not shown.
		seen := map[string]bool{}
		for _, d := range s.opt.Store.List() {
			seen[d.ID] = (!v.Limited || v.Sees(d.Site)) && (in.Get("device") == "" || in.Get("device") == d.ID)
		}
		q := syslog.Query{Sees: func(id string) bool { return seen[id] }, Text: in.Get("q"), Level: in.Get("level"), Cursor: in.Get("cursor"), Limit: 200}
		if n, err := strconv.Atoi(in.Get("limit")); err == nil && n > 0 && n <= 5000 {
			q.Limit = n
		}
		for name, at := range map[string]*time.Time{"since": &q.Since, "until": &q.Until} {
			if t := in.Get(name); t != "" {
				var err error
				if *at, err = time.Parse(time.RFC3339, t); err != nil {
					writeError(w, http.StatusBadRequest, "This is no time: "+name)
					return
				}
			}
		}
		p, err := x.Search(q)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	h("GET "+base+"/state", func(w http.ResponseWriter, r *http.Request) {
		v := who(r)
		writeJSON(w, http.StatusOK, x.State(func(id string) bool { return s.sees(v, id, nil) }))
	})
	h("GET "+base+"/receiver", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, x.Receiver()) })
	h("PUT "+base+"/receiver", func(w http.ResponseWriter, r *http.Request) {
		var in syslog.Settings
		if !readJSON(w, r, &in) {
			return
		}
		if err := x.SetSettings(in); err != nil {
			fail(w, err)
			return
		}
		on := func(on bool, port int) string {
			if on {
				return fmt.Sprintf("port %d", port)
			}
			return "off"
		}
		note(r, fmt.Sprintf("Syslog %s, SNMP traps %s, %d days, %d MB", on(in.On, in.Port), on(in.Traps, cmp.Or(in.TrapPort, 162)), in.Days, in.MB))
		w.WriteHeader(http.StatusNoContent)
	})
	h("GET "+base+"/watches", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, x.Watches()) })
	h("POST "+base+"/watches", func(w http.ResponseWriter, r *http.Request) {
		var in syslog.Watch
		if !readJSON(w, r, &in) {
			return
		}
		out, err := x.SaveWatch(in)
		if err != nil {
			fail(w, err)
			return
		}
		note(r, cmp.Or(out.Name, out.ID))
		writeJSON(w, http.StatusOK, out)
	})
	h("POST "+base+"/watches/try", func(w http.ResponseWriter, r *http.Request) {
		var in syslog.Watch
		if !readJSON(w, r, &in) {
			return
		}
		out, err := x.Try(in)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	h("DELETE "+base+"/watches/{watch}", func(w http.ResponseWriter, r *http.Request) {
		out, err := x.DeleteWatch(r.PathValue("watch"))
		if err != nil {
			fail(w, err)
			return
		}
		note(r, out.Name)
		w.WriteHeader(http.StatusNoContent)
	})
}
