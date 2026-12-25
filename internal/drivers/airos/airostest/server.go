// Package airostest is a pretend airMAX radio for tests and for trying NetToolBox without one: airOS 8
// or, with Old, airOS 6. Its answers follow the recordings in open-source projects; the pages sta.cgi and
// iflist.cgi of airOS 6 are from memory.
package airostest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

type obj = map[string]any

type Server struct {
	User, Password string
	Old            bool   // airOS 6
	Bare           bool   // airOS 6 without sta.cgi and iflist.cgi
	Mode           string // ap-ptmp (as when empty), ap-ptp, sta-ptp; airOS 6: ap, sta
	Name           string
	Stations       int
	Away           time.Duration // how long a restart takes

	mu       sync.Mutex
	begun    time.Time
	sessions map[string]string // cookie -> CSRF id
	down     time.Time

	Logins, Asked, Restarts int
}

func (s *Server) init() {
	if s.begun.IsZero() {
		s.begun, s.sessions = time.Now().Add(-73*time.Hour), map[string]string{}
	}
	if s.Mode == "" {
		s.Mode = map[bool]string{false: "ap-ptmp", true: "ap"}[s.Old]
	}
	if s.Name == "" {
		s.Name = "roof"
	}
	if s.Stations == 0 {
		s.Stations = 3
	}
	if s.single() {
		s.Stations = 1
	}
}

func (s *Server) station() bool { return strings.HasPrefix(s.Mode, "sta") }
func (s *Server) single() bool  { return s.station() || strings.HasSuffix(s.Mode, "-ptp") }

// SignOut ends all sessions.
func (s *Server) SignOut() {
	s.mu.Lock()
	s.sessions = map[string]string{}
	s.mu.Unlock()
}

func (s *Server) Count() (logins, asked int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Logins, s.Asked
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if time.Since(s.down) < s.Away {
		if h, ok := w.(http.Hijacker); ok {
			if c, _, err := h.Hijack(); err == nil {
				c.Close()
			}
		}
		return
	}
	cookie, csrf, in := "", "", false
	for _, c := range r.Cookies() {
		if strings.HasPrefix(c.Name, "AIROS_") {
			cookie = c.Value
			csrf, in = s.sessions[cookie]
		}
	}
	in = in && csrf != "-"
	switch {
	case r.URL.Path == "/api/auth" && !s.Old:
		s.login(w, r)
		return
	case r.URL.Path == "/login.cgi" && s.Old:
		s.loginOld(w, r, cookie)
		return
	case !in && s.Old:
		if r.URL.Path == "/api/auth" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/login.cgi?uri="+r.URL.Path, http.StatusFound)
		return
	case !in || !s.Old && r.Header.Get("X-Csrf-Id") != csrf:
		reply(w, 403, obj{"error": "Forbidden"})
		return
	}
	switch {
	case r.URL.Path == "/status.cgi":
		s.Asked++
		if s.Old {
			reply(w, 200, s.statusOld())
		} else {
			reply(w, 200, s.status())
		}
	case r.URL.Path == "/index.cgi" && s.Old:
		fmt.Fprint(w, "<html>airOS</html>")
	case r.URL.Path == "/sta.cgi" && s.Old && !s.Bare:
		reply(w, 200, s.stationsOld())
	case r.URL.Path == "/iflist.cgi" && s.Old && !s.Bare:
		n := s.moved()
		reply(w, 200, obj{"interfaces": []obj{{"ifname": "eth0", "stats": obj{"rx_bytes": n, "tx_bytes": n / 4}}, {"ifname": "ath0", "stats": obj{"rx_bytes": n / 4, "tx_bytes": n}}}})
	case r.URL.Path == "/reboot.cgi" && r.Method == http.MethodPost && r.FormValue("reboot") == "yes":
		s.Restarts++
		s.down, s.begun, s.sessions = time.Now(), time.Now(), map[string]string{}
		if s.Old {
			fmt.Fprint(w, "<html>Rebooting</html>")
		} else {
			reply(w, 200, obj{"ok": true})
		}
	case r.URL.Path == "/logout.cgi":
		delete(s.sessions, cookie)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	s.Logins++
	var b struct{ Username, Password string }
	_ = json.NewDecoder(r.Body).Decode(&b)
	if b.Username != s.User || b.Password != s.Password {
		reply(w, 403, obj{"error": "Invalid credentials"})
		return
	}
	id := fmt.Sprintf("tok%d", s.Logins)
	s.sessions[id] = "csrf-" + id
	http.SetCookie(w, &http.Cookie{Name: "AIROS_802AA864A712", Value: id, Path: "/", HttpOnly: true})
	w.Header().Set("X-CSRF-ID", s.sessions[id])
	reply(w, 200, obj{"boardinfo": obj{}})
}

func (s *Server) loginOld(w http.ResponseWriter, r *http.Request, cookie string) {
	if r.Method != http.MethodPost {
		id := fmt.Sprintf("sid%d", len(s.sessions)+100*s.Logins+1)
		s.sessions[id] = "-"
		http.SetCookie(w, &http.Cookie{Name: "AIROS_SESSIONID", Value: id, Path: "/"})
		fmt.Fprint(w, "<html><form></form></html>")
		return
	}
	s.Logins++
	if _, known := s.sessions[cookie]; !known || r.FormValue("username") != s.User || r.FormValue("password") != s.Password {
		fmt.Fprint(w, "<html>Invalid credentials.<form></form></html>")
		return
	}
	s.sessions[cookie] = "in"
	http.Redirect(w, r, r.FormValue("uri"), http.StatusFound)
}

func (s *Server) uptime() int { return int(time.Since(s.begun).Seconds()) }

// moved: 40 Mbit/s.
func (s *Server) moved() int64 { return 9e9 + int64(time.Since(s.begun).Seconds()*5e6) }

func (s *Server) stations() []obj {
	l := []obj{}
	for i := range s.Stations {
		name, platform := fmt.Sprintf("home-%02d", i+1), "LiteBeam 5AC"
		if s.single() {
			name, platform = "far-end", "NanoStation 5AC loco"
		}
		l = append(l, obj{"mac": fmt.Sprintf("24:5A:4C:00:01:%02X", i+1), "lastip": fmt.Sprintf("10.20.30.%d", 101+i), "signal": -59 - 3*i, "rssi": 37, "noisefloor": -89,
			"distance": 1200 + 400*i, "uptime": 170281, "stats": obj{"rx_bytes": 206938324766, "tx_bytes": 5265602738},
			"remote": obj{"hostname": name, "platform": platform, "version": "WA.ar934x.v8.7.17.48152.250620.2132", "uptime": 265320, "signal": -58}})
	}
	return l
}

func (s *Server) status() obj {
	n := s.moved()
	return obj{
		"host": obj{"hostname": s.Name, "uptime": s.uptime(), "fwversion": "v8.7.17", "devmodel": "NanoStation 5AC loco", "netrole": "bridge", "loadavg": 0.412598,
			"totalram": 63447040, "freeram": 16564224, "temperature": 0, "cpuload": 10.10101},
		"wireless": obj{"essid": "roof-5g", "mode": s.Mode, "frequency": 5500, "center1_freq": 5530, "chanbw": 80, "txpower": -3, "distance": 0, "noisef": -89,
			"security": "WPA2", "apmac": "80:2A:A8:64:A7:12", "count": s.Stations, "sta": s.stations(),
			"throughput": obj{"rx": 9907, "tx": 222}, "polling": obj{"dl_capacity": 647400, "ul_capacity": 540540}},
		"interfaces": []obj{
			{"ifname": "eth0", "hwaddr": "80:2A:A8:64:A7:12", "enabled": true, "mtu": 1500, "status": obj{"plugged": true, "speed": 1000, "duplex": true, "tx_bytes": n / 4, "rx_bytes": n, "ipaddr": "0.0.0.0"}},
			{"ifname": "ath0", "hwaddr": "80:2A:A8:65:A7:12", "enabled": true, "mtu": nil, "status": obj{"plugged": false, "speed": 0, "tx_bytes": n, "rx_bytes": n / 4, "ipaddr": "0.0.0.0"}},
			{"ifname": "br0", "hwaddr": "80:2A:A8:64:A7:12", "enabled": true, "mtu": 1500, "status": obj{"plugged": true, "speed": 0, "tx_bytes": 236295176, "rx_bytes": 204802727, "ipaddr": "10.20.30.5"}}},
		"gps": obj{"lat": 50.45011, "lon": 30.52341, "fix": 1},
	}
}

func (s *Server) statusOld() obj {
	count := s.Stations
	return obj{
		"host": obj{"hostname": s.Name, "uptime": s.uptime(), "fwversion": "v6.3.16", "fwprefix": "XW", "devmodel": "NanoStation M5 ", "netrole": "bridge",
			"totalram": 63012864, "freeram": 34410496, "cpuload": 25.51},
		"wireless": obj{"essid": "roof-5g", "mode": s.Mode, "frequency": 5180, "chanbw": 40, "txpower": 24, "distance": 750, "ccq": 991, "txrate": "270", "rxrate": "216",
			"signal": -64, "noisef": -99, "security": "WPA2", "apmac": "80:2A:A8:64:A7:12", "count": count, "polling": obj{"enabled": 1, "capacity": 62}},
		"interfaces": []obj{
			{"ifname": "eth0", "hwaddr": "80:2A:A8:64:A7:12", "enabled": true, "status": obj{"plugged": true, "speed": 100, "duplex": true}},
			{"ifname": "ath0", "hwaddr": "80:2A:A8:65:A7:12", "enabled": true, "status": obj{"plugged": true, "speed": 0}}},
	}
}

func (s *Server) stationsOld() []obj {
	l := s.stations()
	for _, x := range l {
		x["name"] = x["remote"].(obj)["hostname"]
		x["remote"] = obj{"platform": "NanoStation M5", "version": "XW.ar934x.v6.3.16.33429.241004.1620", "uptime": 1000}
	}
	return l
}
