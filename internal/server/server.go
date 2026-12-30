// Package server is the HTTP side shared by both modes: the API, the live WebSocket and the web UI.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/audit"
	"nettoolbox/internal/auth"
	"nettoolbox/internal/backups"
	"nettoolbox/internal/bulk"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/https"
	"nettoolbox/internal/inbox"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/policy"
	"nettoolbox/internal/reports"
	"nettoolbox/internal/snapshots"
	"nettoolbox/internal/speedtest"
	"nettoolbox/internal/syslog"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/tiles"
	"nettoolbox/internal/topology"
	"nettoolbox/internal/trends"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/users"
	"nettoolbox/internal/vulns"
	"nettoolbox/internal/webui"
)

type Mode string

const (
	ModeDesktop Mode = "desktop"
	ModeServer  Mode = "server"
)

const cookieName = "ntb_session"

type Options struct {
	Mode      Mode
	Version   string
	DataDir   string
	Token     string // desktop: of the window; server: makes the first administrator
	OnQuit    func() // desktop: "Quit" in the UI (needed when the UI runs in a browser tab)
	Store     *inventory.Store
	Monitor   *monitor.Manager
	Snaps     *snapshots.Service
	Configs   *configs.Store
	Speed     *speedtest.Service
	Alerts    *alerts.Service
	Backups   *backups.Service
	Bulk      *bulk.Service
	Topology  *topology.Service
	Tiles     *tiles.Service
	Templates *templates.Service
	Updates   *updates.Service
	Vulns     *vulns.Service
	Exposure  *exposure.Service
	Policy    *policy.Keeper
	Syslog    *syslog.Service
	Reports   *reports.Service
	Trends    *trends.Service
	Inbox     *inbox.Service
	Audit     *audit.Log
	Users     *users.Service // nil on the desktop
	TLS       *https.Keeper  // nil: plain HTTP
	// TrustProxy: a reverse proxy in front says who asks (X-Forwarded-For).
	TrustProxy bool
	// Desktop: a second start asks the running app to come to the front, with this token.
	ShowToken string
	OnShow    func()
}

type Server struct {
	opt     Options
	started time.Time
}

func New(opt Options) *Server { return &Server{opt: opt, started: time.Now()} }

func (s *Server) Handler() http.Handler { return securityHeaders(s.routes()) }

func (s *Server) routes() *routes {
	mux := &routes{ServeMux: http.NewServeMux()}

	// Public
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /auth", s.handleAuthLink)
	mux.HandleFunc("POST /show", s.handleShow)
	mux.HandleFunc("GET /api/v1/auth", s.handleAuthState)
	mux.HandleFunc("POST /api/v1/setup", s.handleSetup)
	mux.HandleFunc("POST /api/v1/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/logout", s.handleLogout)

	// Behind the session
	mux.Handle("GET /api/v1/info", s.authed(http.HandlerFunc(s.handleInfo)))
	mux.Handle("GET /api/v1/ws", s.authed(http.HandlerFunc(s.handleWS)))
	mux.Handle("POST /api/v1/quit", s.authed(http.HandlerFunc(s.handleQuit)))
	mux.Handle("GET /api/v1/drivers", s.authed(http.HandlerFunc(s.handleDrivers)))
	mux.Handle("GET /api/v1/devices", s.authed(http.HandlerFunc(s.handleListDevices)))
	mux.Handle("POST /api/v1/devices", s.authed(http.HandlerFunc(s.handleCreateDevice)))
	mux.Handle("POST /api/v1/devices/test", s.authed(http.HandlerFunc(s.handleTestDevice)))
	mux.Handle("GET /api/v1/devices/{id}", s.authed(http.HandlerFunc(s.handleGetDevice)))
	mux.Handle("PUT /api/v1/devices/{id}", s.authed(http.HandlerFunc(s.handleUpdateDevice)))
	mux.Handle("DELETE /api/v1/devices/{id}", s.authed(http.HandlerFunc(s.handleDeleteDevice)))
	mux.Handle("POST /api/v1/devices/{id}/poll", s.authed(http.HandlerFunc(s.handlePollDevice)))
	mux.Handle("POST /api/v1/devices/{id}/reboot", s.authed(http.HandlerFunc(s.handleRebootDevice)))
	mux.Handle("GET /api/v1/devices/{id}/settings/tree", s.authed(http.HandlerFunc(s.handleSettingsTree)))
	mux.Handle("GET /api/v1/devices/{id}/settings/page", s.authed(http.HandlerFunc(s.handleSettingsPage)))
	mux.Handle("GET /api/v1/devices/{id}/settings/data", s.authed(http.HandlerFunc(s.handleSettingsRead)))
	mux.Handle("POST /api/v1/devices/{id}/settings/data", s.authed(http.HandlerFunc(s.handleSettingsWrite)))
	s.registerMaintenance(mux)
	s.registerPackages(mux)
	s.registerTerminal(mux)
	s.registerControl(mux)
	s.registerActivity(mux)
	s.registerSnapshots(mux)
	s.registerConfigs(mux)
	s.registerDiagnostics(mux)
	s.registerFleet(mux)
	s.registerInbox(mux)
	s.registerManaged(mux)
	s.registerAlerts(mux)
	s.registerBackups(mux)
	s.registerBulk(mux)
	s.registerTopology(mux)
	s.registerPlaces(mux)
	s.registerTemplates(mux)
	s.registerUpdates(mux)
	s.registerVulns(mux)
	s.registerExposure(mux)
	s.registerPolicy(mux)
	s.registerLogs(mux)
	s.registerReports(mux)
	s.registerTrends(mux)
	s.registerAccess(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "No such API endpoint")
	})

	// The web UI itself carries no data, so it loads without a session and shows the login form.
	mux.ServeMux.Handle("/", webui.Handler())
	return mux
}

type info struct {
	User      personJSON `json:"user"`
	Name      string     `json:"name"`
	Version   string     `json:"version"`
	Mode      Mode       `json:"mode"`
	OS        string     `json:"os"`
	Arch      string     `json:"arch"`
	GoVersion string     `json:"goVersion"`
	StartedAt time.Time  `json:"startedAt"`
	// The certificate, when the server speaks TLS itself
	Certificate *https.Info `json:"certificate,omitempty"`
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	i := info{
		User:      s.person(r),
		Name:      "NetToolBox",
		Version:   s.opt.Version,
		Mode:      s.opt.Mode,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		GoVersion: runtime.Version(),
		StartedAt: s.started,
	}
	if s.opt.TLS != nil {
		c := s.opt.TLS.Info()
		i.Certificate = &c
	}
	writeJSON(w, http.StatusOK, i)
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	if s.opt.Mode != ModeDesktop || s.opt.OnQuit == nil {
		writeError(w, http.StatusForbidden, "Only the desktop app can be quit from the UI")
		return
	}
	w.WriteHeader(http.StatusNoContent)
	go s.opt.OnQuit()
}

// handleShow has its own token, which can do nothing else (see package instance).
func (s *Server) handleShow(w http.ResponseWriter, r *http.Request) {
	if s.opt.OnShow == nil || !auth.Equal(r.Header.Get("X-Show-Token"), s.opt.ShowToken) {
		writeError(w, http.StatusForbidden, "Not allowed")
		return
	}
	go s.opt.OnShow()
	w.WriteHeader(http.StatusNoContent)
}

// Live channel, one per open UI.
//
//	server -> UI: {"type":"tick", ...} every second; {"type":"device", "deviceId", "snapshot"} after each
//	              poll; {"type":"removed", "deviceId"}; {"type":"alert", "deviceId", "alert"}: new, changed or over;
//	              {"type":"open", "path"}: desktop app, a notification was clicked
//	UI -> server: {"type":"watch", "id"} / {"type":"unwatch", "id"}: poll that device fast while it is open
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil) // same-origin only (the default)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	v := who(r)

	var events <-chan monitor.Event
	if s.opt.Monitor != nil {
		ch, unsub := s.opt.Monitor.Hub().Subscribe()
		defer unsub()
		events = ch
	}

	var wmu sync.Mutex
	watches := map[string]func(){}
	defer func() {
		wmu.Lock()
		for _, stop := range watches {
			stop()
		}
		wmu.Unlock()
	}()
	go func() {
		defer cancel()
		for {
			var msg struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			}
			if err := wsjson.Read(ctx, c, &msg); err != nil {
				return
			}
			if s.opt.Monitor == nil || msg.ID == "" {
				continue
			}
			wmu.Lock()
			switch msg.Type {
			case "watch":
				if _, ok := watches[msg.ID]; !ok && len(watches) < 16 && s.sees(v, msg.ID, nil) {
					watches[msg.ID] = s.opt.Monitor.Watch(msg.ID)
				}
			case "unwatch":
				if stop, ok := watches[msg.ID]; ok {
					stop()
					delete(watches, msg.ID)
				}
			}
			wmu.Unlock()
		}
	}()

	send := func(v any) bool {
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		defer wcancel()
		return wsjson.Write(wctx, c, v) == nil
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if !send(map[string]any{
			"type":       "tick",
			"time":       time.Now(),
			"uptimeSec":  int64(time.Since(s.started).Seconds()),
			"goroutines": runtime.NumGoroutine(),
			"heapMB":     float64(m.HeapAlloc) / (1 << 20),
		}) {
			return
		}
	wait:
		for {
			select {
			case <-ctx.Done():
				c.Close(websocket.StatusNormalClosure, "")
				return
			case <-v.done: // signed out, or other rights: the UI comes back with a new channel
				c.Close(websocket.StatusPolicyViolation, "rights changed")
				return
			case e, ok := <-events:
				if !ok {
					return
				}
				if e.Type != "removed" && !s.sees(v, e.DeviceID, nil) {
					continue
				}
				if !send(e) {
					return
				}
			case <-t.C:
				break wait
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Content-Security-Policy",
			"default-src 'self'; connect-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		h.ServeHTTP(w, r)
	})
}
