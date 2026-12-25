package server

import (
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

// What is switched by hand, one thing at a time.
//
//	POST /api/v1/devices/{id}/clients/{do}   {"mac","name"}   block | unblock | reconnect
//	POST /api/v1/devices/{id}/ports/{do}     {"port"}         on | off | cycle: the power (PoE) of a port
//	POST /api/v1/devices/{id}/locate         {"on"}           blink, so that somebody finds it

func (s *Server) registerControl(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("POST /api/v1/devices/{id}/clients/{do}", s.handleClientControl)
	h("POST /api/v1/devices/{id}/ports/{do}", s.handlePortPower)
	h("POST /api/v1/devices/{id}/locate", s.handleLocate)
}

func (s *Server) handleClientControl(w http.ResponseWriter, r *http.Request) {
	do := r.PathValue("do")
	if !slices.Contains([]string{"block", "unblock", "reconnect"}, do) {
		writeError(w, http.StatusNotFound, "No such API endpoint")
		return
	}
	c, ok := deviceAs[driver.ClientController](s, w, r)
	if !ok {
		return
	}
	var body struct{ MAC, Name string }
	if !readJSON(w, r, &body) {
		return
	}
	addr, err := net.ParseMAC(body.MAC)
	if err != nil || len(addr) != 6 {
		writeError(w, http.StatusBadRequest, "Bad MAC address")
		return
	}
	mac := addr.String()
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	// The controller would take any address of its network: somebody limited to some sites gets only the
	// clients their device shows.
	if who(r).Limited {
		l, ok := c.(driver.ClientLister)
		if !ok {
			writeError(w, http.StatusForbidden, "Not for your account")
			return
		}
		list, err := l.Clients(ctx)
		if err != nil {
			writeDeviceError(w, err)
			return
		}
		if !slices.ContainsFunc(list, func(c model.Client) bool { return c.MAC == mac }) {
			writeDeviceError(w, &config.WriteError{Message: "This client is not on the device any more"})
			return
		}
	}
	what := map[string]string{"block": "Blocked", "unblock": "Let back", "reconnect": "Reconnected"}[do]
	if name := strings.TrimSpace(body.Name); name != "" && len(name) <= 100 {
		note(r, what+" "+name+" ("+mac+")")
	} else {
		note(r, what+" "+mac)
	}
	if do == "reconnect" {
		done(w, c.ClientReconnect(ctx, mac))
	} else {
		done(w, c.ClientBlock(ctx, mac, do == "block"))
	}
}

func (s *Server) handlePortPower(w http.ResponseWriter, r *http.Request) {
	do := r.PathValue("do")
	if !slices.Contains([]string{"on", "off", "cycle"}, do) {
		writeError(w, http.StatusNotFound, "No such API endpoint")
		return
	}
	c, ok := deviceAs[driver.PoEController](s, w, r)
	if !ok {
		return
	}
	var body struct{ Port string }
	if !readJSON(w, r, &body) {
		return
	}
	if body.Port == "" || len(body.Port) > 100 {
		writeError(w, http.StatusBadRequest, "Choose a port")
		return
	}
	note(r, body.Port+": "+map[string]string{"on": "power on", "off": "power off", "cycle": "power off and on"}[do])
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	var err error
	if do == "cycle" {
		err = c.PoECycle(ctx, body.Port)
	} else {
		err = c.PoESet(ctx, body.Port, do == "on")
	}
	s.changed(w, r, err)
}

func (s *Server) handleLocate(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.Locator](s, w, r)
	if !ok {
		return
	}
	var body struct{ On bool }
	if !readJSON(w, r, &body) {
		return
	}
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	s.changed(w, r, c.Locate(ctx, body.On))
}

// changed answers, and has the device asked anew: its page shows the change at once.
func (s *Server) changed(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		s.opt.Monitor.PollSoon([]string{r.PathValue("id")})
	}
	done(w, err)
}
