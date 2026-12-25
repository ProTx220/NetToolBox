package instance

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestOneInstancePerFolder(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Show-Token") == "tok" {
			shown++
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()
	if err := first.Publish(Info{Mode: "desktop", ShowURL: srv.URL, ShowToken: "tok"}); err != nil {
		t.Fatal(err)
	}

	_, err = Acquire(dir)
	var used *InUse
	if !errors.As(err, &used) || used.Info.PID != os.Getpid() {
		t.Fatalf("second start: %v", err)
	}
	if err := used.Info.Show(); err != nil || shown != 1 {
		t.Fatalf("show: %v, %d times", err, shown)
	}
	used.Info.ShowToken = "other"
	if used.Info.Show() == nil {
		t.Fatal("a wrong token must be refused")
	}

	if other, err := Acquire(t.TempDir()); err != nil {
		t.Fatalf("another folder: %v", err)
	} else {
		other.Release()
	}
	first.Release()
	again, err := Acquire(dir)
	if err != nil {
		t.Fatalf("after the first one ended: %v", err)
	}
	again.Release()
}
