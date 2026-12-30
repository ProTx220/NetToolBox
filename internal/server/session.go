package server

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"rsc.io/qr"

	"nettoolbox/internal/audit"
	"nettoolbox/internal/auth"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/users"
)

// Signing in. The server has accounts (package users); its access token only makes the first
// administrator. The desktop opens its window with a token of its own and has no accounts.

// GET /auth?token=...: the desktop window is opened with this link; it trades the token for a cookie,
// so the token does not stay in the address. &to= is the page to begin with.
func (s *Server) handleAuthLink(w http.ResponseWriter, r *http.Request) {
	if s.opt.Users == nil && auth.Equal(r.URL.Query().Get("token"), s.opt.Token) {
		s.setCookie(w, r, s.opt.Token)
	}
	to := r.URL.Query().Get("to")
	if !pagePath.MatchString(to) {
		to = "/"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// pagePath is a page of our own, never another site ("//host").
var pagePath = regexp.MustCompile(`^(/[A-Za-z0-9_-]+)+$`)

// GET /api/v1/auth: what the sign-in page has to ask for.
func (s *Server) handleAuthState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"setup": s.opt.Users != nil && s.opt.Users.Empty(), "accounts": s.opt.Users != nil})
}

// POST /api/v1/setup {token, name, password}: the first administrator.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var body struct{ Token, Name, Password string }
	if !decode(w, r, &body) {
		return
	}
	if s.opt.Users == nil || !s.opt.Users.Empty() {
		writeError(w, http.StatusForbidden, "This server has an administrator already")
		return
	}
	if !auth.Equal(body.Token, s.opt.Token) {
		time.Sleep(500 * time.Millisecond) // slow down guessing
		writeError(w, http.StatusBadRequest, "Wrong access token")
		return
	}
	u, err := s.opt.Users.Setup(body.Name, body.Password)
	if err != nil {
		writeUserError(w, err)
		return
	}
	s.journal(audit.Entry{UserID: u.ID, User: u.Name, IP: s.ip(r), Act: "Became the first administrator"})
	s.signIn(w, r, body.Name, body.Password, "")
}

// POST /api/v1/login {name, password, code?} -> 204, or 200 {"code": true} when the second factor is asked for.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name, Password, Code string }
	if !decode(w, r, &body) {
		return
	}
	if s.opt.Users == nil {
		writeError(w, http.StatusForbidden, "The desktop app has no accounts; open its own window")
		return
	}
	s.signIn(w, r, body.Name, body.Password, body.Code)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, name, password, code string) {
	token, u, err := s.opt.Users.Login(name, password, code, s.ip(r), r.UserAgent())
	if err == nil {
		s.journal(audit.Entry{UserID: u.ID, User: u.Name, IP: s.ip(r), Act: "Signed in"})
		s.setCookie(w, r, token)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if errors.Is(err, users.ErrNeedCode) {
		writeJSON(w, http.StatusOK, map[string]bool{"code": true})
		return
	}
	// While it is told to wait, a guesser must not fill the journal.
	if errors.Is(err, users.ErrLogin) || errors.Is(err, users.ErrCode) {
		e := audit.Entry{User: s.opt.Users.Known(name), IP: s.ip(r), Act: "Sign-in failed", Failed: true, Detail: "Wrong password"}
		if errors.Is(err, users.ErrCode) {
			e.Detail = "Wrong code"
		} else if e.User == "" {
			e.Detail = "No such user"
		}
		s.journal(e)
		writeError(w, http.StatusUnauthorized, driver.Describe(err))
		return
	}
	writeUserError(w, err)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil && s.opt.Users != nil {
		if v, ok := s.visitor(r); ok {
			s.journal(audit.Entry{UserID: v.ID, User: v.Name, IP: s.ip(r), Act: "Signed out"})
		}
		s.opt.Users.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
		MaxAge:   90 * 24 * 3600, // the server decides when it is over
	})
}

// POST /api/v1/me/totp/begin {password} -> the secret, as text and as a QR code (rows of 0 and 1).
func (s *Server) handleTOTPBegin(w http.ResponseWriter, r *http.Request) {
	var body struct{ Password string }
	if !readJSON(w, r, &body) {
		return
	}
	id := who(r).ID
	if err := s.opt.Users.Check(id, body.Password); err != nil {
		writeUserError(w, err)
		return
	}
	secret, uri, err := s.opt.Users.BeginTOTP(id)
	if err != nil {
		writeUserError(w, err)
		return
	}
	code, err := qr.Encode(uri, qr.M)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows := make([]string, code.Size)
	for y := range rows {
		b := make([]byte, code.Size)
		for x := range b {
			b[x] = '0'
			if code.Black(x, y) {
				b[x] = '1'
			}
		}
		rows[y] = string(b)
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret, "uri": uri, "qr": rows})
}

func atoi(s string, def, low, high int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		n = def
	}
	return max(low, min(n, high))
}
