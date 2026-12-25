package unifi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

// UniFi Network keeps its log in one of two places: versions of today have the system log, older ones
// "events". Which it is shows in the answer: the other one is not found.

const (
	logDays = 30
	logPage = 200
	logMost = 2000 // entries looked through for one answer
)

var errNoLog = fmt.Errorf("this version of UniFi Network has no log NetToolBox can read (%w)", config.ErrNotInstalled)

type logLine struct {
	at    time.Time
	raw   []byte // lower case, to look for a MAC address in
	entry model.LogEntry
}

type logParam struct {
	ID       text `json:"id"`
	Name     text `json:"name"`
	Hostname text `json:"hostname"`
}

func (p logParam) text() string {
	for _, t := range []text{p.Name, p.Hostname, p.ID} {
		if t != "" {
			return string(t)
		}
	}
	return ""
}

type systemEntry struct {
	ID       text                        `json:"id"`
	Category text                        `json:"category"`
	Severity text                        `json:"severity"`
	Message  text                        `json:"message_raw"`
	Title    text                        `json:"title_raw"`
	Params   object[map[string]logParam] `json:"parameters"`
	At       num                         `json:"timestamp"` // ms
}

type event struct {
	ID   text `json:"_id"`
	Key  text `json:"key"`
	Msg  text `json:"msg"`
	Part text `json:"subsystem"`
	At   num  `json:"time"` // ms
}

var logGroup = map[text]string{
	"INTERNET_AND_WAN": "internet", "INTERNET": "internet", "UNIFI_DEVICES": "UniFi devices", "CLIENT_DEVICES": "clients",
	"SOFTWARE_UPDATES": "updates", "UNIFI_ETHERNET_PORTS": "ports", "AUDIT": "admins", "UNKNOWN": "other",
	"wlan": "Wi-Fi", "lan": "LAN", "wan": "internet", "www": "admins",
}

func groupOf(t text) string {
	if g := logGroup[t]; g != "" {
		return g
	}
	if t == "" {
		return "other"
	}
	return strings.ToLower(strings.ReplaceAll(string(t), "_", " "))
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func (e systemEntry) line(raw []byte) logLine {
	msg := string(e.Message)
	if msg == "" {
		msg = string(e.Title)
	}
	msg = placeholder.ReplaceAllStringFunc(msg, func(s string) string {
		if t := e.Params.V[s[1:len(s)-1]].text(); t != "" {
			return t
		}
		return s
	})
	level := "info"
	switch e.Severity {
	case "MEDIUM":
		level = "warning"
	case "HIGH", "VERY_HIGH":
		level = "error"
	}
	sender := ""
	for _, k := range []string{"DEVICE", "CLIENT", "ADMIN"} {
		if sender == "" {
			sender = e.Params.V[k].text()
		}
	}
	return newLine(e.At, raw, model.LogEntry{ID: string(e.ID), Group: groupOf(e.Category), Sender: sender, Text: msg, Level: level})
}

func newLine(ms num, raw []byte, e model.LogEntry) logLine {
	at := time.UnixMilli(int64(ms.V))
	e.Time = at.Format("2006-01-02 15:04:05")
	return logLine{at: at, raw: bytes.ToLower(raw), entry: e}
}

// systemLog reads the log of today's versions, newest first.
func (s *controller) systemLog(ctx context.Context, site string, most int) ([]logLine, error) {
	now := time.Now()
	out, seen := []logLine{}, map[string]bool{}
	for page := 0; len(out) < most; page++ {
		status, data, err := s.c.raw(ctx, http.MethodPost, "/v2/api/site/"+url.PathEscape(site)+"/system-log/all", map[string]any{
			"pageNumber": page, "pageSize": min(logPage, most), "timestampFrom": now.AddDate(0, 0, -logDays).UnixMilli(), "timestampTo": now.UnixMilli()})
		if err != nil {
			return nil, err
		}
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			return nil, errNoLog
		}
		if status >= 300 {
			return nil, answerStatus(status)
		}
		var a struct {
			Data  *[]json.RawMessage `json:"data"`
			Pages num                `json:"total_page_count"`
		}
		if json.Unmarshal(data, &a) != nil || a.Data == nil {
			return nil, errNoLog
		}
		fresh := 0
		for _, raw := range *a.Data {
			var e systemEntry
			if json.Unmarshal(raw, &e) != nil || e.At.V <= 0 {
				continue
			}
			l := e.line(raw)
			key := l.entry.ID + l.entry.Time + l.entry.Text // new entries push old ones on to the next page
			if !seen[key] {
				seen[key] = true
				out = append(out, l)
				fresh++
			}
		}
		if fresh == 0 || (a.Pages.OK && page+1 >= int(a.Pages.V)) || (!a.Pages.OK && len(*a.Data) < min(logPage, most)) {
			break
		}
	}
	return out, nil
}

func answerStatus(status int) error {
	if err := answer(status, nil, nil); err != nil {
		return err
	}
	return &apiError{Status: status}
}

var macInText = regexp.MustCompile(`(?i)(\w*)\[([0-9a-f]{2}(?::[0-9a-f]{2}){5})\]`)

func (s *controller) events(ctx context.Context, site string, most int) ([]logLine, error) {
	var l list[json.RawMessage]
	err := s.c.call(ctx, http.MethodPost, siteAPI(site, "stat/event"),
		map[string]any{"_sort": "-time", "within": logDays * 24, "type": nil, "_start": 0, "_limit": min(most, 3000)}, &l)
	var ae *apiError
	if errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Code == "api.err.NotFound") {
		return nil, errNoLog
	}
	if err != nil {
		return nil, err
	}
	f, _ := s.devices(ctx, site)
	out := []logLine{}
	for _, raw := range l {
		var e event
		if json.Unmarshal(raw, &e) != nil || e.At.V <= 0 {
			continue
		}
		sender := ""
		msg := macInText.ReplaceAllStringFunc(string(e.Msg), func(t string) string {
			p := macInText.FindStringSubmatch(t)
			addr := strings.ToLower(p[2])
			if f != nil && f.byMAC[addr] != nil { // "AP[74:ac:...]" -> its name
				if sender == "" {
					sender = f.byMAC[addr].title()
				}
				return f.byMAC[addr].title()
			}
			return addr
		})
		level := "info"
		if k := strings.ToLower(string(e.Key)); strings.Contains(k, "lost_contact") || strings.Contains(k, "overload") || strings.Contains(k, "ips") || strings.Contains(k, "transition") {
			level = "warning"
		}
		out = append(out, newLine(e.At, raw, model.LogEntry{ID: string(e.ID), Group: groupOf(e.Part), Sender: sender, Text: msg, Level: level}))
	}
	return out, nil
}

func (s *controller) siteLog(ctx context.Context, site string, most int) ([]logLine, error) {
	if !s.noLogV2.Load() {
		l, err := s.systemLog(ctx, site, most)
		if !errors.Is(err, errNoLog) {
			return l, err
		}
	}
	l, err := s.events(ctx, site, most)
	if err == nil {
		s.noLogV2.Store(true)
	}
	return l, err
}

// pick puts the lines in order and leaves those that are asked for.
func (s *controller) pick(l []logLine, q driver.LogQuery, about ...string) []model.LogEntry {
	slices.SortStableFunc(l, func(a, b logLine) int { return b.at.Compare(a.at) })
	find := strings.ToLower(strings.TrimSpace(q.Search))
	out := []model.LogEntry{}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.groups == nil {
		s.groups = map[string]bool{}
	}
	for _, x := range l {
		e := x.entry
		s.groups[e.Group] = true
		if len(out) >= q.Limit || (q.Group != "" && q.Group != e.Group) || (len(about) > 0 && !slices.ContainsFunc(about, func(a string) bool { return bytes.Contains(x.raw, []byte(a)) })) ||
			(find != "" && !strings.Contains(strings.ToLower(e.Sender+" "+e.Text), find)) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// look: how many entries to read so that enough are left.
func look(q driver.LogQuery, some bool) int {
	if some || q.Group != "" || q.Search != "" {
		return logMost
	}
	return q.Limit
}

// LogGroups are the categories met so far: UniFi renames them between versions.
func (s *controller) LogGroups() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for g := range s.groups {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

func (s *controller) Log(ctx context.Context, q driver.LogQuery) ([]model.LogEntry, error) {
	sites, err := s.allSites(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := each(ctx, sites, func(ctx context.Context, st site) ([]logLine, error) {
		l, err := s.siteLog(ctx, string(st.Name), look(q, false))
		if len(sites) > 1 {
			for i := range l { // which site it is about
				l[i].entry.Sender = st.title()
				l[i].entry.ID = string(st.Name) + "/" + l[i].entry.ID
			}
		}
		return l, err
	})
	if err != nil {
		return nil, err
	}
	return s.pick(slices.Concat(lists...), q), nil
}

func (m *managed) LogGroups() []string { return m.ctl.LogGroups() }

// Log is what the controller wrote about this device.
func (m *managed) Log(ctx context.Context, q driver.LogQuery) ([]model.LogEntry, error) {
	l, err := m.ctl.siteLog(ctx, m.site, look(q, true))
	if err != nil {
		if !errors.Is(err, errNoLog) {
			err = fmt.Errorf("%w: %w", driver.ErrNoController, err)
		}
		return nil, err
	}
	about := []string{m.mac}
	if d, err := m.device(ctx); err == nil && d.id() != "" { // an entry may name it by either
		about = append(about, strings.ToLower(d.id()))
	}
	return m.ctl.pick(l, q, about...), nil
}
