package routeros

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
)

// TestRealSettings reads every settings page of a real router and changes nothing:
//
//	NTB_ROUTEROS=192.168.88.1 NTB_ROUTEROS_USER=admin NTB_ROUTEROS_PASSWORD=... go test -run TestRealSettings ./internal/drivers/routeros
//
// check-routeros.ps1 does that and asks for the password.
func TestRealSettings(t *testing.T) {
	host := os.Getenv("NTB_ROUTEROS")
	if host == "" {
		t.Skip("NTB_ROUTEROS is not set")
	}
	user := os.Getenv("NTB_ROUTEROS_USER")
	if user == "" {
		user = "admin"
	}
	ds, err := Driver{}.Open(driver.Target{Host: host, Config: map[string]any{"username": user},
		Secrets: map[string]string{"password": os.Getenv("NTB_ROUTEROS_PASSWORD")}})
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()
	s := ds.(*session)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	tree, err := s.ConfigTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range tree.Search {
		began := time.Now()
		p, err := s.ConfigPage(ctx, e.Path)
		if err != nil {
			t.Errorf("%v: %v", e.Path, err)
			continue
		}
		for _, sec := range p.Sections {
			if len(sec.Fields) == 0 {
				t.Errorf("%s has no fields", sec.Path)
			}
			for _, f := range sec.Fields {
				if f.Input == "select" && len(f.Options) < 2 {
					t.Errorf("%s %s: %v", sec.Path, f.Key, f.Options)
				}
			}
			if _, err := s.ConfigRead(ctx, sec.Path, false); err != nil {
				t.Errorf("%s: %v", sec.Path, err)
			}
		}
		t.Logf("%v %v", e.Path, time.Since(began).Round(time.Millisecond))
	}
}

// TestRealUndo makes a real router take a change back, and RESTARTS it: for a test router only. It runs
// with the variables above and NTB_ROUTEROS_UNDO=1 (check-routeros.ps1 -Undo).
//
// What the manual does not say and this shows: that a scheduler entry loads a backup without anybody
// confirming it, and that the entry is gone afterwards. Shown on RouterOS 7.25.3 (CHR), 2026-12-30.
func TestRealUndo(t *testing.T) {
	host := os.Getenv("NTB_ROUTEROS")
	if host == "" || os.Getenv("NTB_ROUTEROS_UNDO") != "1" {
		t.Skip("NTB_ROUTEROS and NTB_ROUTEROS_UNDO=1 are not set")
	}
	user := os.Getenv("NTB_ROUTEROS_USER")
	if user == "" {
		user = "admin"
	}
	ds, err := Driver{}.Open(driver.Target{Host: host, Config: map[string]any{"username": user},
		Secrets: map[string]string{"password": os.Getenv("NTB_ROUTEROS_PASSWORD")}})
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()
	s := ds.(*session)
	after := undoAfter
	defer func() { undoAfter = after }()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	name := func() string {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		id, err := s.one(c, "/system/identity/print")
		if err != nil {
			return ""
		}
		return id["name"]
	}
	rename := func(to string) {
		t.Helper()
		if _, err := s.ConfigWrite(ctx, "PUT", "/system/identity", map[string]any{"name": to}); err != nil {
			t.Fatal(err)
		}
	}
	left := func() (n int) {
		items, err := s.run(ctx, "/system/scheduler/print")
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if strings.HasPrefix(it["name"], undoPrefix) {
				n++
			}
		}
		files, err := s.files(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.Contains(f.name, undoPrefix) {
				n++
			}
		}
		return n
	}
	was := name()
	if was == "" {
		t.Fatal("the router does not answer")
	}
	if left() > 0 {
		t.Fatal("something of an earlier undo is on the router")
	}

	u, err := s.ArmUndo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rename("ntb-kept")
	if err := u.Keep(ctx); err != nil {
		t.Fatal(err)
	}
	if name() != "ntb-kept" || left() > 0 {
		t.Errorf("kept: %q, %d things left", name(), left())
	}
	t.Log("a confirmed change stays")

	// Now a real lockout: a rule that drops everything. The first one of a router is the hard case, for it
	// takes a moment to work.
	rename(was)
	undoAfter = time.Minute
	if u, err = s.ArmUndo(ctx); err != nil {
		t.Fatal(err)
	}
	rules, err := s.run(ctx, "/ip/firewall/filter/print")
	if err != nil {
		t.Fatal(err)
	}
	rename("ntb-lost")
	args := []string{"=chain=input", "=action=drop", "=comment=ntb-lost"}
	if len(rules) > 0 {
		args = append(args, "=place-before="+rules[0][".id"])
	}
	began := time.Now()
	s.run(ctx, "/ip/firewall/filter/add", args...) // the answer may be lost already
	if err := u.Keep(ctx); !driver.Undone(err) {
		t.Fatalf("the router is closed now, and the undo has been called off: %v", err)
	} else {
		t.Log(err)
	}
	for name() != was {
		if time.Since(began) > 5*time.Minute {
			t.Fatal("it has not gone back")
		}
		time.Sleep(3 * time.Second)
	}
	t.Logf("back after %v", time.Since(began).Round(time.Second))
	if now, err := s.run(ctx, "/ip/firewall/filter/print"); err != nil || len(now) != len(rules) {
		t.Errorf("%d rules, there were %d: %v", len(now), len(rules), err)
	}
	time.Sleep(time.Until(u.(*undo).due.Add(undoMargin + 10*time.Second))) // the backup is removed in the background
	if n := left(); n > 0 {
		t.Errorf("%d things left on the router", n)
	}
}
