package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/backups"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
	"nettoolbox/internal/speedtest"
)

// restorable is a device that gives backups and takes them back.
type restorable struct{ sent, sentWith, appliedWith string }

func (*restorable) Info() driver.Info                            { return driver.Info{ID: "restorable", Name: "Restorable"} }
func (d *restorable) Open(driver.Target) (driver.Session, error) { return d, nil }
func (*restorable) Facts(context.Context) (model.Facts, error)   { return model.Facts{}, nil }
func (*restorable) Health(context.Context) (model.Health, error) { return model.Health{}, nil }
func (*restorable) Close()                                       {}
func (*restorable) Backup(_ context.Context, password string) (driver.File, error) {
	return driver.File{Name: "backup.tar.gz", Data: []byte("config sealed with " + password)}, nil
}
func (d *restorable) RestoreUpload(_ context.Context, f driver.File, password string) (driver.RestoreCheck, error) {
	d.sent, d.sentWith = string(f.Data), password
	return driver.RestoreCheck{}, nil
}
func (d *restorable) RestoreApply(_ context.Context, password string) (driver.RestoreResult, error) {
	d.appliedWith = password
	return driver.RestoreResult{}, nil
}
func (*restorable) RestoreCancel(context.Context) error { return nil }

func TestKeptBackup(t *testing.T) {
	dev := &restorable{}
	driver.Register(dev)
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	box, err := secrets.Open(dir, false)
	must(err)
	store, err := inventory.Open(dir, box)
	must(err)
	mon := monitor.New(store)
	speed, err := speedtest.New(dir, mon)
	must(err)
	warn, err := alerts.New(dir, box, store, mon)
	must(err)
	cfgs, snaps := configs.New(dir, box), snapshots.New(dir, box, mon)
	backs, err := backups.New(dir, backups.Deps{Box: box, Store: store, Monitor: mon, Configs: cfgs, Snaps: snaps, Alerts: warn})
	must(err)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { backs.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	srv := httptest.NewServer(New(Options{Mode: ModeDesktop, DataDir: dir, Token: "t", Store: store, Monitor: mon, Snaps: snaps,
		Configs: cfgs, Speed: speed, Alerts: warn, Backups: backs}).Handler())
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, // not on to the page: it is only there after a build of the UI
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(method, path, body string, want int) string {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", srv.URL)
		res, err := client.Do(req)
		must(err)
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		return string(b)
	}

	call("GET", "/api/v1/backups", "", http.StatusUnauthorized)
	call("GET", "/auth?token=t", "", http.StatusSeeOther)
	d, err := store.Create(inventory.Input{Driver: "restorable", Host: "h.lan", Name: "Office"})
	must(err)
	kept := "/api/v1/devices/" + d.ID + "/backups"
	call("PUT", "/api/v1/backups/settings", `{"folder":"","password":"first"}`, http.StatusOK)
	call("POST", "/api/v1/backups/run", `{"ids":["`+d.ID+`"]}`, http.StatusAccepted)
	var files []backups.File
	for range 200 {
		must(json.Unmarshal([]byte(call("GET", kept, "", http.StatusOK)), &files))
		if len(files) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(files) != 1 || !files[0].Encrypted {
		t.Fatalf("%+v", files)
	}
	// The file goes back with the password it was made with, whatever is set now.
	if s := call("PUT", "/api/v1/backups/settings", `{"folder":"","password":"second"}`, http.StatusOK); strings.Contains(s, "second") {
		t.Error("the password is in the answer")
	}
	one := kept + "/" + files[0].ID
	call("POST", one+"/upload", "", http.StatusOK)
	call("POST", one+"/apply", "", http.StatusOK)
	if dev.sent != "config sealed with first" || dev.sentWith != "first" || dev.appliedWith != "first" {
		t.Errorf("%+v", dev)
	}
	if s := call("GET", one+"/file", "", http.StatusOK); s != "config sealed with first" {
		t.Errorf("%q", s)
	}
	if s := call("GET", one+"/password", "", http.StatusOK); !strings.Contains(s, `"first"`) {
		t.Errorf("%q", s)
	}
	call("DELETE", one, "", http.StatusNoContent)
	call("GET", one+"/file", "", http.StatusNotFound)
	call("POST", "/api/v1/backups/run", `{"ids":["nobody"]}`, http.StatusNotFound)
	call("DELETE", "/api/v1/devices/"+d.ID, "", http.StatusNoContent)
}
