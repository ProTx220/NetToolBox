package tiles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/secrets"
)

const png = "\x89PNG\r\n\x1a\n"

// land is a map server that can be told what to answer.
type land struct {
	*httptest.Server
	mu     sync.Mutex
	asked  []*http.Request
	answer func(w http.ResponseWriter, r *http.Request)
}

func newLand(t *testing.T) *land {
	l := &land{}
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.asked = append(l.asked, r)
		f := l.answer
		l.mu.Unlock()
		if f != nil {
			f(w, r)
			return
		}
		fmt.Fprint(w, png, r.URL.Path)
	}))
	t.Cleanup(l.Close)
	return l
}

func (l *land) set(f func(w http.ResponseWriter, r *http.Request)) {
	l.mu.Lock()
	l.answer = f
	l.mu.Unlock()
}

func (l *land) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.asked)
}

func (l *land) last() *http.Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asked[len(l.asked)-1]
}

type rig struct {
	*Service
	t     *testing.T
	dir   string
	box   *secrets.Box
	clock time.Time
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), clock: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)}
	var err error
	if r.box, err = secrets.Open(r.dir, false); err != nil {
		t.Fatal(err)
	}
	r.open()
	return r
}

func (r *rig) open() {
	var err error
	if r.Service, err = New(r.dir, r.box, "9"); err != nil {
		r.t.Fatal(err)
	}
	r.now = func() time.Time { return r.clock }
}

func (r *rig) set(c Settings) {
	r.t.Helper()
	if err := r.Set(c); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) get(z, x, y int, want string) {
	r.t.Helper()
	got, err := r.Get(context.Background(), z, x, y)
	if err != nil || string(got.Body) != png+want || got.Type != "image/png" {
		r.t.Fatalf("%q %v, want %q", got.Body, err, want)
	}
}

func (r *rig) fails(z, x, y int, want error) {
	r.t.Helper()
	if got, err := r.Get(context.Background(), z, x, y); !errors.Is(err, want) {
		r.t.Fatalf("%d/%d/%d: %q %v, want %v", z, x, y, got.Body, err, want)
	}
}

func TestSettings(t *testing.T) {
	r := newRig(t)
	for _, c := range []Settings{{Source: "x"}, {Source: OSM}, {Source: OSM, Contact: "me"}, {Source: OSM, Contact: "a@b.c) Mozilla ("}, {Source: Own}, {Source: Own, URL: "https://m.lan/{z}/{x}.png"},
		{Source: Own, URL: "file:///{z}/{x}/{y}"}, {Source: Own, URL: "https://{z}/{x}/{y}", MaxZoom: 40}} {
		if err := r.Set(c); err == nil {
			t.Errorf("%+v is taken", c)
		}
	}
	r.set(Settings{Source: Own, URL: " https://m.lan/{z}/{x}/{y}.png?key=s3cret ", By: "Us\r\n"})
	if b, _ := os.ReadFile(filepath.Join(r.dir, "tiles.json")); strings.Contains(string(b), "s3cret") {
		t.Error("the key is in the file")
	}
	was := r.Base()
	r.open()
	if c, _ := r.Settings(); c.URL != "https://m.lan/{z}/{x}/{y}.png?key=s3cret" || c.By != "Us" || c.MaxZoom != 19 {
		t.Errorf("%+v", c)
	}
	if b := r.Base(); b != was || b.By != "Us" || b.Key == "" {
		t.Errorf("%+v, was %+v", b, was)
	}
}

func TestOff(t *testing.T) {
	r, l := newRig(t), newLand(t)
	r.osm = l.URL + "/{z}/{x}/{y}.png"
	r.fails(0, 0, 0, ErrNone)
	r.set(Settings{Source: Own, URL: l.URL + "/{z}/{x}/{y}", MaxZoom: 3})
	for _, p := range [][3]int{{4, 0, 0}, {-1, 0, 0}, {1, 2, 0}, {1, 0, 2}, {1, -1, 0}, {1, 0, -1}} {
		r.fails(p[0], p[1], p[2], ErrNone)
	}
	if l.count() != 0 {
		t.Error("asked for what is not there")
	}
}

func TestOpenStreetMap(t *testing.T) {
	r, l := newRig(t), newLand(t)
	r.osm = l.URL + "/{z}/{x}/{y}.png"
	r.set(Settings{Source: OSM, Contact: "noc@example.com"})
	r.get(3, 4, 5, "/3/4/5.png")
	if a := l.last().Header; a.Get("User-Agent") != "NetToolBox/9 (contact: noc@example.com)" || a.Get("Referer") != "" || a.Get("Cache-Control") != "" {
		t.Error(a)
	}
	if b := r.Base(); b.By != "© OpenStreetMap contributors" || b.MaxZoom != 19 {
		t.Errorf("%+v", b)
	}
	if osmURL != "https://tile.openstreetmap.org/{z}/{x}/{y}.png" {
		t.Error("their rules name this address")
	}
}

func TestKept(t *testing.T) {
	r, l := newRig(t), newLand(t)
	r.set(Settings{Source: Own, URL: l.URL + "/{z}/{x}/{y}"})
	r.get(1, 0, 1, "/1/0/1")
	r.open() // also after a restart
	r.clock = r.clock.Add(keepFor - time.Minute)
	r.get(1, 0, 1, "/1/0/1")
	if l.count() != 1 {
		t.Fatalf("asked %d times", l.count())
	}
	// The server says how long, and that nothing has changed.
	l.set(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Etag", `"v1"`)
		if q.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(304)
			return
		}
		fmt.Fprint(w, png, "new")
	})
	r.clock = r.clock.Add(2 * time.Minute)
	r.get(1, 0, 1, "new")
	r.clock = r.clock.Add(59 * time.Minute)
	r.get(1, 0, 1, "new")
	if l.count() != 2 {
		t.Fatalf("asked %d times", l.count())
	}
	r.clock = r.clock.Add(2 * time.Minute)
	r.get(1, 0, 1, "new")
	r.get(1, 0, 1, "new")
	if l.count() != 3 || l.last().Header.Get("If-None-Match") != `"v1"` {
		t.Fatalf("asked %d times, %v", l.count(), l.last().Header)
	}
	// Another server: nothing of the old one stays.
	o := newLand(t)
	r.set(Settings{Source: Own, URL: o.URL + "/o/{z}/{x}/{y}"})
	r.get(1, 0, 1, "/o/1/0/1")
	if l, _ := os.ReadDir(filepath.Join(r.dir, "tiles")); len(l) != 1 {
		t.Error(l)
	}
}

func TestUntil(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for want, h := range map[time.Duration]http.Header{
		keepFor:          {},
		time.Minute:      {"Cache-Control": {"max-age=60"}, "Expires": {"Thu, 01 Jan 2099 00:00:00 GMT"}},
		50 * time.Second: {"Cache-Control": {"public,max-age=60"}, "Age": {"10"}},
		time.Hour:        {"Expires": {"Wed, 30 Dec 2026 13:00:00 GMT"}},
		0:                {"Cache-Control": {"no-cache"}},
	} {
		if got := until(h, now).Sub(now); got != want {
			t.Errorf("%v: %s, want %s", h, got, want)
		}
	}
}

func TestTrouble(t *testing.T) {
	r, l := newRig(t), newLand(t)
	r.set(Settings{Source: Own, URL: l.URL + "/{z}/{x}/{y}?key=s3cret"})
	r.get(0, 0, 0, "/0/0/0")
	l.set(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	})
	r.fails(1, 0, 0, ErrAway)
	n := l.count()
	r.fails(1, 0, 1, ErrAway) // it is left alone
	r.clock = r.clock.Add(119 * time.Second)
	r.fails(1, 0, 1, ErrAway)
	if l.count() != n {
		t.Error("asked again too soon")
	}
	if _, why := r.Settings(); why != "it answered 429 Too Many Requests" {
		t.Error(why)
	}
	r.clock = r.clock.Add(keepFor)
	r.get(0, 0, 0, "/0/0/0") // an old one is better than none
	l.set(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html><script>alert(1)</script>") })
	r.clock = r.clock.Add(time.Hour)
	r.fails(1, 0, 0, ErrAway)
	l.set(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) })
	r.fails(1, 0, 0, ErrNone)
	l.set(nil)
	r.get(1, 0, 0, "/1/0/0")
	if _, why := r.Settings(); why != "" {
		t.Error("the trouble is over: " + why)
	}
	l.set(func(w http.ResponseWriter, q *http.Request) { http.Redirect(w, q, q.URL.String(), http.StatusFound) })
	r.fails(1, 1, 1, ErrAway)
	if _, why := r.Settings(); why == "" || strings.Contains(why, "s3cret") {
		t.Error(why)
	}
	r.clock = r.clock.Add(time.Hour)
	l.Close()
	r.fails(1, 1, 1, ErrAway)
	if _, why := r.Settings(); why == "" || strings.Contains(why, "s3cret") {
		t.Error(why)
	}
}

func TestTogether(t *testing.T) {
	r, l := newRig(t), newLand(t)
	r.set(Settings{Source: Own, URL: l.URL + "/{z}/{x}/{y}"})
	begun, go_ := make(chan bool, 10), make(chan bool)
	l.set(func(w http.ResponseWriter, q *http.Request) {
		begun <- true
		select {
		case <-go_:
			fmt.Fprint(w, png, "x")
		case <-q.Context().Done():
		}
	})
	first, leave := context.WithCancel(context.Background())
	gone := make(chan error)
	go func() { _, err := r.Get(first, 1, 0, 0); gone <- err }()
	<-begun
	got := make(chan error, 3)
	for range 3 {
		go func() { _, err := r.Get(context.Background(), 1, 0, 0); got <- err }()
	}
	time.Sleep(20 * time.Millisecond)
	leave() // the others still want it
	if err := <-gone; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	<-begun
	time.Sleep(20 * time.Millisecond)
	close(go_)
	for range 3 {
		if err := <-got; err != nil {
			t.Error(err)
		}
	}
	if l.count() != 2 {
		t.Errorf("asked %d times", l.count())
	}
	if _, why := r.Settings(); why != "" {
		t.Error("somebody who left is no trouble: " + why)
	}
}

func TestRoom(t *testing.T) {
	r, l := newRig(t), newLand(t)
	r.set(Settings{Source: Own, URL: l.URL + "/{z}/{x}/{y}"})
	l.set(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, png, strings.Repeat("x", 1000)) })
	r.limit = 5500
	for x := range 6 {
		if _, err := r.Get(context.Background(), 3, x, 0); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(time.Duration(x-100) * time.Hour)
		for _, f := range r.files() {
			if strings.Contains(filepath.ToSlash(f.path), fmt.Sprintf("/3/%d/", x)) {
				os.Chtimes(f.path, old, old)
			}
		}
	}
	left := r.files()
	if len(left) != 4 || r.size > 5500 {
		t.Errorf("%d files, %d bytes", len(left), r.size)
	}
	n := l.count()
	r.Get(context.Background(), 3, 4, 0)
	if l.count() != n {
		t.Error("the newer ones have to stay")
	}
}
