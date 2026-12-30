package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/reports"
)

// stamp is a time so many minutes from now.
func stamp(min int) string {
	return time.Now().Add(time.Duration(min) * time.Minute).UTC().Format(time.RFC3339)
}

// The history of a device: for those who see its site, also while it does not answer.
func TestTrends(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	anna := s.client().login("Anna", pw)
	mine, _ := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "a.lan", Name: "A", Site: "Lviv"})
	other, _ := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "b.lan", Name: "B", Site: "Office"})
	away := fmt.Sprintf(`{"outages":[{"device":%q,"start":%q,"end":%q},{"device":%q,"start":%q}],"changes":[{"device":%q,"time":%q,"from":"7.1","to":"7.2"}]}`,
		mine.ID, stamp(-40), stamp(-30), other.ID, stamp(-40), mine.ID, stamp(-20))
	if err := os.WriteFile(filepath.Join(s.dir, "reports", "events.json"), []byte(away), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if s.s.opt.Reports, err = reports.New(s.dir, s.s.opt.Reports.Deps); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.s.opt.Trends.Run(ctx) }()
	defer func() { stop(); <-done }()

	now := time.Now()
	ask := func(id string, from, to time.Time) string {
		return fmt.Sprintf("/api/v1/devices/%s/trends?from=%d&to=%d", id, from.UnixMilli(), to.UnixMilli())
	}
	hour := ask(mine.ID, now.Add(-time.Hour), now.Add(time.Hour))
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if sn := s.s.opt.Monitor.Poll(t.Context(), mine.ID); sn.State != model.StateOnline {
			t.Fatal(sn)
		}
		if strings.Contains(anna.call("GET", hour, "", 200), `"up":{"avg":[`) {
			break
		}
		if time.Now().After(end) {
			t.Fatal(anna.call("GET", hour, "", 200))
		}
	}
	if b := anna.call("GET", hour, "", 200); strings.Count(b, `"start":`) != 1 || !strings.Contains(b, `"from":"7.1","to":"7.2"`) || !strings.Contains(b, `"ports":[]`) {
		t.Error(b)
	}
	anna.call("GET", "/api/v1/devices/"+mine.ID+"/trends", "", 400)
	anna.call("GET", ask(mine.ID, now, now.Add(-time.Hour)), "", 400)
	anna.call("GET", ask(mine.ID, now.AddDate(-2, 0, 0), now), "", 400)
	anna.call("GET", ask("nothere", now.Add(-time.Hour), now), "", 404)

	anna.call("POST", "/api/v1/users", `{"name":"Olha","role":"viewer","limited":true,"sites":["Lviv"],"password":"`+pw+`"}`, 201)
	olha := s.client().login("Olha", pw)
	olha.call("POST", "/api/v1/me/password", `{"old":"`+pw+`","new":"`+pw+`-2"}`, 204)
	olha.call("GET", hour, "", 200)
	olha.call("GET", ask(other.ID, now.Add(-time.Hour), now), "", 404)

	// What was measured since the last write is not lost at a stop.
	stop()
	<-done
	if l, _ := filepath.Glob(filepath.Join(s.dir, "trends", mine.ID, "*.trend")); len(l) < 3 {
		t.Error(l)
	}
}
