package exposure

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/driver"
	_ "nettoolbox/internal/drivers/routeros"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
)

func TestJudge(t *testing.T) {
	telnet, ssh := model.Service{ID: "telnet", Plain: true}, model.Service{ID: "ssh"}
	snmp := model.Service{ID: "snmp", Plain: true, Guessable: true}
	for _, c := range []struct {
		s     model.Service
		reach string
		want  string
	}{
		{telnet, "internet", Danger}, {telnet, "some", Warning}, {telnet, "outside", Warning}, {telnet, "inside", Warning},
		{ssh, "internet", Warning}, {ssh, "some", Fine}, {ssh, "outside", Fine}, {ssh, "inside", Fine},
		{snmp, "internet", Danger}, {snmp, "inside", Warning},
		{model.Service{ID: "http", Plain: true}, "inside", Fine}, {model.Service{ID: "api", Plain: true}, "internet", Danger},
		{model.Service{ID: "dns"}, "internet", Danger}, {model.Service{ID: "dns"}, "inside", Fine}, {model.Service{ID: "dns"}, "some", Fine},
	} {
		c.s.Reach = c.reach
		level, why, fix := judge(c.s)
		if level != c.want || why == "" || (level != Fine) != (fix != "") {
			t.Errorf("%s %s: %s, %q, %q", c.s.ID, c.reach, level, why, fix)
		}
		if c.s.Unsure = true; c.reach == "internet" {
			if level, why, _ := judge(c.s); level != Warning || !strings.HasPrefix(why, "Only maybe") {
				t.Errorf("unsure %s: %s %q", c.s.ID, level, why)
			}
		}
	}
}

type rig struct {
	*Service
	last  map[string]model.Snapshot
	tells map[string]model.Access
	fail  error
	reads int
	said  map[string]string
	again int
	clock time.Time
}

type session struct {
	driver.Session
	r  *rig
	id string
}

func (s session) Access(context.Context) (model.Access, error) {
	s.r.reads++
	return s.r.tells[s.id], s.r.fail
}

func (r *rig) Last(id string) model.Snapshot                  { return r.last[id] }
func (r *rig) Session(id string) (driver.Session, error)      { return session{nil, r, id}, nil }
func (r *rig) Trouble(id, kind, text string, since time.Time) { r.said[id] = text }
func (r *rig) Renew(id, kind string)                          { r.again++ }
func (r *rig) round()                                         { r.read(context.Background()); r.warn() }
func (r *rig) row(t *testing.T, id string) Row {
	t.Helper()
	for _, x := range r.Overview(func(inventory.Device) bool { return true }).Devices {
		if x.ID == id {
			return x
		}
	}
	t.Fatal("no such row")
	return Row{}
}

func (r *rig) open(t *testing.T, dir string, store *inventory.Store) {
	s, err := New(dir, Deps{Store: store, Monitor: r, Alerts: r})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return r.clock }
	r.Service = s
}

func service(id, reach string, plain bool) model.Service {
	return model.Service{ID: id, Name: strings.ToUpper(id), Proto: "tcp", Port: "1", Reach: reach, Plain: plain}
}

func TestService(t *testing.T) {
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{last: map[string]model.Snapshot{}, tells: map[string]model.Access{}, said: map[string]string{}, clock: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	r.open(t, dir, store)
	add := func(name string, caps ...string) string {
		d, err := store.Create(inventory.Input{Name: name, Driver: "routeros", Host: name + ".test", Config: map[string]any{"username": "u"}, Secrets: map[string]string{"password": "p"}})
		if err != nil {
			t.Fatal(err)
		}
		r.last[d.ID] = model.Snapshot{State: model.StateOnline, Caps: caps}
		return d.ID
	}
	a, b := add("a", "overview", "access"), add("b", "overview")
	if x := r.row(t, a); x.Reason == "" || len(x.Services) > 0 {
		t.Errorf("%+v", x)
	}
	r.tells[a] = model.Access{Public: []string{"203.0.113.1"}, Services: []model.Service{service("dns", "inside", false), service("ssh", "internet", false), service("telnet", "internet", true)}}
	r.round()
	x := r.row(t, a)
	if len(x.Services) != 3 || x.Services[0].ID != "telnet" || x.Services[1].ID != "ssh" || x.At.IsZero() || r.reads != 1 {
		t.Errorf("%d reads, %+v", r.reads, x)
	}
	if !strings.Contains(r.row(t, b).Reason, "does not tell") {
		t.Errorf("%+v", r.row(t, b))
	}
	if r.said[a] != "Anybody on the internet can reach TELNET" {
		t.Error(r.said)
	}
	if _, ok := r.said[b]; ok {
		t.Error(r.said)
	}

	// Asked again after an hour, or by hand.
	r.round()
	if r.reads != 1 {
		t.Error("asked too often")
	}
	if n := r.Check(nil); n != 1 || !r.row(t, a).Busy {
		t.Error(n)
	}
	r.tells[a].Services[0].Reach = "internet"
	r.round()
	if r.reads != 2 || r.row(t, a).Busy || r.said[a] != "Anybody on the internet can reach DNS and TELNET" || r.again != 1 {
		t.Error(r.reads, r.said, r.again)
	}

	// It may be so: no alert, until it is open wider.
	if err := r.Accept(Accepted{Service: "dns", Device: a, Reach: "internet", Note: " ours ", By: "Anna"}, true); err != nil {
		t.Fatal(err)
	}
	if err := r.Accept(Accepted{Service: "telnet", Reach: "some"}, true); err != nil {
		t.Fatal(err)
	}
	r.warn()
	if r.said[a] != "Anybody on the internet can reach TELNET" || r.again != 1 {
		t.Error(r.said, r.again)
	}
	r.tells[a].Services[2].Reach = "some"
	r.clock = r.clock.Add(readEvery)
	r.round()
	if r.said[a] != "" {
		t.Error(r.said)
	}
	for _, f := range r.row(t, a).Services {
		if (f.Aside != nil) != (f.ID != "ssh") {
			t.Errorf("%+v", f)
		}
	}
	for _, c := range []Accepted{{Service: "ftp", Reach: "internet"}, {Service: "dns", Device: b, Reach: "internet"}} {
		if err := r.Accept(c, true); !errors.Is(err, ErrNotFound) {
			t.Error(err)
		}
	}
	if err := r.Accept(Accepted{Service: "ssh", Device: a}, false); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}

	// Kept over a restart; what it told stays when it fails or is away.
	r.open(t, dir, store)
	r.fail = errors.New("no way")
	r.round()
	if x := r.row(t, a); len(x.Services) != 3 || x.Error == "" || x.Services[0].ID != "ssh" || x.Services[1].Aside == nil {
		t.Errorf("%+v", x)
	}
	if err := r.Accept(Accepted{Service: "dns", Device: a}, false); err != nil {
		t.Fatal(err)
	}
	r.last[a] = model.Snapshot{State: model.StateOffline}
	r.round()
	if r.said[a] != "Anybody on the internet can reach DNS" || r.Check(nil) != 0 {
		t.Error(r.said)
	}

	// Another kind of device now.
	r.last[a] = model.Snapshot{State: model.StateOnline, Caps: []string{"overview"}}
	r.round()
	if r.said[a] != "" || len(r.row(t, a).Services) > 0 {
		t.Error(r.said)
	}
	if _, err := store.Delete(a); err != nil {
		t.Fatal(err)
	}
	r.round()
	if len(r.st.Devices) != 1 || len(r.st.Accepted) != 1 {
		t.Errorf("%+v", r.st)
	}
	if alerts.KindName(alerts.KindExposed) != "Open to the internet" {
		t.Error("the alert has no name")
	}
}
