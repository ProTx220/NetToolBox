package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/terminal"
)

// SSH terminal to a device.
//
//	GET  /api/v1/devices/{id}/terminal/target   where the terminal connects: {host, port, user, hasPassword}
//	POST /api/v1/devices/{id}/terminal/forget   {"port"}: drop the remembered host key
//	GET  /api/v1/devices/{id}/terminal          WebSocket:
//	  UI -> server: {"type":"open","user","port","password","cols","rows"} first ("" password = the
//	                device's saved one), then binary frames typed into the shell and
//	                {"type":"resize","cols","rows"}
//	  server -> UI: {"type":"connecting"}, {"type":"connected","fingerprint","newKey"}, binary frames the
//	                shell prints, {"type":"closed","error","auth","keyChanged":{"old","new"}} at the end
//
// Only the device's own address is reached: the terminal is not a way to SSH anywhere through the app.

const maxTerminals = 16

var terminalSlots = make(chan struct{}, maxTerminals)

func (s *Server) registerTerminal(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("GET /api/v1/devices/{id}/terminal/target", s.handleTerminalTarget)
	h("POST /api/v1/devices/{id}/terminal/forget", s.handleTerminalForget)
	h("GET /api/v1/devices/{id}/terminal", s.handleTerminal)
}

func (s *Server) keys() *terminal.Keys {
	return terminal.NewKeys(filepath.Join(s.opt.DataDir, "known_hosts"))
}

func (s *Server) handleTerminalTarget(w http.ResponseWriter, r *http.Request) {
	sh, ok := deviceAs[driver.Shell](s, w, r)
	if !ok {
		return
	}
	t := sh.ShellTarget()
	writeJSON(w, http.StatusOK, map[string]any{"host": t.Host, "port": t.Port, "user": t.User, "hasPassword": t.Password != ""})
}

func (s *Server) handleTerminalForget(w http.ResponseWriter, r *http.Request) {
	sh, ok := deviceAs[driver.Shell](s, w, r)
	if !ok {
		return
	}
	var body struct {
		Port int `json:"port"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	port := body.Port
	if port == 0 {
		port = sh.ShellTarget().Port
	}
	if port < 1 || port > 65535 {
		writeError(w, http.StatusBadRequest, "Choose a port from 1 to 65535")
		return
	}
	if err := s.keys().Forget(sh.ShellTarget().Host, port); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not change the list of known keys: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type termOpen struct {
	Type     string `json:"type"`
	User     string `json:"user"`
	Port     int    `json:"port"`
	Password string `json:"password"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
}

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	var sh driver.Shell
	sess, err := s.opt.Monitor.Session(r.PathValue("id"))
	if err == nil {
		var ok bool
		if sh, ok = sess.(driver.Shell); !ok {
			err = errors.New("This device has no terminal")
		}
	}
	c, aerr := websocket.Accept(w, r, nil) // same origin only, like the live channel
	if aerr != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(256 << 10) // a long paste
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	go func() {
		select {
		case <-who(r).done: // signed out, or not an operator any more
			cancel()
		case <-ctx.Done():
		}
	}()

	send := func(v any) {
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		defer wcancel()
		wsjson.Write(wctx, c, v)
	}
	closed := func(msg map[string]any) {
		msg["type"] = "closed"
		send(msg)
		c.Close(websocket.StatusNormalClosure, "")
	}
	if err != nil {
		closed(map[string]any{"error": deviceErrorText(err)})
		return
	}

	var open termOpen
	octx, ocancel := context.WithTimeout(ctx, 30*time.Second)
	err = wsjson.Read(octx, c, &open)
	ocancel()
	if err != nil || open.Type != "open" {
		return
	}
	t := sh.ShellTarget()
	o := terminal.Options{Host: t.Host, Port: t.Port, User: t.User, Password: t.Password, Cols: open.Cols, Rows: open.Rows}
	if open.User != "" {
		o.User = open.User
	}
	if open.Port != 0 {
		o.Port = open.Port
	}
	if open.Password != "" {
		o.Password = open.Password
	}
	if o.Port < 1 || o.Port > 65535 || len(o.User) > 64 {
		closed(map[string]any{"error": "Choose a user and a port from 1 to 65535"})
		return
	}

	select {
	case terminalSlots <- struct{}{}:
		defer func() { <-terminalSlots }()
	default:
		closed(map[string]any{"error": "Too many terminals are open; close one first"})
		return
	}

	send(map[string]any{"type": "connecting"})
	dctx, dcancel := context.WithTimeout(ctx, 20*time.Second)
	term, err := terminal.Dial(dctx, s.keys(), o)
	dcancel()
	if err != nil {
		msg := map[string]any{"error": err.Error()}
		var kc *terminal.KeyChangedError
		switch {
		case errors.As(err, &kc):
			msg["keyChanged"] = map[string]string{"old": kc.Old, "new": kc.New}
		case errors.Is(err, terminal.ErrAuth):
			msg["auth"] = true
		}
		closed(msg)
		return
	}
	defer term.Close()
	send(map[string]any{"type": "connected", "fingerprint": term.Seen.Fingerprint, "newKey": term.Seen.New})

	// What the shell prints goes to the UI as it comes.
	outDone := make(chan struct{})
	go func() {
		defer close(outDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := term.Read(buf)
			if n > 0 {
				wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
				werr := c.Write(wctx, websocket.MessageBinary, buf[:n])
				wcancel()
				if werr != nil {
					cancel()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// What is typed goes to the shell.
	go func() {
		defer cancel()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				if _, err := term.Write(data); err != nil {
					return
				}
				continue
			}
			var m struct {
				Type       string `json:"type"`
				Cols, Rows int
			}
			if json.Unmarshal(data, &m) == nil && m.Type == "resize" {
				term.Resize(m.Cols, m.Rows)
			}
		}
	}()

	select {
	case <-outDone: // everything printed is sent; now say how it ended
		select {
		case <-term.Done():
		case <-time.After(5 * time.Second):
		}
		closed(map[string]any{"error": term.Ended()})
	case <-ctx.Done(): // the UI went away
	}
}

func deviceErrorText(err error) string {
	if errors.Is(err, driver.ErrUnreachable) {
		return "The device is not answering"
	}
	return err.Error()
}
