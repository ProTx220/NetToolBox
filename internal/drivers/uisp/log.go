package uisp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

const (
	logPage = 200
	logMost = 5000
)

var errOddLog = errors.New("this version of UISP keeps its log in a way NetToolBox cannot read")

type logItem struct {
	ID      text          `json:"id"`
	Level   text          `json:"level"` // info | warning | error
	Message text          `json:"message"`
	At      text          `json:"timestamp"`
	Tags    list[text]    `json:"tags"`
	Device  object[named] `json:"device"`
	Site    object[named] `json:"site"`
}

// The tags UISP can look for.
var logGroups = []string{"device", "device-backup", "device-interface", "device-state", "device-upgrade", "email-dispatch", "login",
	"nms-backup", "nms-error", "nms-update", "site"}

func (s *controller) LogGroups() []string { return logGroups }
func (m *managed) LogGroups() []string    { return logGroups }

func (s *controller) Log(ctx context.Context, q driver.LogQuery) ([]model.LogEntry, error) {
	return s.log(ctx, q, "")
}

func (m *managed) Log(ctx context.Context, q driver.LogQuery) ([]model.LogEntry, error) {
	l, err := m.ctl.log(ctx, q, m.id)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", driver.ErrNoController, err)
	}
	return l, nil
}

func (s *controller) log(ctx context.Context, q driver.LogQuery, device string) ([]model.LogEntry, error) {
	type line struct {
		at time.Time
		e  model.LogEntry
	}
	var lines []line
	seen := map[string]bool{}
	most := min(q.Limit, logMost)
	for page := 1; len(lines) < most; page++ {
		v := url.Values{"count": {strconv.Itoa(logPage)}, "page": {strconv.Itoa(page)}}
		if device != "" {
			v.Set("deviceId", device)
		}
		if q.Group != "" {
			v.Set("tag", q.Group)
		}
		if q.Search != "" {
			v.Set("query", q.Search)
		}
		var a struct {
			Items *list[logItem] `json:"items"`
		}
		if err := s.c.get(ctx, "/logs?"+v.Encode(), &a); err != nil {
			return nil, err
		}
		if a.Items == nil || *a.Items == nil {
			return nil, errOddLog
		}
		fresh := 0
		for _, i := range *a.Items {
			at, err := time.Parse(time.RFC3339, string(i.At))
			key := string(i.ID + i.At + i.Message) // new entries push old ones on to the next page
			if i.Message == "" || err != nil || seen[key] {
				continue
			}
			seen[key] = true
			fresh++
			e := model.LogEntry{ID: string(i.ID), Time: at.Local().Format("2006-01-02 15:04:05"), Text: string(i.Message), Level: "info",
				Sender: first(i.Device.V.Name, i.Site.V.Name), Group: q.Group}
			if e.Group == "" && len(i.Tags) > 0 {
				e.Group = string(i.Tags[0])
			}
			if l := strings.ToLower(string(i.Level)); l == "warning" || l == "error" {
				e.Level = l
			}
			lines = append(lines, line{at, e})
		}
		if len(lines) == 0 && len(*a.Items) > 0 {
			return nil, errOddLog
		}
		if fresh == 0 || len(*a.Items) < logPage {
			break
		}
	}
	slices.SortStableFunc(lines, func(a, b line) int { return b.at.Compare(a.at) })
	out := []model.LogEntry{}
	for _, l := range lines[:min(len(lines), most)] {
		out = append(out, l.e)
	}
	return out, nil
}
