// Package uisptest is a pretend UISP server for tests and for trying NetToolBox without one: a small
// provider with two towers, the links between them and customers.
//
// What it answers was put together from what open-source clients read; no real UISP was recorded. The
// login, the restart and the entries of the log are from memory and checked by nobody.
package uisptest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type obj = map[string]any

type Server struct {
	User, Password string
	Token          string // an API token
	ReadOnly       bool   // the token or the account may only look
	SecondFactor   bool
	Customers      int           // homes served by the first tower
	Report         time.Duration // how often devices report; their counters move only then
	Away           time.Duration // how long a restart takes
	Shape          string        // "empty": no devices; "odd": answers nobody expects

	mu       sync.Mutex
	begun    time.Time
	sessions map[string]bool
	lost     map[string]time.Time
	restarts map[string]time.Time
	removed  map[string]bool
	down     bool
	busy     bool

	Logins, DeviceCalls int
	Restarted           []string
	events              []obj
}

func (s *Server) init() {
	if !s.begun.IsZero() {
		return
	}
	s.begun = time.Now()
	s.sessions, s.lost, s.restarts, s.removed = map[string]bool{}, map[string]time.Time{}, map[string]time.Time{}, map[string]bool{}
	if s.Report == 0 {
		s.Report = 15 * time.Second
	}
	if s.Away == 0 {
		s.Away = 30 * time.Second
	}
	if s.Customers == 0 {
		s.Customers = 5
	}
	for i := range 450 { // more than one page
		at := s.begun.Add(-time.Duration(450-i) * 17 * time.Minute)
		n := i%s.Customers + 1
		e := obj{"level": "info", "message": fmt.Sprintf("Backup of Home %03d has been created", n), "tags": []string{"device", "device-backup"},
			"device": obj{"id": ID(100 + n), "name": fmt.Sprintf("Home %03d", n)}}
		switch i % 9 {
		case 3:
			e["level"], e["message"], e["tags"] = "warning", fmt.Sprintf("Home %03d is disconnected", n), []string{"device-state"}
		case 7:
			e["message"], e["tags"], e["device"] = "User admin logged in", []string{"login"}, nil
		}
		s.log(at, e)
	}
}

func (s *Server) log(at time.Time, e obj) {
	e["id"], e["timestamp"] = fmt.Sprintf("log-%d", len(s.events)+1), at.UTC().Format("2006-01-02T15:04:05.000Z")
	s.events = append(s.events, e)
}

func (s *Server) lock() func() {
	s.mu.Lock()
	s.init()
	return s.mu.Unlock
}

// Lose cuts a device off, or brings it back.
func (s *Server) Lose(id string, away bool) {
	defer s.lock()()
	if away {
		s.lost[id] = time.Now()
	} else {
		delete(s.lost, id)
	}
}

// Remove: somebody deletes the device in UISP.
func (s *Server) Remove(id string) {
	defer s.lock()()
	s.removed[id] = true
}

// Stop: the web server answers, but UISP behind it does not run.
func (s *Server) Stop(down bool) {
	defer s.lock()()
	s.down = down
}

// Busy: UISP asks for fewer requests.
func (s *Server) Busy(on bool) {
	defer s.lock()()
	s.busy = on
}

// SignOut ends all sessions.
func (s *Server) SignOut() {
	defer s.lock()()
	s.sessions = map[string]bool{}
}

func (s *Server) Count() (logins, devices int) {
	defer s.lock()()
	return s.Logins, s.DeviceCalls
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func bad(w http.ResponseWriter, status int, msg string) {
	reply(w, status, obj{"statusCode": status, "error": http.StatusText(status), "message": msg})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer s.lock()()
	path, api := strings.CutPrefix(r.URL.Path, "/nms/api/v2.1")
	switch {
	case s.down:
		http.Error(w, "<html>502 Bad Gateway</html>", http.StatusBadGateway)
		return
	case !api:
		fmt.Fprint(w, "<!doctype html><title>UISP</title>")
		return
	case s.busy:
		bad(w, 429, "Too Many Requests")
		return
	case path == "/user/login" && r.Method == http.MethodPost:
		s.login(w, r)
		return
	}
	token := r.Header.Get("X-Auth-Token")
	if token == "" || !(s.sessions[token] || token == s.Token) {
		bad(w, 401, "Unauthorized")
		return
	}
	if r.Method != http.MethodGet && path != "/user/logout" && s.ReadOnly {
		bad(w, 403, "Forbidden")
		return
	}
	id, restart := strings.CutSuffix(strings.TrimPrefix(path, "/devices/"), "/restart")
	switch {
	case path == "/user/logout" && r.Method == http.MethodPost:
		delete(s.sessions, token)
		reply(w, 200, obj{"result": true, "message": "Logged out"})
	case restart && r.Method == http.MethodPost:
		if !slices.ContainsFunc(s.devices(), func(d obj) bool { return d["identification"].(obj)["id"] == id }) {
			bad(w, 404, "Device not found")
			return
		}
		s.restarts[id] = time.Now()
		s.Restarted = append(s.Restarted, id)
		s.log(time.Now(), obj{"level": "info", "message": "Restart was requested", "tags": []string{"device"}, "device": obj{"id": id, "name": id}})
		reply(w, 200, obj{"result": true, "message": "Restarted"})
	case r.Method != http.MethodGet:
		bad(w, 404, "Not Found")
	case path == "/nms/version":
		reply(w, 200, obj{"version": "2.4.206"})
	case path == "/devices":
		s.DeviceCalls++
		switch s.Shape {
		case "empty":
			reply(w, 200, []obj{})
		case "odd":
			reply(w, 200, obj{"devices": "moved"})
		default:
			reply(w, 200, s.devices())
		}
	case path == "/data-links":
		reply(w, 200, s.links())
	case path == "/logs":
		s.logs(w, r)
	default:
		bad(w, 404, "Not Found")
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	s.Logins++
	var b struct{ Username, Password string }
	_ = json.NewDecoder(r.Body).Decode(&b)
	switch {
	case s.User == "" || b.Username != s.User || b.Password != s.Password:
		bad(w, 401, "Invalid username or password.")
	case s.SecondFactor:
		reply(w, 201, obj{"id": "2fa", "message": "Second factor required"})
	default:
		token := fmt.Sprintf("session-%d", s.Logins)
		s.sessions[token] = true
		w.Header().Set("x-auth-token", token)
		reply(w, 200, obj{"username": s.User, "role": "superadmin"})
	}
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	if s.Shape == "odd" {
		reply(w, 200, obj{"items": []obj{{"what": "something"}}})
		return
	}
	q := r.URL.Query()
	count, _ := strconv.Atoi(q.Get("count"))
	page, _ := strconv.Atoi(q.Get("page"))
	if count < 1 || page < 1 {
		bad(w, 400, "count and page are required")
		return
	}
	hits := []obj{}
	for _, e := range slices.Backward(s.events) {
		dev, _ := e["device"].(obj)
		if (q.Get("deviceId") == "" || dev["id"] == q.Get("deviceId")) && (q.Get("tag") == "" || slices.Contains(e["tags"].([]string), q.Get("tag"))) &&
			strings.Contains(strings.ToLower(e["message"].(string)), strings.ToLower(q.Get("query"))) {
			hits = append(hits, e)
		}
	}
	from := min((page-1)*count, len(hits))
	reply(w, 200, obj{"items": hits[from:min(from+count, len(hits))],
		"pagination": obj{"total": len(hits), "count": count, "page": page, "pages": (len(hits) + count - 1) / count}})
}
