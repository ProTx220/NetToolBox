package users

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/secrets"
)

func TestKeys(t *testing.T) {
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		k    Key
		days int
	}{
		{Key{Name: "", Role: Viewer}, 0}, {Key{Name: "x", Role: Admin}, 0}, {Key{Name: "x"}, 0}, {Key{Name: "x", Role: "root"}, 0},
		{Key{Name: "x", Role: Viewer}, -1}, {Key{Name: "x", Role: Viewer}, 4000}, {Key{Name: "x", Role: Metrics, Limited: true}, 0},
	} {
		if _, _, err := s.AddKey(bad.k, bad.days, "Anna"); err == nil {
			t.Errorf("made %+v", bad)
		}
	}
	graph, k, err := s.AddKey(Key{Name: " Grafana ", Role: Metrics, Limited: true, Sites: []string{"Lviv", "Lviv"}}, 0, "Anna")
	if err != nil {
		t.Fatal(err)
	}
	if k.Name != "Grafana" || k.Role != Metrics || len(k.Sites) != 1 || k.By != "Anna" || !strings.HasPrefix(graph, k.Start) || len(k.Start) > 8 {
		t.Errorf("%+v", k)
	}
	if _, _, err := s.AddKey(Key{Name: "grafana", Role: Viewer}, 0, "Anna"); err == nil {
		t.Error("two keys with one name")
	}
	script, _, err := s.AddKey(Key{Name: "Script", Role: Operator}, 30, "Anna")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "users.json"))
	if strings.Contains(string(b), graph) || strings.Contains(string(b), script) {
		t.Error("the file has a key in it")
	}

	// After a restart they are the same.
	if s, err = Open(dir, box); err != nil {
		t.Fatal(err)
	}
	u, done, ok := s.ByKey(graph, "10.0.0.1")
	if !ok || u.Role != Metrics || !u.Sees("Lviv") || u.Sees("Office") || u.Role.Rank() >= Viewer.Rank() {
		t.Errorf("%+v %v", u, ok)
	}
	for _, wrong := range []string{"", KeyPrefix, graph[:len(graph)-1], graph + "0", digest(graph), KeyPrefix + digest(graph)} {
		if _, _, ok := s.ByKey(wrong, ""); ok {
			t.Errorf("%q lets in", wrong)
		}
	}
	for _, x := range s.Keys() {
		if used := x.Name == "Grafana"; used == x.Used.IsZero() || used != (x.IP == "10.0.0.1") {
			t.Errorf("%+v", x)
		}
	}
	if _, err := s.RemoveKey(k.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Error("what is open with a removed key stays open")
	}
	if _, _, ok := s.ByKey(graph, ""); ok {
		t.Error("a removed key lets in")
	}
	if _, err := s.RemoveKey(k.ID); err != ErrNoKey {
		t.Error(err)
	}

	now := time.Now()
	s.now = func() time.Time { return now.AddDate(0, 0, 29) }
	if _, _, ok := s.ByKey(script, ""); !ok {
		t.Error("over too early")
	}
	s.now = func() time.Time { return now.AddDate(0, 0, 31) }
	if _, _, ok := s.ByKey(script, ""); ok {
		t.Error("an expired key lets in")
	}
}

// What a key has open ends when the key expires, also when the program was started after that.
func TestKeyExpires(t *testing.T) {
	s := &Service{now: time.Now}
	k := &apiKey{Key: Key{Expires: time.Now().Add(50 * time.Millisecond)}}
	s.start(k)
	select {
	case <-k.done:
		t.Fatal("over at once")
	default:
	}
	past := &apiKey{Key: Key{Expires: time.Now().Add(-time.Hour)}}
	s.start(past)
	for _, x := range []*apiKey{k, past} {
		select {
		case <-x.done:
		case <-time.After(10 * time.Second):
			t.Fatal("never over")
		}
		x.stop() // removed later: closed already
	}
}
