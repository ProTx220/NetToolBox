package snapshots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
)

// fake is a device with a few settings sections that behave like RutOS.
type fake struct {
	mu     sync.Mutex
	data   map[string]any
	fail   map[string]error
	writes []string
	broken error // every write
}

const (
	rules  = "/firewall/rules/config"
	lan    = "/lan/config"
	tunnel = "/wireguard/config"
	peers  = "/wireguard/{id}/peers/config"
	gone   = "/mqtt/config"
	seen   = "/blocked/config"
)

var crud = []string{"GET", "PUT", "POST", "DELETE"}

func sections() []config.Section {
	item := []string{"GET", "PUT", "DELETE"}
	return []config.Section{
		{Path: rules, Title: "Rules", Kind: config.Collection, Methods: crud, ItemPath: rules + "/{id}", ItemMethods: item,
			Fields: []config.Field{{Key: "dest_port", Label: "Port"}, {Key: "hits", ReadOnly: true}}},
		{Path: lan, Title: "LAN", Kind: config.Single, Methods: []string{"GET", "PUT"}},
		{Path: tunnel, Title: "Tunnels", Kind: config.Collection, Methods: crud, ItemPath: tunnel + "/{id}", ItemMethods: item,
			Fields: []config.Field{{Key: "private_key", Secret: true}}},
		{Path: peers, Title: "Peers", Kind: config.Collection, Methods: crud, ItemPath: peers + "/{peer}", ItemMethods: item,
			Params: []config.Param{{Name: "id", Source: tunnel, Field: "id"}}},
		{Path: gone, Title: "MQTT", Kind: config.Single, Methods: []string{"GET", "PUT"}},
		{Path: seen, Title: "Blocked", Kind: config.Collection, Methods: []string{"GET", "DELETE"}},
	}
}

func newFake() *fake {
	return &fake{fail: map[string]error{gone: config.ErrNotInstalled}, data: map[string]any{
		rules: []any{
			map[string]any{"id": "1", "name": "ssh", "dest_port": "22", "hits": "5"},
			map[string]any{"id": "2", "name": "web", "dest_port": "80", "proto": []any{"tcp"}},
		},
		lan:    map[string]any{"ipv4": map[string]any{"addr": "192.168.1.1", "mtu": float64(1500)}, "password": "pw-one"},
		tunnel: []any{map[string]any{"id": "wg0", "private_key": "sekret-key", "enabled": "1"}},
		"/wireguard/wg0/peers/config": []any{
			map[string]any{"id": "p1", "name": "phone", "public_key": "PUB"},
		},
	}}
}

func (f *fake) Facts(context.Context) (model.Facts, error) {
	return model.Facts{Model: "RUT", Firmware: "7.1"}, nil
}
func (f *fake) Health(context.Context) (model.Health, error) { return model.Health{}, nil }
func (f *fake) Close()                                       {}
func (f *fake) Session(string) (driver.Session, error)       { return f, nil }

func (f *fake) ConfigTree(context.Context) (*config.Tree, error) {
	return &config.Tree{Root: config.Node{Children: []*config.Node{{Path: []string{"Network"}, Page: true}}}}, nil
}
func (f *fake) ConfigPage(_ context.Context, menu []string) (*config.Page, error) {
	return &config.Page{Path: menu, Sections: sections()}, nil
}
func (f *fake) ConfigRead(_ context.Context, path string, _ bool) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[path]; err != nil {
		return nil, err
	}
	v, ok := f.data[path]
	if !ok {
		return nil, fmt.Errorf("unexpected read of %s", path)
	}
	return clone(v), nil
}

func clone(v any) any {
	b, _ := json.Marshal(v)
	var out any
	json.Unmarshal(b, &out)
	return out
}

func (f *fake) ConfigWrite(_ context.Context, method, path string, data any) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.broken != nil {
		return nil, f.broken
	}
	body, _ := json.Marshal(data)
	f.writes = append(f.writes, method+" "+path+" "+string(body))
	merge := func(dst map[string]any, src map[string]any) {
		for k, v := range src {
			if sub, ok := v.(map[string]any); ok && dst[k] != nil {
				for sk, sv := range sub {
					dst[k].(map[string]any)[sk] = sv
				}
				continue
			}
			dst[k] = v
		}
	}
	if m, ok := f.data[path].(map[string]any); ok && method == http.MethodPut {
		merge(m, clone(data).(map[string]any))
		return nil, nil
	}
	if list, ok := f.data[path].([]any); ok {
		switch method {
		case http.MethodPost:
			e := clone(data).(map[string]any)
			e["id"] = fmt.Sprint(len(f.writes) + 100)
			f.data[path] = append(list, e)
		case http.MethodDelete:
			var keep []any
			for _, e := range list {
				if !strings.Contains(string(body), `"`+e.(map[string]any)["id"].(string)+`"`) {
					keep = append(keep, e)
				}
			}
			f.data[path] = keep
		}
		return nil, nil
	}
	dir, id := filepath.Split(path)
	for _, e := range f.data[strings.TrimSuffix(dir, "/")].([]any) {
		if e.(map[string]any)["id"] == id {
			merge(e.(map[string]any), clone(data).(map[string]any))
			return nil, nil
		}
	}
	return nil, errors.New("no such entry")
}

func (f *fake) list(path string) []any { return f.data[path].([]any) }

func collect(t *testing.T, f *fake) *Snapshot {
	t.Helper()
	s, err := Collect(context.Background(), f, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func brief(d Diff) []string {
	out := []string{}
	for _, c := range d.Changes {
		out = append(out, fmt.Sprintf("%s %s|%s|%s|%s->%s", c.Kind, c.Section, c.Item, c.Field, c.Before, c.After))
	}
	return out
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestCollect(t *testing.T) {
	f := newFake()
	s := collect(t, f)
	if len(s.Sections) != 4 || s.section("/wireguard/wg0/peers/config") == nil {
		t.Fatalf("sections: %+v", s.Sections)
	}
	if s.section(seen) != nil {
		t.Error("a list the device fills itself is not configuration")
	}
	if len(s.Missing) != 1 || len(s.Errors) != 0 {
		t.Errorf("missing %v, errors %v", s.Missing, s.Errors)
	}
	f.fail[lan] = driver.ErrUnreachable
	if _, err := Collect(context.Background(), f, nil); !errors.Is(err, driver.ErrUnreachable) {
		t.Errorf("a device that stops answering gives no snapshot: %v", err)
	}
}

func TestCompare(t *testing.T) {
	f := newFake()
	a := collect(t, f)
	if d := Compare(a, collect(t, f)); len(d.Changes) != 0 {
		t.Fatalf("nothing changed, got %v", brief(d))
	}
	r := f.list(rules)
	r[0].(map[string]any)["dest_port"] = float64(2222)
	r[0].(map[string]any)["empty"] = ""
	f.data[rules] = []any{r[0], map[string]any{"id": "3", "name": "dns", "dest_port": "53"}}
	f.data[lan].(map[string]any)["ipv4"].(map[string]any)["mtu"] = "1400"
	f.data[lan].(map[string]any)["password"] = "pw-two"
	f.list(tunnel)[0].(map[string]any)["private_key"] = "other"
	d := Compare(a, collect(t, f))
	expect(t, brief(d),
		"removed Rules|web||name: web, Port: 80, proto: tcp->",
		"changed Rules|ssh|dest_port|22->2222",
		"added Rules|dns||->name: dns, Port: 53",
		"changed LAN||ipv4.mtu|1500->1400",
		"changed LAN||password|•••->•••",
		"changed Tunnels|wg0|private_key|•••->•••",
	)
	if b, _ := json.Marshal(d); strings.Contains(string(b), "pw-") || strings.Contains(string(b), "sekret") {
		t.Error("secrets must not leave the backend")
	}
}

// UCI renames anonymous sections when they change or move.
func TestCompareUnstableIDs(t *testing.T) {
	sec := func(entries ...any) *Snapshot {
		return &Snapshot{Sections: []Section{{Path: "/r", Title: "R", Menu: []string{"N"}, Kind: config.Collection, Data: entries}}}
	}
	e := func(id, src, port string) any {
		return map[string]any{"id": id, "src": src, "port": port, "proto": "tcp", "target": "ACCEPT"}
	}
	a := sec(e("cfg01aaaa", "lan", "1"), e("cfg02bbbb", "wan", "2"), e("cfg03cccc", "vpn", "3"))
	b := sec(e("cfg01bbbb", "wan", "2"), e("cfg02dddd", "vpn", "33"))
	expect(t, brief(Compare(a, b)),
		"removed R|cfg01aaaa||port: 1, proto: tcp, src: lan, target: ACCEPT->",
		"changed R|cfg02dddd|port|3->33")
	// The same order of entries, another order, and entries without ids.
	expect(t, brief(Compare(b, sec(e("cfg01eeee", "vpn", "33"), e("cfg02ffff", "wan", "2")))),
		"reordered R|||cfg01bbbb\ncfg02dddd->cfg01eeee\ncfg02ffff")
}

// Lists of an entry follow it when its id changes.
func TestCompareNested(t *testing.T) {
	f := newFake()
	a := collect(t, f)
	f.list(tunnel)[0].(map[string]any)["id"] = "wg7"
	f.data["/wireguard/wg7/peers/config"] = []any{map[string]any{"id": "p1", "name": "phone", "public_key": "NEW"}}
	delete(f.data, "/wireguard/wg0/peers/config")
	expect(t, brief(Compare(a, collect(t, f))), "changed Peers of wg7|phone|public_key|PUB->NEW")

	f.fail["/wireguard/wg7/peers/config"] = errors.New("boom")
	if d := Compare(a, collect(t, f)); len(d.Changes) != 0 || len(d.Skipped) != 1 {
		t.Errorf("unreadable now: %v %v", brief(d), d.Skipped)
	}
	if d := Compare(collect(t, f), a); len(d.Changes) != 0 || len(d.Skipped) != 1 {
		t.Errorf("unreadable then: %v %v", brief(d), d.Skipped)
	}
	// The tunnel is gone, and another one has its id.
	f.data[tunnel] = []any{map[string]any{"id": "wg0", "private_key": "k2", "enabled": "0", "port": "1", "mtu": "2"}}
	f.data["/wireguard/wg0/peers/config"] = []any{}
	f.list(tunnel)[0].(map[string]any)["id"] = "wg1"
	f.data["/wireguard/wg1/peers/config"] = []any{}
	d := brief(Compare(a, collect(t, f)))
	if len(d) != 3 || !strings.HasPrefix(d[2], "removed Peers of wg0|phone") && !strings.HasPrefix(d[0], "removed Peers of wg0|phone") {
		t.Errorf("%q", d)
	}
}

func TestCompareUnreadable(t *testing.T) {
	f := newFake()
	a := collect(t, f)
	f.fail[lan] = errors.New("boom")
	d := Compare(a, collect(t, f))
	if len(d.Changes) != 0 || len(d.Skipped) != 1 {
		t.Errorf("a section that could not be read did not change: %v, %v", brief(d), d.Skipped)
	}
}

func TestExportImport(t *testing.T) {
	f := newFake()
	a := collect(t, f)
	b, err := a.Export()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"pw-one", "sekret-key"} {
		if strings.Contains(string(b), s) {
			t.Errorf("the exported file has %q", s)
		}
	}
	back, err := Import(b)
	if err != nil {
		t.Fatal(err)
	}
	if d := Compare(back, a); len(d.Changes) != 0 {
		t.Errorf("hidden values are not changes: %v", brief(d))
	}
	old := `{"teltobox-snapshot":1,"name":"X","model":"RUTX11","taken":"2026-01-02T03:04:05",
		"sections":[{"path":"` + lan + `","menu":["Network"],"title":"LAN","data":{"password":"z"}}]}`
	tb, err := Import([]byte(old))
	if err != nil || tb.Meta.Model != "RUTX11" || tb.Sections[0].Kind != config.Single {
		t.Errorf("TeltoBox file: %v %+v", err, tb)
	}
	for _, bad := range []string{"", "[]", "{}", `{"nettoolbox-snapshot":9}`, `{"nettoolbox-snapshot":1}`} {
		if _, err := Import([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func service(t *testing.T, f *fake) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	return New(dir, box, f), dir
}

func wait(t *testing.T, s *Service, err error) *Job {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if _, j := s.Progress("dev"); !j.Running {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the job does not end")
	return nil
}

func TestServiceRestore(t *testing.T) {
	f := newFake()
	s, dir := service(t, f)
	me := Label{"Office", "10.0.0.1"}
	j := wait(t, s, s.Take("dev", me, "  first\n one "))
	if j.Error != "" || j.Saved == "" {
		t.Fatalf("take: %+v", j)
	}
	first := j.Saved

	raw, err := os.ReadFile(filepath.Join(dir, "snapshots", "dev", first+ext))
	if err != nil || strings.Contains(string(raw), "pw-one") || strings.Contains(string(raw), "192.168") {
		t.Errorf("the file must be encrypted: %v", err)
	}

	// Someone changes a rule, deletes one, adds one, and changes the password.
	r := f.list(rules)
	r[0].(map[string]any)["dest_port"] = "2222"
	f.data[rules] = []any{r[0], map[string]any{"id": "3", "name": "dns", "dest_port": "53"}}
	f.data[lan].(map[string]any)["ipv4"].(map[string]any)["mtu"] = "1400"
	f.data[lan].(map[string]any)["password"] = "pw-two"

	if _, err := s.Diff("dev", first, "nope-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown snapshot: %v", err)
	}
	if _, err := s.Diff("dev", "../../master", Now); !errors.Is(err, ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}
	wait(t, s, s.Read("dev", me))
	d, err := s.Diff("dev", first, Now)
	if err != nil || len(d.Changes) != 5 {
		t.Fatalf("%v %v", err, brief(d.Diff))
	}
	all := []int{0, 1, 2, 3, 4}
	for _, c := range d.Changes {
		if c.Blocked != "" {
			t.Errorf("%s %s: %s", c.Item, c.Field, c.Blocked)
		}
	}
	if _, err := s.PlanRestore("dev", first, "old", all); !errors.Is(err, ErrStale) {
		t.Errorf("another reading of the device: %v", err)
	}
	j = wait(t, s, s.Restore("dev", me, first, d.To.ID, all, true))
	if j.Error != "" || j.Restored == nil || j.Restored.Done != 4 || len(j.Restored.Failures) != 0 {
		t.Fatalf("restore: %+v %+v", j, j.Restored)
	}
	expect(t, f.writes,
		`POST `+rules+` {"dest_port":"80","name":"web","proto":["tcp"]}`,
		`PUT `+rules+`/1 {"dest_port":"22"}`,
		`PUT `+lan+` {"ipv4":{"mtu":1500},"password":"pw-one"}`,
		`DELETE `+rules+` ["3"]`)
	after, err := s.Diff("dev", first, Now)
	if err != nil || len(after.Changes) != 0 {
		t.Errorf("still different: %v %v", err, brief(after.Diff))
	}
	st, _ := s.State("dev")
	if len(st.Snapshots) != 2 || st.Snapshots[0].Note != "Before a restore" || *st.Snapshots[0].Changes != 5 || st.Snapshots[1].Note != "first one" {
		t.Errorf("list: %+v", st.Snapshots)
	}

	if err := s.SetNote("dev", first, "renamed"); err != nil {
		t.Fatal(err)
	}
	if m, b, err := s.Export("dev", first); err != nil || m.Note != "renamed" || len(b) == 0 {
		t.Errorf("export after a new note: %v %+v", err, m)
	}
	if err := s.Forget("dev"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.State("dev"); len(st.Snapshots) != 0 {
		t.Error("the snapshots of a removed device stay")
	}
}

func TestRestoreStopsWhenUnreachable(t *testing.T) {
	f := newFake()
	s, _ := service(t, f)
	first := wait(t, s, s.Take("dev", Label{}, "")).Saved
	f.list(rules)[0].(map[string]any)["dest_port"] = "1"
	f.data[lan].(map[string]any)["password"] = "x"
	wait(t, s, s.Read("dev", Label{}))
	d, _ := s.Diff("dev", first, Now)
	f.broken = driver.ErrUnreachable
	j := wait(t, s, s.Restore("dev", Label{}, first, d.To.ID, []int{0, 1}, true))
	if j.Restored.Done != 0 || len(j.Restored.Failures) != 1 || j.Restored.NotDone != 1 {
		t.Errorf("%+v", j.Restored)
	}
}

func TestBlocked(t *testing.T) {
	a := &Snapshot{Sections: []Section{{Path: "/x", Kind: config.Collection, Methods: []string{"GET", "PUT"}, ItemMethods: []string{"PUT"},
		ReadOnly: []string{"state"}, Data: []any{
			map[string]any{"id": "1", "state": "a", "password": "****", "name": "n"}, map[string]any{"id": "2"}}}}}
	b := &Snapshot{Sections: []Section{a.Sections[0]}}
	b.Sections[0].Data = []any{map[string]any{"id": "1", "state": "b", "password": "real", "name": "n"}, map[string]any{"id": "3", "k": "v"}}
	d := Compare(a, b)
	for _, c := range d.Changes {
		if blocked(&c) == "" {
			t.Errorf("%s %s %s should be blocked", c.Kind, c.Item, c.Field)
		}
	}
	if len(d.Changes) != 4 || len(Plan(d, []int{0, 1, 2, 3})) != 0 {
		t.Errorf("%v", brief(d))
	}
}

func TestPutBackUnset(t *testing.T) {
	one := func(v map[string]any) *Snapshot {
		return &Snapshot{Sections: []Section{{Path: "/x", Kind: config.Single, Methods: []string{"GET", "PUT"}, Data: v}}}
	}
	d := Compare(one(map[string]any{}), one(map[string]any{"apn": "x", "dns": []any{"1.1.1.1"}}))
	steps := Plan(d, []int{0, 1})
	if b, _ := json.Marshal(steps[0].body); len(steps) != 1 || string(b) != `{"apn":"","dns":[]}` {
		t.Errorf("%d steps, %s", len(steps), b)
	}
}

func TestSecretNames(t *testing.T) {
	for k, want := range map[string]bool{
		"password": true, "wpa_psk": true, "key": true, "private_key": true, "community": true, "pincode": true, "appkey": true,
		"public_key": false, "password_length": false, "dest_port": false, "cafile:file_size": false, "keyexchange": false, "passive_interface": false, "passwd": true, "askpass": true, "pin": false,
	} {
		if isSecretKey(k) != want {
			t.Errorf("%s: %v", k, !want)
		}
	}
}

func TestScheduled(t *testing.T) {
	f := newFake()
	s, _ := service(t, f)
	me := Label{"Office", "10.0.0.1"}
	j := wait(t, s, s.Take("dev", me, "")) // by a person: it is never pruned
	mine := j.Saved
	take := func() (Meta, bool) {
		t.Helper()
		m, same, err := s.TakeScheduled(context.Background(), "dev", me)
		if err != nil {
			t.Fatal(err)
		}
		return m, same
	}
	if m, same := take(); !same || m.ID != mine {
		t.Errorf("nothing changed: %+v %v", m, same)
	}
	var ids []string
	for i := range 4 {
		f.list(rules)[0].(map[string]any)["dest_port"] = fmt.Sprint(3000 + i)
		m, same := take()
		if same || !m.Auto || m.Changes == nil || *m.Changes != 1 {
			t.Fatalf("%+v %v", m, same)
		}
		ids = append(ids, m.ID)
	}
	if err := s.SetNote("dev", ids[0], "before the move"); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune("dev", 2); err != nil {
		t.Fatal(err)
	}
	list, err := s.files.list("dev")
	left := map[string]bool{}
	for _, m := range list {
		left[m.ID] = true
	}
	if err != nil || len(left) != 4 || !left[mine] || !left[ids[0]] || !left[ids[2]] || !left[ids[3]] {
		t.Errorf("%v %v", left, err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, _, err := s.TakeScheduled(ctx, "dev", me); err == nil {
		if _, j := s.Progress("dev"); j != nil && j.Running {
			t.Error("still running")
		}
	}
}

type undoing struct {
	*fake
	arm, lost error
	log       []string
}

func (u *undoing) Session(string) (driver.Session, error) { return u, nil }

func (u *undoing) CanCutOff(p []string) bool { return len(p) > 0 }
func (u *undoing) ArmUndo(context.Context) (driver.Undo, error) {
	u.log = append(u.log, "arm")
	return u, u.arm
}
func (u *undoing) Extend(context.Context) error {
	u.log = append(u.log, "extend")
	return nil
}
func (u *undoing) Keep(context.Context) error {
	u.log = append(u.log, "keep")
	return u.lost
}

func TestApplyUndo(t *testing.T) {
	u := &undoing{fake: newFake()}
	steps := []Step{{Title: "a", method: http.MethodPut, path: lan, body: map[string]any{}}, {Title: "b", method: http.MethodPut, path: lan, body: map[string]any{}}}
	if r := Apply(t.Context(), u, steps, u, func(int, int) {}); r.Done != 2 || strings.Join(u.log, " ") != "extend extend" {
		t.Errorf("%+v %v", r, u.log)
	}
	for name, c := range map[string]struct {
		arm, lost error
		undo      bool
		log       string
	}{
		"kept":             {nil, nil, true, "arm extend keep"},
		"not asked for":    {nil, nil, false, ""},
		"cannot be armed":  {driver.ErrUnsupported, nil, true, "arm"},
		"taken back by it": {nil, &driver.UndoneError{}, true, "arm extend keep"},
	} {
		u := &undoing{fake: newFake(), arm: c.arm, lost: c.lost}
		s, _ := service(t, u.fake)
		s.source = u
		first := wait(t, s, s.Take("dev", Label{}, "")).Saved
		u.data[lan].(map[string]any)["password"] = "x"
		wait(t, s, s.Read("dev", Label{}))
		d, _ := s.Diff("dev", first, Now)
		j := wait(t, s, s.Restore("dev", Label{}, first, d.To.ID, []int{0}, c.undo))
		if got := strings.Join(u.log, " "); got != c.log {
			t.Errorf("%s: %s", name, got)
		}
		if (c.arm != nil) != (j.Error != "" && len(u.writes) == 0) || (c.lost != nil) != (j.Restored != nil && j.Restored.Undone != "") {
			t.Errorf("%s: %+v %+v %v", name, j, j.Restored, u.writes)
		}
	}
}
