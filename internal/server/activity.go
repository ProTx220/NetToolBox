package server

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

// Who is on the network, what happened, and SMS.
//
//	GET  /api/v1/devices/{id}/clients
//	POST /api/v1/devices/{id}/clients/scan      start a scan;  GET = how far it is
//	POST /api/v1/devices/{id}/clients/wake      {"mac","name"}
//	GET  /api/v1/devices/{id}/neighbors
//	GET  /api/v1/devices/{id}/log?group=&search=&limit=
//	GET  /api/v1/devices/{id}/messages
//	POST /api/v1/devices/{id}/messages/read     {"modem","id"}
//	POST /api/v1/devices/{id}/messages/send     {"modem","number","text"}
//	POST /api/v1/devices/{id}/messages/delete   {"messages":[{"modem","id"}]}
//	GET  /api/v1/devices/{id}/usage/sources     what data usage is counted for (all, modems, SIM cards)
//	GET  /api/v1/devices/{id}/usage?source=&period=day|week|month|total
//	GET  /api/v1/devices/{id}/usage/limits      data plan limits the device keeps

func (s *Server) registerActivity(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("GET /api/v1/devices/{id}/clients", s.handleClients)
	h("POST /api/v1/devices/{id}/clients/scan", s.handleScanStart)
	h("GET /api/v1/devices/{id}/clients/scan", s.handleScanStatus)
	h("POST /api/v1/devices/{id}/clients/wake", s.handleWake)
	h("GET /api/v1/devices/{id}/neighbors", s.handleNeighbors)
	h("GET /api/v1/devices/{id}/log", s.handleLog)
	h("GET /api/v1/devices/{id}/messages", s.handleMessages)
	h("POST /api/v1/devices/{id}/messages/read", s.handleMessageRead)
	h("POST /api/v1/devices/{id}/messages/send", s.handleMessageSend)
	h("POST /api/v1/devices/{id}/messages/delete", s.handleMessagesDelete)
	h("GET /api/v1/devices/{id}/usage/sources", s.handleUsageSources)
	h("GET /api/v1/devices/{id}/usage", s.handleUsage)
	h("GET /api/v1/devices/{id}/usage/limits", s.handleUsageLimits)
}

func done(w http.ResponseWriter, err error) {
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleClients(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.ClientLister](s, w, r)
	if !ok {
		return
	}
	list, err := c.Clients(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleNeighbors(w http.ResponseWriter, r *http.Request) {
	n, ok := deviceAs[driver.NeighborLister](s, w, r)
	if !ok {
		return
	}
	list, err := n.Neighbors(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleScanStart(w http.ResponseWriter, r *http.Request) {
	if c, ok := deviceAs[driver.ClientScanner](s, w, r); ok {
		done(w, c.ScanStart(r.Context()))
	}
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.ClientScanner](s, w, r)
	if !ok {
		return
	}
	st, err := c.ScanStatus(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleWake(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.Waker](s, w, r)
	if !ok {
		return
	}
	var body struct{ MAC, Name string }
	if readJSON(w, r, &body) {
		done(w, c.Wake(r.Context(), body.MAC, body.Name))
	}
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.LogReader](s, w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil {
		limit = 500
	}
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	entries, err := c.Log(ctx, driver.LogQuery{
		Group: q.Get("group"), Search: strings.TrimSpace(q.Get("search")), Limit: max(1, min(limit, 5000)),
	})
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": c.LogGroups(), "entries": entries})
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.Messenger](s, w, r)
	if !ok {
		return
	}
	box, err := c.Messages(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	s.opt.Monitor.NoteUnread(r.PathValue("id"), box.Unread())
	writeJSON(w, http.StatusOK, box)
}

func (s *Server) handleMessageRead(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.Messenger](s, w, r)
	if !ok {
		return
	}
	var ref model.MessageRef
	if !readJSON(w, r, &ref) {
		return
	}
	if ref.Modem == "" || ref.ID == "" {
		writeError(w, http.StatusBadRequest, "Bad request")
		return
	}
	done(w, c.MessageRead(r.Context(), ref))
}

var phoneRe = regexp.MustCompile(`^\+?[0-9]{3,20}$`)

func (s *Server) handleMessageSend(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.Messenger](s, w, r)
	if !ok {
		return
	}
	var body struct{ Modem, Number, Text string }
	if !readJSON(w, r, &body) {
		return
	}
	number := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(body.Number)
	switch {
	case body.Modem == "":
		writeError(w, http.StatusBadRequest, "Choose a modem")
		return
	case !phoneRe.MatchString(number):
		writeError(w, http.StatusBadRequest, "Enter the number with the country code, like +380501234567")
		return
	case strings.TrimSpace(body.Text) == "":
		writeError(w, http.StatusBadRequest, "The message is empty")
		return
	}
	// An SMS costs money: it must not be sent twice because an answer was slow.
	ctx, cancel := longCall(r, 2*time.Minute)
	defer cancel()
	n, err := c.MessageSend(ctx, body.Modem, number, body.Text)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"parts": n})
}

func (s *Server) handleMessagesDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.Messenger](s, w, r)
	if !ok {
		return
	}
	var body struct {
		Messages []model.MessageRef `json:"messages"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if len(body.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "Choose messages first")
		return
	}
	done(w, c.MessagesDelete(r.Context(), body.Messages))
}

func (s *Server) handleUsageSources(w http.ResponseWriter, r *http.Request) {
	u, ok := deviceAs[driver.UsageReader](s, w, r)
	if !ok {
		return
	}
	list, err := u.UsageSources(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	u, ok := deviceAs[driver.UsageReader](s, w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	p := model.UsagePeriod(q.Get("period"))
	if !p.Valid() {
		writeError(w, http.StatusBadRequest, "Choose day, week, month or total")
		return
	}
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	points, err := u.Usage(ctx, q.Get("source"), p)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, points)
}

func (s *Server) handleUsageLimits(w http.ResponseWriter, r *http.Request) {
	u, ok := deviceAs[driver.UsageReader](s, w, r)
	if !ok {
		return
	}
	list, err := u.UsageLimits(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
