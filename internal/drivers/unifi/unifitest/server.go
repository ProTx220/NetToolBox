// Package unifitest is a pretend UniFi controller for tests and for trying NetToolBox without one. It
// answers the requests the unifi driver makes the way a UniFi OS console, or with Classic a Network
// Server, does: the login, the cookie and CSRF token, sites, devices, clients and restarts.
//
// What it answers was put together from what open-source clients read; no real controller was recorded.
package unifitest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Server struct {
	Classic        bool // a Network Server instead of a UniFi OS console
	User, Password string
	Key            string
	SecondFactor   bool
	Report         time.Duration // how often devices report to the controller; their counters move only then
	Away           time.Duration // how long a restart takes
	APs            int           // access points at the office
	ReadOnly       bool          // the account may only look
	Events         bool          // an older version: "events" instead of the system log

	mu       sync.Mutex
	begun    time.Time
	sessions map[string]string // cookie -> CSRF token
	lost     map[string]time.Time
	restarts map[string]time.Time
	down     bool
	removed  map[string]bool

	overrides    map[string][]obj
	dark, cycled map[devPort]time.Time
	locating     map[string]bool
	upgrades     map[string]time.Time
	blocked      map[string]obj

	Logins, DeviceCalls int
	LogCalls            int
	Commands            []string
}

const (
	Gateway = "74:ac:b9:00:00:01"
	Core    = "74:ac:b9:00:01:01"
	HallAP  = "74:ac:b9:00:02:01"
)

func (s *Server) init() {
	if s.begun.IsZero() {
		s.begun = time.Now()
		s.sessions, s.lost, s.restarts, s.removed = map[string]string{}, map[string]time.Time{}, map[string]time.Time{}, map[string]bool{}
		s.initManage()
	}
	if s.Report == 0 {
		s.Report = 5 * time.Second
	}
	if s.Away == 0 {
		s.Away = 20 * time.Second
	}
	if s.APs == 0 {
		s.APs = 4
	}
}

// Lose cuts a device off, or brings it back.
func (s *Server) Lose(mac string, away bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if away {
		s.lost[mac] = time.Now()
	} else {
		delete(s.lost, mac)
	}
}

// Remove: somebody deletes the device on the controller.
func (s *Server) Remove(mac string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	s.removed[mac] = true
}

// Stop: the console answers, but UniFi Network on it does not run.
func (s *Server) Stop(down bool) {
	s.mu.Lock()
	s.down = down
	s.mu.Unlock()
}

// SignOut ends all sessions.
func (s *Server) SignOut() {
	s.mu.Lock()
	s.sessions = map[string]string{}
	s.mu.Unlock()
}

func (s *Server) Count() (logins, devices int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Logins, s.DeviceCalls
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, data any) {
	reply(w, 200, map[string]any{"meta": map[string]any{"rc": "ok"}, "data": data})
}

func bad(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]any{"meta": map[string]any{"rc": "error", "msg": msg}, "data": []any{}})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	login, logout, prefix, cookie := "/api/auth/login", "/api/auth/logout", "/proxy/network", "TOKEN"
	if s.Classic {
		login, logout, prefix, cookie = "/api/login", "/api/logout", "", "unifises"
	}
	switch r.URL.Path {
	case "/":
		if s.Classic {
			http.Redirect(w, r, "/manage", http.StatusFound)
			return
		}
		fmt.Fprint(w, "<!doctype html><title>UniFi OS</title>")
		return
	case login:
		s.login(w, r, cookie)
		return
	}
	csrf, in := "", false
	if c, err := r.Cookie(cookie); err == nil {
		csrf, in = s.sessions[c.Value]
	}
	byKey := s.Key != "" && r.Header.Get("X-Api-Key") == s.Key
	if !in && !byKey {
		if s.Classic {
			bad(w, 401, "api.err.LoginRequired")
		} else {
			reply(w, 401, map[string]any{"error": map[string]any{"code": 401, "message": "Unauthorized"}})
		}
		return
	}
	if !byKey && !s.Classic && r.Method != http.MethodGet && r.Header.Get("X-Csrf-Token") != csrf {
		reply(w, 403, map[string]any{"error": map[string]any{"code": 403, "message": "invalid csrf token"}})
		return
	}
	if r.URL.Path == logout {
		c, _ := r.Cookie(cookie)
		delete(s.sessions, c.Value)
		reply(w, 200, map[string]any{})
		return
	}
	inside, app := strings.CutPrefix(r.URL.Path, prefix)
	if app && strings.HasPrefix(inside, "/dl/") && !s.down {
		s.dl(w, inside)
		return
	}
	if rest, v2 := strings.CutPrefix(inside, "/v2/api/site/"); app && v2 && !s.Events && !s.down && r.Method == http.MethodPost {
		if site, what, _ := strings.Cut(rest, "/"); what == "system-log/all" {
			s.systemLog(w, r, site)
			return
		}
	}
	path, found := strings.CutPrefix(inside, "/api/")
	if !app || !found {
		reply(w, 404, map[string]any{"error": map[string]any{"code": 404, "message": "Not Found"}})
		return
	}
	if s.down {
		http.Error(w, "<html>502 Bad Gateway</html>", http.StatusBadGateway)
		return
	}
	s.api(w, r, path)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, cookie string) {
	s.Logins++
	var b struct{ Username, Password string }
	_ = json.NewDecoder(r.Body).Decode(&b)
	if r.Method != http.MethodPost || b.Username != s.User || b.Password != s.Password || s.User == "" {
		if s.Classic {
			bad(w, 400, "api.err.Invalid")
		} else {
			reply(w, 403, map[string]any{"code": "AUTHENTICATION_FAILED_INVALID_CREDENTIALS", "message": "Invalid username or password"})
		}
		return
	}
	if s.SecondFactor {
		if s.Classic {
			bad(w, 400, "api.err.Ubic2faTokenRequired")
		} else {
			reply(w, 499, map[string]any{"code": "MFA_AUTH_REQUIRED", "message": "MFA required"})
		}
		return
	}
	csrf := fmt.Sprintf("csrf-%d", s.Logins)
	claims, _ := json.Marshal(map[string]string{"csrfToken": csrf})
	token := "h." + base64.RawURLEncoding.EncodeToString(claims) + fmt.Sprintf(".s%d", s.Logins)
	s.sessions[token] = csrf
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil})
	if s.Classic {
		ok(w, []any{})
		return
	}
	// The token itself is only in the cookie, as on older consoles; those of today send the header too.
	reply(w, 200, map[string]any{"username": s.User, "twoFactorAuth": "2fa off"})
}

func (s *Server) api(w http.ResponseWriter, r *http.Request, path string) {
	if path == "self/sites" {
		ok(w, []any{
			map[string]any{"_id": "s1", "name": "default", "desc": "Office", "role": "admin"},
			map[string]any{"_id": "s2", "name": "k3w9x1zz", "desc": "Warehouse", "role": "admin"},
		})
		return
	}
	rest, found := strings.CutPrefix(path, "s/")
	site, what, _ := strings.Cut(rest, "/")
	if !found || (site != "default" && site != "k3w9x1zz") {
		bad(w, 401, "api.err.NoSiteContext")
		return
	}
	switch {
	case what == "stat/sysinfo":
		i := map[string]any{"name": "Office console", "hostname": "udm-office", "version": "9.4.19", "build": "atag_9.4.19",
			"timezone": "Europe/Kyiv", "uptime": int(time.Since(s.begun).Seconds()) + 6*86400}
		if !s.Classic {
			i["ubnt_device_type"], i["console_display_version"] = "UDMPRO", "4.3.6"
		}
		ok(w, []any{i})
	case what == "stat/device":
		s.DeviceCalls++
		ok(w, s.devices(site))
	case what == "stat/sta":
		ok(w, s.stations(site))
	case what == "rest/user" && r.Method == http.MethodGet:
		ok(w, s.users(site))
	case what == "stat/event" && s.Events:
		s.events(w, r, site)
	case s.ReadOnly:
		bad(w, 403, "api.err.NoPermission")
	case strings.HasPrefix(what, "rest/device/") && r.Method == http.MethodPut:
		s.put(w, r, site, strings.TrimPrefix(what, "rest/device/"))
	case r.Method != http.MethodPost:
		bad(w, 404, "api.err.NotFound")
	case what == "cmd/devmgr":
		s.devmgr(w, r, site)
	case what == "cmd/stamgr":
		s.stamgr(w, r, site)
	case what == "cmd/productinfo":
		ok(w, []any{})
	case what == "cmd/backup":
		s.Commands = append(s.Commands, "backup")
		ok(w, []any{obj{"url": backupPath}})
	default:
		bad(w, 404, "api.err.NotFound")
	}
}
