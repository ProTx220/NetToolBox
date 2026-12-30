package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"

	"nettoolbox/internal/audit"
	"nettoolbox/internal/auth"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/users"
)

// Who may do what. Every address of the API behind a session has a rule here; one without a rule is
// closed to everybody, and a test looks for such.

type rule struct {
	role  users.Role // at least
	self  bool       // about the user's own account: open even before a new password is chosen
	gauge bool       // measured values: also for a key that reads nothing else
	whole bool       // concerns all devices: not for users who are limited to some sites
	act   string     // what the journal says about it; "" is not worth a line
}

const (
	viewer   = users.Viewer
	operator = users.Operator
	admin    = users.Admin
)

const dev = "/api/v1/devices/{id}"

var rules = map[string]rule{
	"GET /api/v1/info":    {role: viewer, self: true},
	"GET /api/v1/ws":      {role: viewer},
	"POST /api/v1/quit":   {role: admin},
	"GET /api/v1/drivers": {role: viewer},

	"POST /api/v1/me/password":       {role: viewer, self: true, act: "Changed own password"},
	"POST /api/v1/me/totp/begin":     {role: viewer},
	"POST /api/v1/me/totp/confirm":   {role: viewer, act: "Turned the second factor on"},
	"POST /api/v1/me/totp/off":       {role: viewer, act: "Turned the second factor off"},
	"GET /api/v1/me/sessions":        {role: viewer},
	"POST /api/v1/me/sessions/end":   {role: viewer, act: "Signed out everywhere else"},
	"GET /api/v1/users":              {role: admin},
	"POST /api/v1/users":             {role: admin, act: "Added a user"},
	"PUT /api/v1/users/{user}":       {role: admin, act: "Changed a user"},
	"DELETE /api/v1/users/{user}":    {role: admin, act: "Removed a user"},
	"POST /api/v1/users/{user}/{do}": {role: admin, act: "Changed the sign-in of a user"},
	"GET /api/v1/keys":               {role: admin},
	"POST /api/v1/keys":              {role: admin, act: "Added an API key"},
	"DELETE /api/v1/keys/{key}":      {role: admin, act: "Removed an API key"},
	"GET /api/v1/audit":              {role: admin},

	// For Prometheus
	"GET /metrics": {role: viewer, gauge: true},

	// The list of devices, their addresses and logins
	"GET /api/v1/devices":           {role: viewer},
	"POST /api/v1/devices":          {role: admin, act: "Added a device"},
	"POST /api/v1/devices/test":     {role: admin},
	"POST /api/v1/devices/import":   {role: admin, act: "Imported devices"},
	"POST /api/v1/devices/labels":   {role: admin, act: "Changed sites, tags or fields"},
	"GET /api/v1/fields":            {role: viewer},
	"POST /api/v1/fields":           {role: admin, whole: true, act: "Changed a device field"},
	"PUT /api/v1/fields/order":      {role: admin, whole: true, act: "Changed the order of the device fields"},
	"DELETE /api/v1/fields/{field}": {role: admin, whole: true, act: "Removed a device field"},
	"GET " + dev + "/managed":       {role: viewer},
	"POST " + dev + "/managed":      {role: admin, act: "Added devices of a controller"},
	"GET /api/v1/inbox":             {role: admin},
	"POST /api/v1/inbox/search":     {role: admin},
	"PUT /api/v1/inbox/settings":    {role: admin, act: "Changed the search for devices"},
	"PUT /api/v1/inbox/ignored":     {role: admin, act: "Changed which found devices are ignored"},
	"GET " + dev:                    {role: viewer},
	"PUT " + dev:                    {role: admin, act: "Changed a device"},
	"DELETE " + dev:                 {role: admin, act: "Removed a device"},

	// Looking at a device. Settings, configurations, messages and outputs hold passwords and codes: not here.
	"POST " + dev + "/poll":             {role: viewer},
	"GET " + dev + "/clients":           {role: viewer},
	"GET " + dev + "/neighbors":         {role: viewer},
	"GET " + dev + "/log":               {role: viewer},
	"GET " + dev + "/usage/sources":     {role: viewer},
	"GET " + dev + "/usage":             {role: viewer},
	"GET " + dev + "/usage/limits":      {role: viewer},
	"GET " + dev + "/trends":            {role: viewer},
	"POST " + dev + "/clients/scan":     {role: operator},
	"GET " + dev + "/clients/scan":      {role: operator},
	"POST " + dev + "/clients/wake":     {role: operator, act: "Woke a client"},
	"POST " + dev + "/clients/{do}":     {role: operator, act: "Changed the access of a client"},
	"POST " + dev + "/ports/{do}":       {role: operator, act: "Switched the power of a port"},
	"POST " + dev + "/locate":           {role: operator},
	"GET " + dev + "/messages":          {role: operator},
	"POST " + dev + "/messages/read":    {role: operator},
	"POST " + dev + "/messages/send":    {role: operator, act: "Sent a message"},
	"POST " + dev + "/messages/delete":  {role: operator, act: "Deleted messages"},
	"POST " + dev + "/tools/{tool}":     {role: operator},
	"GET " + dev + "/speedtest":         {role: operator},
	"POST " + dev + "/speedtest":        {role: operator, act: "Ran a speed test"},
	"GET " + dev + "/speedtest/servers": {role: operator},

	// Changing a device
	"POST " + dev + "/reboot":              {role: operator, act: "Restarted a device"},
	"GET " + dev + "/settings/tree":        {role: operator},
	"GET " + dev + "/settings/page":        {role: operator},
	"GET " + dev + "/settings/data":        {role: operator},
	"POST " + dev + "/settings/data":       {role: operator, act: "Changed settings"},
	"POST " + dev + "/settings/download":   {role: operator, act: "Downloaded a file of the device"},
	"POST " + dev + "/settings/upload":     {role: operator, act: "Uploaded a file to the device"},
	"GET " + dev + "/terminal/target":      {role: operator},
	"POST " + dev + "/terminal/forget":     {role: operator, act: "Forgot the SSH key of a device"},
	"GET " + dev + "/terminal":             {role: operator, act: "Opened the terminal"},
	"POST " + dev + "/backup":              {role: operator, act: "Downloaded a backup"},
	"POST " + dev + "/restore/upload":      {role: operator},
	"POST " + dev + "/restore/apply":       {role: operator, act: "Restored a backup"},
	"POST " + dev + "/restore/cancel":      {role: operator},
	"GET " + dev + "/firmware":             {role: operator},
	"GET " + dev + "/firmware/progress":    {role: operator},
	"POST " + dev + "/firmware/upload":     {role: operator, act: "Uploaded firmware"},
	"POST " + dev + "/firmware/upgrade":    {role: operator, act: "Installed firmware"},
	"POST " + dev + "/firmware/{action}":   {role: operator},
	"GET " + dev + "/packages":             {role: operator},
	"POST " + dev + "/packages/action":     {role: operator, act: "Changed packages"},
	"POST " + dev + "/packages/upload":     {role: operator, act: "Uploaded a package"},
	"GET " + dev + "/snapshots":            {role: operator},
	"GET " + dev + "/snapshots/job":        {role: operator},
	"POST " + dev + "/snapshots":           {role: operator, act: "Took a snapshot"},
	"POST " + dev + "/snapshots/read":      {role: operator},
	"POST " + dev + "/snapshots/cancel":    {role: operator},
	"GET " + dev + "/snapshots/diff":       {role: operator},
	"POST " + dev + "/snapshots/import":    {role: operator, act: "Imported a snapshot"},
	"GET " + dev + "/snapshots/{sid}/file": {role: operator, act: "Downloaded a snapshot"},
	"PUT " + dev + "/snapshots/{sid}":      {role: operator},
	"DELETE " + dev + "/snapshots/{sid}":   {role: operator, act: "Deleted a snapshot"},

	"POST " + dev + "/snapshots/restore/plan": {role: operator},
	"POST " + dev + "/snapshots/restore":      {role: operator, act: "Restored a snapshot"},

	"GET " + dev + "/configs":            {role: operator},
	"POST " + dev + "/configs":           {role: operator, act: "Saved a version of the configuration"},
	"GET " + dev + "/configs/diff":       {role: operator},
	"GET " + dev + "/configs/{cid}/file": {role: operator, act: "Downloaded a configuration"},
	"DELETE " + dev + "/configs/{cid}":   {role: operator, act: "Deleted a version of the configuration"},

	"GET " + dev + "/backups":                 {role: operator},
	"GET " + dev + "/backups/{file}/file":     {role: operator, act: "Downloaded a backup"},
	"GET " + dev + "/backups/{file}/password": {role: operator, act: "Looked at the password of a backup"},
	"POST " + dev + "/backups/{file}/upload":  {role: operator},
	"POST " + dev + "/backups/{file}/apply":   {role: operator, act: "Restored a backup"},
	"DELETE " + dev + "/backups/{file}":       {role: operator, act: "Deleted a backup"},

	// The fleet
	"GET /api/v1/backups":                 {role: viewer},
	"PUT /api/v1/backups/plans":           {role: admin, act: "Changed the backup schedule"},
	"DELETE /api/v1/backups/plans/{plan}": {role: admin, act: "Removed an exception of the backup schedule"},
	"PUT /api/v1/backups/settings":        {role: admin, act: "Changed where backups are kept"},
	"POST /api/v1/backups/run":            {role: operator, act: "Started backups"},
	"POST /api/v1/backups/stop":           {role: operator, whole: true, act: "Stopped the backups"},

	"GET /api/v1/jobs":                       {role: operator},
	"POST /api/v1/jobs":                      {role: operator, act: "Started a job"},
	"GET /api/v1/jobs/{job}":                 {role: operator},
	"GET /api/v1/jobs/{job}/output/{device}": {role: operator},
	"POST /api/v1/jobs/{job}/{action}":       {role: operator, act: "Steered a job"},
	"DELETE /api/v1/jobs/{job}":              {role: operator, act: "Deleted a job"},
	"GET /api/v1/commands":                   {role: operator},
	"POST /api/v1/commands":                  {role: operator, whole: true, act: "Saved a command"},
	"DELETE /api/v1/commands/{id}":           {role: operator, whole: true, act: "Deleted a saved command"},

	// Templates say how the settings have to be, passwords among them.
	"GET /api/v1/updates":                             {role: viewer},
	"POST /api/v1/updates/check":                      {role: operator},
	"PUT /api/v1/updates/schedule":                    {role: operator, whole: true, act: "Changed how often new firmware is looked for"},
	"POST /api/v1/windows":                            {role: admin, act: "Added a maintenance window"},
	"PUT /api/v1/windows/{window}":                    {role: admin, act: "Changed a maintenance window"},
	"DELETE /api/v1/windows/{window}":                 {role: admin, act: "Removed a maintenance window"},
	"GET /api/v1/vulnerabilities":                     {role: viewer},
	"POST /api/v1/vulnerabilities/check":              {role: operator},
	"PUT /api/v1/vulnerabilities/schedule":            {role: operator, whole: true, act: "Changed how often vulnerabilities are looked up"},
	"PUT /api/v1/vulnerabilities/{cve}/accepted":      {role: operator, act: "Judged a vulnerability"},
	"GET /api/v1/exposure":                            {role: viewer},
	"POST /api/v1/exposure/check":                     {role: operator},
	"PUT /api/v1/exposure/{service}/accepted":         {role: operator, act: "Judged an open service"},
	"GET /api/v1/templates":                           {role: operator},
	"PUT /api/v1/templates/schedule":                  {role: operator, whole: true, act: "Changed how often devices are compared with templates"},
	"POST /api/v1/templates":                          {role: operator, whole: true, act: "Added a template"},
	"GET /api/v1/templates/{template}":                {role: operator},
	"PUT /api/v1/templates/{template}":                {role: operator, whole: true, act: "Changed a template"},
	"DELETE /api/v1/templates/{template}":             {role: operator, whole: true, act: "Removed a template"},
	"POST /api/v1/templates/{template}/check":         {role: operator},
	"GET /api/v1/templates/{template}/found/{device}": {role: operator},

	// The log of a device may be read by everybody who sees the device, here as there.
	"GET /api/v1/logs":                    {role: viewer},
	"GET /api/v1/logs/state":              {role: viewer},
	"GET /api/v1/logs/receiver":           {role: admin, whole: true},
	"PUT /api/v1/logs/receiver":           {role: admin, whole: true, act: "Changed the receiving of logs"},
	"GET /api/v1/logs/watches":            {role: admin, whole: true},
	"POST /api/v1/logs/watches":           {role: admin, whole: true, act: "Changed an alert on a log text"},
	"POST /api/v1/logs/watches/try":       {role: admin, whole: true},
	"DELETE /api/v1/logs/watches/{watch}": {role: admin, whole: true, act: "Removed an alert on a log text"},

	// A report is about the sites its reader sees.
	"GET /api/v1/reports":                    {role: viewer},
	"GET /api/v1/reports/file":               {role: viewer},
	"GET /api/v1/policy":                     {role: viewer},
	"GET /api/v1/policy/file":                {role: viewer},
	"POST /api/v1/policy/rules":              {role: admin, whole: true, act: "Changed a rule of the policy"},
	"DELETE /api/v1/policy/rules/{rule}":     {role: admin, whole: true, act: "Removed a rule of the policy"},
	"PUT /api/v1/policy/rules/{rule}/except": {role: admin, whole: true, act: "Judged an exception from the policy"},
	"GET /api/v1/reports/plans":              {role: admin, whole: true},
	"POST /api/v1/reports/plans":             {role: admin, whole: true, act: "Changed the sending of a report"},
	"DELETE /api/v1/reports/plans/{plan}":    {role: admin, whole: true, act: "Removed the sending of a report"},
	"POST /api/v1/reports/plans/{plan}/send": {role: admin, whole: true, act: "Sent a report"},

	"GET /api/v1/topology":                 {role: viewer},
	"POST /api/v1/topology/poll":           {role: viewer},
	"POST /api/v1/topology/links":          {role: operator, act: "Drew a link on the map"},
	"DELETE /api/v1/topology/links/{link}": {role: operator, act: "Removed a drawn link from the map"},
	"PUT /api/v1/topology/hidden":          {role: operator, whole: true, act: "Changed what the map shows"},
	"PUT /api/v1/topology/layout":          {role: operator},

	// Where things stand on the land, and the map of it
	"GET /api/v1/places":            {role: viewer},
	"PUT /api/v1/places":            {role: admin, act: "Changed where something stands"},
	"PUT /api/v1/places/base":       {role: admin, whole: true, act: "Changed where the map comes from"},
	"GET /api/v1/tiles/{z}/{x}/{y}": {role: viewer},

	"GET /api/v1/alerts":                  {role: viewer},
	"GET /api/v1/alerts/rules":            {role: viewer},
	"PUT /api/v1/alerts/rules":            {role: admin, act: "Changed the alert rules"},
	"GET /api/v1/alerts/channels":         {role: admin},
	"POST /api/v1/alerts/channels":        {role: admin, act: "Changed an alert channel"},
	"POST /api/v1/alerts/channels/test":   {role: admin},
	"DELETE /api/v1/alerts/channels/{id}": {role: admin, act: "Removed an alert channel"},
	"POST /api/v1/alerts/mutes":           {role: operator, act: "Muted alerts"},
	"DELETE /api/v1/alerts/mutes/{id}":    {role: operator, act: "Ended a mute"},
}

// routes remembers what was registered, for the test.
type routes struct {
	*http.ServeMux
	patterns []string
}

func (m *routes) Handle(pattern string, h http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, h)
}

// visitor is who a request comes from.
type visitor struct {
	users.User
	session string
	done    <-chan struct{} // closed when what they may do has changed; nil for the desktop
	note    *string         // the detail for the journal
	key     bool            // a program with an API key: it has no account of its own
}

type visitorKey struct{}

func who(r *http.Request) visitor {
	v, _ := r.Context().Value(visitorKey{}).(visitor)
	return v
}

// note adds to what the journal says about this request. Never a value or a password.
func note(r *http.Request, detail string) {
	if v := who(r); v.note != nil {
		*v.note = detail
	}
}

func (s *Server) visitor(r *http.Request) (visitor, bool) {
	// A key counts for itself, whatever cookie is there too. Another token is the business of a proxy in front.
	if key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && strings.HasPrefix(key, users.KeyPrefix) {
		if s.opt.Users == nil {
			return visitor{}, false
		}
		u, done, ok := s.opt.Users.ByKey(key, s.ip(r))
		return visitor{User: u, done: done, key: true}, ok
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return visitor{}, false
	}
	if s.opt.Users == nil { // the desktop: a token per run, and one user
		return visitor{User: users.User{ID: "local", Name: "Local user", Role: admin}}, auth.Equal(c.Value, s.opt.Token)
	}
	id, u, done, ok := s.opt.Users.Session(c.Value)
	return visitor{User: u, session: id, done: done}, ok
}

func (s *Server) authed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer drain(r)
		v, ok := s.visitor(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "Sign in required")
			return
		}
		ru, ok := rules[r.Pattern]
		if !ok {
			log.Printf("no access rule for %s", r.Pattern)
			writeError(w, http.StatusForbidden, "Not allowed")
			return
		}
		entry := audit.Entry{UserID: v.ID, User: v.Name, IP: s.ip(r), Act: ru.act}
		id := ""
		if strings.Contains(r.Pattern, dev) {
			id = r.PathValue("id")
			if d, err := s.opt.Store.Get(id); err == nil {
				entry.DeviceID, entry.Device = d.ID, d.Name
			}
		}
		refuse := func(status int, msg string) {
			if ru.act != "" {
				entry.Failed, entry.Detail = true, "Not allowed"
				s.journal(entry)
			}
			writeError(w, status, msg)
		}
		switch {
		case v.Renew && !ru.self:
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "Choose a new password first", "renew": true})
			return
		case v.key && strings.Contains(r.Pattern, "/api/v1/me/"):
			refuse(http.StatusForbidden, "An API key has no account")
			return
		case ru.gauge && v.Role == users.Metrics:
		case v.Role.Rank() < ru.role.Rank() || v.Role.Rank() < 1:
			refuse(http.StatusForbidden, "Your role does not allow this")
			return
		case ru.whole && v.Limited:
			refuse(http.StatusForbidden, "This concerns all devices, and you see only some of them")
			return
		case id != "" && v.Limited && !s.sees(v, id, nil): // as if there were none
			refuse(http.StatusNotFound, "No such device")
			return
		case v.Limited && strings.Contains(r.Pattern, "/jobs/{job}") && !s.seesJob(v, r.PathValue("job")):
			refuse(http.StatusNotFound, "No such job")
			return
		}
		detail := ""
		v.note = &detail
		r = r.WithContext(context.WithValue(r.Context(), visitorKey{}, v))
		if ru.act == "" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Upgrade") != "" { // lasts: written down as it begins
			s.journal(entry)
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			entry.Detail, entry.Failed = detail, sw.status >= 400
			s.journal(entry)
		}()
		next.ServeHTTP(sw, r)
	})
}

// drain reads what an answer left unread of a small body. A connection closed with something unread is
// reset, and the answer may be lost with it; a proxy in front that closes after each request would
// show an error of its own instead of a refusal.
func drain(r *http.Request) {
	if r.Body != nil && r.Header.Get("Expect") == "" {
		io.CopyN(io.Discard, r.Body, 64<<10)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) journal(e audit.Entry) {
	if s.opt.Audit == nil {
		return
	}
	if err := s.opt.Audit.Add(e); err != nil {
		log.Printf("journal: %v", err)
	}
}

// sees: the device is one the user may know of. A device that is gone is judged by the site it had, when
// that is known.
func (s *Server) sees(v visitor, id string, site *string) bool {
	if !v.Limited {
		return true
	}
	if d, err := s.opt.Store.Get(id); err == nil {
		return v.Sees(d.Site)
	}
	return site != nil && v.Sees(*site)
}

// seesJob: all of its devices, or a job would tell of others and steer them.
func (s *Server) seesJob(v visitor, id string) bool {
	if s.opt.Bulk == nil {
		return false
	}
	j, err := s.opt.Bulk.Get(id)
	if err != nil {
		return false
	}
	for i := range j.Items {
		if !s.sees(v, j.Items[i].ID, &j.Items[i].Site) {
			return false
		}
	}
	return true
}

func (s *Server) ip(r *http.Request) string {
	if s.opt.TrustProxy {
		// The last one is what the proxy in front saw; those before it anyone can write.
		if l := r.Header.Values("X-Forwarded-For"); len(l) > 0 {
			f := strings.Split(l[len(l)-1], ",")
			if ip := net.ParseIP(strings.TrimSpace(f[len(f)-1])); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) registerAccess(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	if s.opt.Audit != nil {
		h("GET /api/v1/audit", s.handleAudit)
	}
	us := s.opt.Users
	if us == nil {
		return
	}
	h("POST /api/v1/me/password", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Old, New string }
		if readJSON(w, r, &body) {
			v := who(r)
			userDone(w, us.ChangePassword(v.ID, body.Old, body.New, v.session))
		}
	})
	h("POST /api/v1/me/totp/begin", s.handleTOTPBegin)
	h("POST /api/v1/me/totp/confirm", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Code string }
		if !readJSON(w, r, &body) {
			return
		}
		codes, err := us.ConfirmTOTP(who(r).ID, body.Code)
		if err != nil {
			writeUserError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"recovery": codes})
	})
	h("POST /api/v1/me/totp/off", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Password string }
		if !readJSON(w, r, &body) {
			return
		}
		err := us.Check(who(r).ID, body.Password)
		if err == nil {
			err = us.EndTOTP(who(r).ID)
		}
		userDone(w, err)
	})
	h("GET /api/v1/me/sessions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, us.Sessions(who(r).ID, who(r).session))
	})
	h("POST /api/v1/me/sessions/end", func(w http.ResponseWriter, r *http.Request) {
		userDone(w, us.EndOthers(who(r).ID, who(r).session))
	})

	if s.opt.Store != nil && s.opt.Monitor != nil {
		h("GET /metrics", s.handleMetrics)
	}
	h("GET /api/v1/keys", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, us.Keys()) })
	h("POST /api/v1/keys", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			users.Key
			Days int `json:"days"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		secret, k, err := us.AddKey(body.Key, body.Days, who(r).Name)
		if err != nil {
			writeUserError(w, err)
			return
		}
		note(r, keyRights(k))
		writeJSON(w, http.StatusCreated, map[string]any{"key": k, "secret": secret})
	})
	h("DELETE /api/v1/keys/{key}", func(w http.ResponseWriter, r *http.Request) {
		k, err := us.RemoveKey(r.PathValue("key"))
		note(r, k.Name)
		userDone(w, err)
	})

	h("GET /api/v1/users", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, us.List()) })
	h("POST /api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			users.User
			Password string `json:"password"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		u, err := us.Create(body.User, body.Password)
		if err != nil {
			writeUserError(w, err)
			return
		}
		note(r, rights(u))
		writeJSON(w, http.StatusCreated, u)
	})
	h("PUT /api/v1/users/{user}", func(w http.ResponseWriter, r *http.Request) {
		var body users.User
		if !readJSON(w, r, &body) {
			return
		}
		u, err := us.Update(r.PathValue("user"), body)
		if err != nil {
			writeUserError(w, err)
			return
		}
		note(r, rights(u))
		writeJSON(w, http.StatusOK, u)
	})
	h("DELETE /api/v1/users/{user}", func(w http.ResponseWriter, r *http.Request) {
		note(r, s.userName(r.PathValue("user")))
		userDone(w, us.Remove(r.PathValue("user")))
	})
	h("POST /api/v1/users/{user}/{do}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("user")
		switch r.PathValue("do") {
		case "password":
			var body struct{ Password string }
			if readJSON(w, r, &body) {
				note(r, s.userName(id)+": new password")
				userDone(w, us.Reset(id, body.Password))
			}
		case "totp":
			note(r, s.userName(id)+": second factor turned off")
			userDone(w, us.EndTOTP(id))
		default:
			writeError(w, http.StatusNotFound, "No such API endpoint")
		}
	})
}

func (s *Server) userName(id string) string {
	for _, u := range s.opt.Users.List() {
		if u.ID == id {
			return u.Name
		}
	}
	return ""
}

func rights(u users.User) string {
	t := u.Name + ": " + string(u.Role)
	if u.Limited {
		t += ", only " + strings.Join(u.Sites, ", ")
	}
	if u.Off {
		t += ", switched off"
	}
	return t
}

func keyRights(k users.Key) string {
	t := rights(users.User{Name: k.Name, Role: k.Role, Limited: k.Limited, Sites: k.Sites})
	if !k.Expires.IsZero() {
		t += ", until " + k.Expires.Format("2006-01-02")
	}
	return t
}

func userDone(w http.ResponseWriter, err error) {
	if err != nil {
		writeUserError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeUserError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	var wait *users.Wait
	switch {
	case errors.Is(err, users.ErrNotFound), errors.Is(err, users.ErrNoKey):
		status = http.StatusNotFound
	case errors.As(err, &wait):
		status = http.StatusTooManyRequests
	}
	writeError(w, status, driver.Describe(err))
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := audit.Filter{Text: q.Get("q"), User: q.Get("user"), Offset: atoi(q.Get("offset"), 0, 0, 1_000_000), Limit: atoi(q.Get("limit"), 100, 1, 5000)}
	list, more, err := s.opt.Audit.List(f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, driver.Describe(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": list, "more": more})
}

// personJSON is what the UI knows of who is signed in.
type personJSON struct {
	users.User
	Local bool `json:"local"` // the desktop: no account, nothing to sign out of
}

func (s *Server) person(r *http.Request) personJSON {
	return personJSON{User: who(r).User, Local: s.opt.Users == nil}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "Bad request")
		return false
	}
	return true
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}
