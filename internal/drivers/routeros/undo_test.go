package routeros

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/api"
	"nettoolbox/internal/drivers/routeros/rostest"
)

const filter = "/ip/firewall/filter"

func hurry(t *testing.T) {
	t.Helper()
	a, l, p, m, w := undoAfter, undoSettle, undoPatience, undoMargin, undoPause
	undoAfter, undoSettle, undoPatience, undoMargin, undoPause = 3*time.Second, 200*time.Millisecond, 700*time.Millisecond, 200*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { undoAfter, undoSettle, undoPatience, undoMargin, undoPause = a, l, p, m, w })
}

func undoRouter(t *testing.T, srv *rostest.Server) *session {
	t.Helper()
	srv.User, srv.Password, srv.RebootFor = "admin", "pw", 200*time.Millisecond
	return open(t, start(t, srv), "pw")
}

// They wait most of the time, so they run together.
func TestUndo(t *testing.T) {
	hurry(t)
	for name, f := range map[string]func(*testing.T){"kept": undoKept, "cut off": undoCutOff, "late": undoLate, "extend": undoExtend,
		"two entries": undoTwoEntries, "too early": undoTooEarly, "refused": undoRefused} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f(t)
		})
	}
}

func arm(t *testing.T, s *session) driver.Undo {
	t.Helper()
	u, err := s.ArmUndo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func write(t *testing.T, s *session, body map[string]any) {
	t.Helper()
	if _, err := s.ConfigWrite(t.Context(), "POST", filter, body); err != nil {
		t.Fatal(err)
	}
}

func has(srv *rostest.Server, comment string) bool {
	return slices.ContainsFunc(srv.Entries("ip/firewall/filter"), func(e map[string]string) bool { return e["comment"] == comment })
}

func undoFiles(srv *rostest.Server) (n int) {
	for _, f := range srv.Files() {
		if strings.HasPrefix(f, undoPrefix) {
			n++
		}
	}
	return n
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func clean(t *testing.T, srv *rostest.Server) {
	t.Helper()
	if l, n := srv.Scheduled(), undoFiles(srv); len(l) > 0 || n > 0 {
		t.Errorf("left on the router: %v, %d files", l, n)
	}
}

func undoKept(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{V6: v6}
		s := undoRouter(t, srv)
		u := arm(t, s)
		if len(srv.Scheduled()) != 1 || undoFiles(srv) != 1 {
			t.Fatal(srv.Scheduled(), srv.Files())
		}
		write(t, s, map[string]any{"chain": "input", "action": "accept", "comment": "fine"})
		ctx, cancel := context.WithCancel(t.Context())
		cancel() // the page was closed meanwhile: that must not cost the change
		if err := u.Keep(ctx); err != nil {
			t.Fatal(err)
		}
		clean(t, srv)
		time.Sleep(undoAfter + 300*time.Millisecond)
		if !has(srv, "fine") {
			t.Error("a confirmed change was taken back")
		}
	}
}

func undoCutOff(t *testing.T) {
	srv := &rostest.Server{}
	s := undoRouter(t, srv)
	u := arm(t, s)
	write(t, s, map[string]any{"chain": "input", "action": "drop", "comment": "all"})
	// The open connection goes on, as an established one does, and must not be taken for proof.
	if _, err := s.run(t.Context(), "/system/identity/print"); err != nil {
		t.Fatal(err)
	}
	err := u.Keep(t.Context())
	var ue *driver.UndoneError
	if !errors.As(err, &ue) || ue.Reason == nil || ue.In <= 0 || ue.In > undoAfter || !driver.Undone(err) {
		t.Fatalf("%v %+v", err, ue)
	}
	if !has(srv, "all") {
		t.Fatal("too early")
	}
	until(t, "the rule is gone", func() bool { return !has(srv, "all") })
	until(t, "the backup is removed", func() bool { return undoFiles(srv) == 0 })
	clean(t, srv)
	if _, err := s.Facts(t.Context()); err != nil {
		t.Error(err)
	}
}

// The first firewall rule of a real router took a tenth of a second to work: a connection made before that
// proves nothing.
func undoLate(t *testing.T) {
	srv := &rostest.Server{}
	s := undoRouter(t, srv)
	u := arm(t, s)
	time.AfterFunc(undoSettle/2, func() {
		s.run(context.Background(), "/ip/firewall/filter/add", "=chain=input", "=action=drop", "=comment=late")
	})
	if err := u.Keep(t.Context()); !driver.Undone(err) {
		t.Fatal(err)
	}
	until(t, "the rule is gone", func() bool { return undoFiles(srv) == 0 && !has(srv, "late") })
	clean(t, srv)
}

func undoExtend(t *testing.T) {
	srv := &rostest.Server{}
	s := undoRouter(t, srv)
	u := arm(t, s)
	first := srv.Scheduled()[0]
	if err := u.Extend(t.Context()); err != nil || srv.Scheduled()[0] != first {
		t.Fatal(err, "there was time enough")
	}
	write(t, s, map[string]any{"chain": "input", "action": "accept", "comment": "one"})
	for range 3 { // longer than the return takes
		time.Sleep(undoAfter - undoPatience - undoMargin)
		if err := u.Extend(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if l := srv.Scheduled(); len(l) != 1 || l[0] == first || !has(srv, "one") {
		t.Fatal(l)
	}
	if err := u.Keep(t.Context()); err != nil {
		t.Fatal(err)
	}
	clean(t, srv)
}

// Extend was cut short between the new entry and the old one: both have to go.
func undoTwoEntries(t *testing.T) {
	srv := &rostest.Server{}
	s := undoRouter(t, srv)
	u := arm(t, s).(*undo)
	due := u.due
	if err := u.schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(srv.Scheduled()) != 2 || !u.due.Equal(due) {
		t.Fatal(srv.Scheduled(), "the first return counts")
	}
	if err := u.Keep(t.Context()); err != nil {
		t.Fatal(err)
	}
	clean(t, srv)
}

func undoTooEarly(t *testing.T) {
	srv := &rostest.Server{}
	s := undoRouter(t, srv)
	u := arm(t, s)
	write(t, s, map[string]any{"chain": "input", "action": "accept", "comment": "lost"})
	srv.Fire() // the clock jumped
	time.Sleep(300 * time.Millisecond)
	err := u.Keep(t.Context())
	if !driver.Undone(err) || !strings.Contains(err.Error(), "has gone back") || has(srv, "lost") {
		t.Error(err)
	}
	clean(t, srv)
}

func undoRefused(t *testing.T) {
	srv := &rostest.Server{Policy: "read,write,test"}
	s := undoRouter(t, srv)
	if _, err := driver.Arm(t.Context(), s, []string{filter}); err == nil || !strings.Contains(err.Error(), "policy, reboot, sensitive") {
		t.Error(err)
	}
	clean(t, srv)

	srv = &rostest.Server{}
	srv.Handle("/system/backup/save", func(map[string]string) ([]map[string]string, *api.Error) {
		return nil, &api.Error{Message: "not enough permissions (9)"}
	})
	s = undoRouter(t, srv)
	var ae *driver.ArmError
	if _, err := driver.Arm(t.Context(), s, []string{filter}); !errors.As(err, &ae) || !strings.Contains(err.Error(), "Not enough permissions") {
		t.Error(err)
	}
	clean(t, srv)
}

func TestCanCutOff(t *testing.T) {
	s := &session{}
	for p, want := range map[string]bool{
		"/ip/firewall/filter/*3": true, "/ip/address": true, "/interface/bridge/port": true, "/ip/service/*2": true, "/ip/route": true,
		"/system/clock": false, "/system/identity": false, "/user/*1": false, "/ip/dns": false, "/ip/dns/static/*1": false,
		"/snmp/community": false, "/ip/dhcp-client/*1": true, "/ipv6/firewall/filter": true,
	} {
		if s.CanCutOff([]string{p}) != want {
			t.Error(p, !want)
		}
	}
	if !s.CanCutOff(nil) || !s.CanCutOff([]string{"/system/clock", filter}) {
		t.Error("anything may be changed")
	}
	if u, err := driver.Arm(t.Context(), s, []string{"/system/identity"}); u != nil || err != nil {
		t.Error(u, err)
	}
}
