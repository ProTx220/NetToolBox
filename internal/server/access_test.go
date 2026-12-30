package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/audit"
	"nettoolbox/internal/backups"
	"nettoolbox/internal/bulk"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inbox"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/policy"
	"nettoolbox/internal/reports"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
	"nettoolbox/internal/speedtest"
	"nettoolbox/internal/syslog"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/terminal"
	"nettoolbox/internal/tiles"
	"nettoolbox/internal/topology"
	"nettoolbox/internal/trends"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/users"
	"nettoolbox/internal/vulns"
)

type plain struct{}

func (plain) Info() driver.Info                            { return driver.Info{ID: "plain", Name: "Plain"} }
func (d plain) Open(driver.Target) (driver.Session, error) { return d, nil }
func (plain) Facts(context.Context) (model.Facts, error)   { return model.Facts{}, nil }
func (plain) Health(context.Context) (model.Health, error) { return model.Health{}, nil }
func (plain) Close()                                       {}

func init() { driver.Register(plain{}) }

const pw = "correct horse"

type site struct {
	t   *testing.T
	dir string
	s   *Server
	url string
}

func newSite(t *testing.T) *site {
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
	tmpl, err := templates.New(dir, templates.Deps{Box: box, Store: store, Monitor: mon, Alerts: warn})
	must(err)
	upd, err := updates.New(dir, updates.Deps{Store: store, Monitor: mon})
	must(err)
	logs, err := syslog.New(dir, syslog.Deps{Store: store, Monitor: mon, Alerts: warn})
	must(err)
	weak, err := vulns.New(dir, vulns.Deps{Store: store, Monitor: mon, Updates: upd, Alerts: warn})
	must(err)
	exposed, err := exposure.New(dir, exposure.Deps{Store: store, Monitor: mon, Alerts: warn})
	must(err)
	rules, err := policy.New(dir, policy.Deps{Store: store, Monitor: mon, Exposure: exposed, Vulns: weak, Updates: upd, Backups: backs, Templates: tmpl})
	must(err)
	reps, err := reports.New(dir, reports.Deps{Store: store, Monitor: mon, Planned: upd.Within, Alerts: warn, Vulns: weak, Exposure: exposed, Updates: upd, Backups: backs, Templates: tmpl, Policy: rules})
	must(err)
	jobs, err := bulk.New(dir, bulk.Deps{Templates: tmpl, Windows: upd, Box: box, Store: store, Monitor: mon, Alerts: warn, Keys: terminal.NewKeys(filepath.Join(dir, "k")), Backup: backs.Make})
	must(err)
	topo, err := topology.New(dir, store, mon)
	must(err)
	land, err := tiles.New(dir, box, "1")
	must(err)
	found, err := inbox.New(dir, inbox.Deps{Store: store, Map: topo, Alerts: warn, Wait: time.Second})
	must(err)
	people, err := users.Open(dir, box)
	must(err)
	s := New(Options{Mode: ModeServer, DataDir: dir, Token: "the-token", Store: store, Monitor: mon, Snaps: snaps, Configs: cfgs, Speed: speed,
		Alerts: warn, Backups: backs, Bulk: jobs, Topology: topo, Tiles: land, Templates: tmpl, Updates: upd, Vulns: weak, Exposure: exposed, Policy: rules, Syslog: logs, Reports: reps, Trends: trends.New(dir, store, mon), Inbox: found, Audit: audit.Open(dir), Users: people})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &site{t, dir, s, srv.URL}
}

type client struct {
	*site
	http *http.Client
}

func (s *site) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{s, &http.Client{Jar: jar, // not on to the page: it is only there after a build of the UI
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) try(method, path, body string) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.url+path, strings.NewReader(body))
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (c *client) call(method, path, body string, want int) string {
	c.t.Helper()
	got, b := c.try(method, path, body)
	if got != want {
		c.t.Fatalf("%s %s: %d, want %d: %s", method, path, got, want, b)
	}
	return b
}

func (c *client) login(name, password string) *client {
	c.t.Helper()
	c.call("POST", "/api/v1/login", `{"name":"`+name+`","password":"`+password+`"}`, 204)
	return c
}

// member makes an account whose own password is chosen already.
func (s *site) member(u users.User) *client {
	s.t.Helper()
	made, err := s.s.opt.Users.Create(u, "given to them")
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.s.opt.Users.ChangePassword(made.ID, "given to them", pw, ""); err != nil {
		s.t.Fatal(err)
	}
	return s.client().login(u.Name, pw)
}

var hole = regexp.MustCompile(`\{\w+\}`)

func TestEveryAddressHasARule(t *testing.T) {
	s := newSite(t)
	mux := s.s.routes()
	seen := map[string]bool{}
	nobody := s.client()
	for _, p := range mux.patterns {
		seen[p] = true
		if _, ok := rules[p]; !ok {
			t.Errorf("no rule for %s", p)
		}
		method, path, _ := strings.Cut(p, " ")
		if code, _ := nobody.try(method, hole.ReplaceAllString(path, "x"), "{}"); code != 401 {
			t.Errorf("%s without signing in: %d", p, code)
		}
	}
	for p := range rules {
		if !seen[p] {
			t.Errorf("a rule for nothing: %s", p)
		}
	}
}

func TestFirstAdministrator(t *testing.T) {
	s := newSite(t)
	c := s.client()
	if b := c.call("GET", "/api/v1/auth", "", 200); !strings.Contains(b, `"setup":true`) {
		t.Error(b)
	}
	c.call("GET", "/auth?token=the-token", "", 303) // the desktop's way in is none here
	c.call("GET", "/api/v1/info", "", 401)
	c.call("POST", "/api/v1/setup", `{"token":"x","name":"Anna","password":"`+pw+`"}`, 400)
	c.call("POST", "/api/v1/setup", `{"token":"the-token","name":"Anna","password":"short"}`, 400)
	c.call("POST", "/api/v1/setup", `{"token":"the-token","name":"Anna","password":"`+pw+`"}`, 204)
	if b := c.call("GET", "/api/v1/info", "", 200); !strings.Contains(b, `"name":"Anna","role":"admin"`) {
		t.Error(b)
	}
	s.client().call("POST", "/api/v1/setup", `{"token":"the-token","name":"Eve","password":"`+pw+`"}`, 403)
	c.call("POST", "/api/v1/logout", "", 204)
	c.call("GET", "/api/v1/info", "", 401)
	c.call("POST", "/api/v1/login", `{"name":"my secret password","password":"x"}`, 401)
	c.call("POST", "/api/v1/login", `{"name":"Anna","password":"`+pw+`"}`, 204)

	// Someone new chooses a password before anything else.
	c.call("POST", "/api/v1/users", `{"name":"Bob","role":"operator","password":"given to him"}`, 201)
	bob := s.client().login("Bob", "given to him")
	bob.call("GET", "/api/v1/info", "", 200)
	if b := bob.call("GET", "/api/v1/devices", "", 403); !strings.Contains(b, `"renew":true`) {
		t.Error(b)
	}
	bob.call("POST", "/api/v1/me/password", `{"old":"given to him","new":"`+pw+`"}`, 204)
	bob.call("GET", "/api/v1/devices", "", 200)

	var j struct{ Entries []audit.Entry }
	json.Unmarshal([]byte(c.call("GET", "/api/v1/audit", "", 200)), &j)
	said := ""
	for _, e := range j.Entries {
		said += e.User + ": " + e.Act + " (" + e.Detail + ")\n"
	}
	for _, want := range []string{"Anna: Became the first administrator", ": Sign-in failed (No such user)", "Anna: Added a user (Bob: operator)", "Bob: Changed own password"} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in\n%s", want, said)
		}
	}
	b, _ := os.ReadFile(filepath.Join(s.dir, "audit.jsonl"))
	for _, secret := range []string{pw, "given to him", "my secret password", "the-token"} {
		if strings.Contains(string(b), secret) {
			t.Errorf("the journal tells %q", secret)
		}
	}
}

func TestRoles(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	who := map[users.Role]*client{
		admin:    s.client().login("Anna", pw),
		operator: s.member(users.User{Name: "Oleg", Role: operator}),
		viewer:   s.member(users.User{Name: "Vera", Role: viewer}),
	}
	// Whatever a role is not for is refused before anything happens.
	for p, ru := range rules {
		method, path, _ := strings.Cut(p, " ")
		for role, c := range who {
			if role.Rank() >= ru.role.Rank() {
				continue
			}
			if code, b := c.try(method, hole.ReplaceAllString(path, "x"), "{}"); code != 403 {
				t.Errorf("%s as %s: %d %s", p, role, code, b)
			}
		}
	}
	// What must never slip down a role.
	for p, role := range map[string]users.Role{
		"GET " + dev + "/terminal": operator, "GET " + dev + "/backups/{file}/password": operator, "GET " + dev + "/configs": operator,
		"GET " + dev + "/messages": operator, "GET " + dev + "/settings/data": operator, "GET /api/v1/jobs": operator, "GET /api/v1/templates/{template}": operator,
		"POST /api/v1/users": admin, "PUT /api/v1/users/{user}": admin, "GET /api/v1/audit": admin, "PUT " + dev: admin, "GET /api/v1/alerts/channels": admin,
	} {
		if rules[p].role != role {
			t.Errorf("%s is for %s", p, rules[p].role)
		}
	}
	for p, ru := range rules {
		if ru.role == viewer && !strings.HasPrefix(p, "GET ") && !strings.Contains(p, "/me/") && !strings.HasSuffix(p, "/poll") {
			t.Errorf("a viewer may %s", p)
		}
	}
	who[viewer].call("GET", "/api/v1/devices", "", 200)
	who[operator].call("GET", "/api/v1/jobs", "", 200)
	who[admin].call("GET", "/api/v1/users", "", 200)
}

func TestOnlySomeSites(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	anna := s.client().login("Anna", pw)
	add := func(name, where string) string {
		d, err := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: strings.ToLower(name) + ".lan", Name: name, Site: where})
		if err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	mine, other, none := add("Mine", "Lviv"), add("Other", "Office"), add("Nowhere", "")
	c := s.member(users.User{Name: "Oleg", Role: operator, Limited: true, Sites: []string{"Lviv"}})

	hidden := func(what, b string) {
		t.Helper()
		for _, x := range []string{other, none, `"Other"`, "Office", "Nowhere"} {
			if strings.Contains(b, x) {
				t.Errorf("%s tells of %s: %s", what, x, b)
			}
		}
	}
	b := c.call("GET", "/api/v1/devices", "", 200)
	hidden("devices", b)
	if !strings.Contains(b, mine) {
		t.Error("the own device is missing")
	}
	// Every address of a device that is not theirs answers as if there were none.
	for p, ru := range rules {
		if method, path, _ := strings.Cut(p, " "); strings.Contains(path, "/devices/{id}") && ru.role != admin {
			path = hole.ReplaceAllString(strings.Replace(path, "{id}", other, 1), "x")
			if code, b := c.try(method, path, "{}"); code != 404 || !strings.Contains(b, "No such device") {
				t.Errorf("%s: %d %s", p, code, b)
			}
		}
	}
	c.call("GET", "/api/v1/devices/"+mine, "", 200)

	plan := `{"scope":"site","site":"Office","on":true,"at":"03:00","files":true,"keepFiles":5,"keepVersions":5}`
	anna.call("PUT", "/api/v1/backups/plans", plan, 200)
	anna.call("PUT", "/api/v1/backups/settings", `{"folder":"","password":"x"}`, 200)
	b = c.call("GET", "/api/v1/backups", "", 200)
	hidden("backups", b)
	if strings.Contains(b, `"passwordSet":true`) {
		t.Error("the settings of the backups")
	}
	c.call("POST", "/api/v1/backups/run", `{"ids":["`+mine+`","`+other+`"]}`, 404)
	c.call("POST", "/api/v1/backups/run", `{"ids":[]}`, 202)
	c.call("POST", "/api/v1/backups/stop", "", 403)

	var ours, mixed bulk.Job
	c.call("POST", "/api/v1/jobs", `{"kind":"reboot","devices":["`+mine+`","`+other+`"]}`, 404)
	json.Unmarshal([]byte(c.call("POST", "/api/v1/jobs", `{"kind":"reboot","devices":["`+mine+`"]}`, 200)), &ours)
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/jobs", `{"kind":"reboot","devices":["`+mine+`","`+other+`"]}`, 200)), &mixed)
	if ours.By != "Oleg" {
		t.Error(ours.By)
	}
	if b := c.call("GET", "/api/v1/jobs", "", 200); !strings.Contains(b, ours.ID) || strings.Contains(b, mixed.ID) {
		t.Error(b)
	}
	c.call("GET", "/api/v1/jobs/"+ours.ID, "", 200)
	c.call("GET", "/api/v1/jobs/"+mixed.ID, "", 404)
	c.call("POST", "/api/v1/jobs/"+mixed.ID+"/stop", "", 404)

	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	c.call("POST", "/api/v1/alerts/mutes", `{"scope":"all","until":"`+until+`"}`, 403)
	c.call("POST", "/api/v1/alerts/mutes", `{"scope":"site","site":"Office","until":"`+until+`"}`, 403)
	c.call("POST", "/api/v1/alerts/mutes", `{"scope":"site","site":"Lviv","until":"`+until+`"}`, 200)
	var m alerts.Mute
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/alerts/mutes", `{"scope":"site","site":"Office","until":"`+until+`"}`, 200)), &m)
	c.call("DELETE", "/api/v1/alerts/mutes/"+m.ID, "", 403)
	anna.call("POST", "/api/v1/windows", `{"name":"All","days":[6],"from":"01:00","to":"05:00"}`, 201)
	anna.call("POST", "/api/v1/windows", `{"name":"Two","days":[6],"from":"01:00","to":"05:00","sites":["Lviv","Office"]}`, 201)
	var made struct{ ID string }
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/windows", `{"name":"Not theirs","days":[6],"from":"01:00","to":"05:00","sites":["Office"]}`, 201)), &made)
	b = c.call("GET", "/api/v1/updates", "", 200)
	hidden("windows", b)
	if !strings.Contains(b, `"name":"All"`) || !strings.Contains(b, `"sites":["Lviv"]`) || strings.Contains(b, "Not theirs") {
		t.Error(b)
	}
	c.call("POST", "/api/v1/updates/check", `{"devices":["`+other+`"]}`, 404)
	c.call("PUT", "/api/v1/updates/schedule", `{"every":0}`, 403)
	// Two lines of log, one of a device they do not see.
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() { defer close(ran); s.s.opt.Syslog.Run(ctx) }()
	defer func() { cancel(); <-ran }()
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	anna.call("PUT", "/api/v1/logs/receiver", fmt.Sprintf(`{"on":true,"port":%d,"days":1,"mb":50}`, port), 204)
	for try := 0; !strings.Contains(anna.call("GET", "/api/v1/logs", "", 200), "of the office"); try++ {
		if try > 200 {
			t.Fatal("nothing received")
		}
		if to, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			fmt.Fprint(to, "<30>Dec 23 10:00:00 Mine app: of Lviv\n<30>Dec 23 10:00:00 Other app: of the office\n")
			to.Close()
		}
		time.Sleep(20 * time.Millisecond)
	}
	b = c.call("GET", "/api/v1/logs", "", 200)
	hidden("logs", b)
	if !strings.Contains(b, "of Lviv") || strings.Contains(b, "of the office") {
		t.Error(b)
	}
	if b = c.call("GET", "/api/v1/logs?device="+other, "", 200); !strings.Contains(b, `"entries":[]`) {
		t.Error(b)
	}
	if b = anna.call("GET", "/api/v1/logs?q=office&level=&since=2020-01-01T00:00:00Z", "", 200); !strings.Contains(b, "of the office") {
		t.Error(b)
	}
	anna.call("GET", "/api/v1/logs?until=now", "", 400)
	today := time.Now().Format("2006-01-02")
	days := "?from=" + today + "&to=" + today
	b = c.call("GET", "/api/v1/reports"+days, "", 200)
	hidden("a report", b)
	if !strings.Contains(b, "Mine") {
		t.Error(b)
	}
	hidden("a report file", c.call("GET", "/api/v1/reports/file"+days+"&site=Lviv", "", 200))
	c.call("GET", "/api/v1/reports"+days+"&site=Office", "", 404)
	if b = anna.call("GET", "/api/v1/reports"+days+"&site=Office&site=", "", 200); !strings.Contains(b, "Nowhere") || strings.Contains(b, "Mine") {
		t.Error(b)
	}
	anna.call("GET", "/api/v1/reports?from=x", "", 400)
	var rule struct{ ID string }
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/policy/rules", `{"kind":"backup","days":7}`, 200)), &rule)
	anna.call("POST", "/api/v1/policy/rules", `{"kind":"backup","days":3,"sites":["Office"]}`, 200)
	anna.call("POST", "/api/v1/policy/rules", `{"kind":"backup","days":3,"sites":["Office","Lviv"]}`, 200)
	anna.call("POST", "/api/v1/policy/rules", `{"kind":"backup"}`, 400)
	anna.call("POST", "/api/v1/policy/rules", `{"id":"x","kind":"backup","days":1}`, 404)
	anna.call("PUT", "/api/v1/policy/rules/"+rule.ID+"/except", `{"device":"`+other+`","on":true,"note":"Secret reason"}`, 204)
	anna.call("PUT", "/api/v1/policy/rules/"+rule.ID+"/except", `{"device":"x","on":true,"note":"y"}`, 404)
	anna.call("PUT", "/api/v1/policy/rules/"+rule.ID+"/except", `{"device":"`+other+`","on":true}`, 400)
	b = c.call("GET", "/api/v1/policy", "", 200)
	hidden("the policy", b)
	if strings.Count(b, `"title"`) != 2 || strings.Contains(b, "Secret reason") || strings.Contains(b, "Office") || !strings.Contains(b, "There is no backup") {
		t.Error(b)
	}
	b = c.call("GET", "/api/v1/policy/file?site=Lviv", "", 200)
	hidden("the policy file", b)
	if !strings.Contains(b, "Mine") || strings.Contains(b, "Secret reason") {
		t.Error(b)
	}
	c.call("GET", "/api/v1/policy?site=Office", "", 404)
	hidden("the policy in a report", c.call("GET", "/api/v1/reports"+days, "", 200))
	c.call("POST", "/api/v1/policy/rules", `{"kind":"backup","days":7}`, 403)
	c.call("PUT", "/api/v1/policy/rules/"+rule.ID+"/except", `{"device":"`+other+`","on":false}`, 403)
	c.call("DELETE", "/api/v1/policy/rules/"+rule.ID, "", 403)
	anna.call("DELETE", "/api/v1/policy/rules/"+rule.ID, "", 204)
	anna.call("DELETE", "/api/v1/policy/rules/"+rule.ID, "", 404)
	c.call("GET", "/api/v1/reports/plans", "", 403)
	anna.call("GET", "/api/v1/reports/plans", "", 200)
	anna.call("POST", "/api/v1/reports/plans", `{"name":"Weekly","every":"week","hour":8,"channel":"none"}`, 400)
	anna.call("POST", "/api/v1/reports/plans/x/send", "", 404)
	anna.call("DELETE", "/api/v1/reports/plans/x", "", 404)
	hidden("who sent logs", c.call("GET", "/api/v1/logs/state", "", 200))
	c.call("GET", "/api/v1/logs/receiver", "", 403)
	c.call("PUT", "/api/v1/logs/receiver", `{"on":true}`, 403)
	anna.call("PUT", "/api/v1/logs/receiver", `{"on":false,"port":0,"days":1,"mb":50}`, 400)
	anna.call("PUT", "/api/v1/logs/receiver", `{"on":false,"port":5514,"days":1,"mb":50}`, 204)
	var watch struct{ ID string }
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/logs/watches", `{"name":"Logins","text":"login failure","quiet":30}`, 200)), &watch)
	c.call("GET", "/api/v1/logs/watches", "", 403)
	if got := anna.call("POST", "/api/v1/logs/watches/try", `{"text":"login failure","count":3,"within":10,"quiet":30}`, 200); !strings.Contains(got, `"matches":0`) || !strings.Contains(got, `"entries":[]`) {
		t.Error(got)
	}
	anna.call("POST", "/api/v1/logs/watches/try", `{"quiet":30}`, 400)
	c.call("POST", "/api/v1/logs/watches/try", `{"text":"x","quiet":30}`, 403)
	if got := anna.call("GET", "/api/v1/alerts/channels", "", 200); strings.Contains(got, `"desktop"`) {
		t.Error("a server offers notifications of the system")
	}
	anna.call("DELETE", "/api/v1/logs/watches/"+watch.ID, "", 204)
	anna.call("DELETE", "/api/v1/logs/watches/"+watch.ID, "", 404)
	hidden("vulnerabilities", c.call("GET", "/api/v1/vulnerabilities", "", 200))
	c.call("PUT", "/api/v1/vulnerabilities/schedule", `{"on":false}`, 403)
	c.call("PUT", "/api/v1/vulnerabilities/CVE-2026-86060/accepted", `{"on":true}`, 403)
	c.call("PUT", "/api/v1/vulnerabilities/CVE-2026-86060/accepted", `{"on":true,"device":"`+other+`"}`, 404)
	anna.call("PUT", "/api/v1/vulnerabilities/CVE-2026-86060/accepted", `{"on":true}`, 404) // no list yet
	anna.call("PUT", "/api/v1/vulnerabilities/schedule", `{"on":false}`, 204)
	anna.call("PUT", "/api/v1/updates/schedule", `{"every":0}`, 204)
	hidden("open services", c.call("GET", "/api/v1/exposure", "", 200))
	if b = c.call("GET", "/api/v1/exposure?device="+other, "", 200); !strings.Contains(b, `"devices":[]`) {
		t.Error(b)
	}
	c.call("POST", "/api/v1/exposure/check", `{"devices":["`+other+`"]}`, 404)
	c.call("POST", "/api/v1/exposure/check", `{}`, 202)
	c.call("PUT", "/api/v1/exposure/ssh/accepted", `{"on":true,"reach":"internet"}`, 403)
	c.call("PUT", "/api/v1/exposure/ssh/accepted", `{"on":true,"reach":"internet","device":"`+other+`"}`, 404)
	anna.call("PUT", "/api/v1/exposure/ssh/accepted", `{"on":true,"reach":"internet"}`, 404) // nobody told yet
	anna.call("PUT", "/api/v1/exposure/ssh/accepted", `{"on":true,"reach":"moon"}`, 400)
	anna.call("PUT", "/api/v1/windows/"+made.ID, `{"name":"","days":[6],"from":"01:00","to":"05:00"}`, 400)
	anna.call("DELETE", "/api/v1/windows/"+made.ID, "", 204)
	anna.call("DELETE", "/api/v1/windows/"+made.ID, "", 404)

	hidden("alerts", c.call("GET", "/api/v1/alerts", "", 200))
}

func TestLiveChannel(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	mine, _ := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "a.lan", Name: "A", Site: "Lviv"})
	other, _ := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "b.lan", Name: "B", Site: "Office"})
	c := s.member(users.User{Name: "Vera", Role: viewer, Limited: true, Sites: []string{"Lviv"}})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, c.url+"/api/v1/ws", &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	var e monitor.Event
	if err := wsjson.Read(ctx, ws, &e); err != nil || e.Type != "tick" {
		t.Fatal(e, err)
	}
	for _, id := range []string{other.ID, mine.ID} {
		s.s.opt.Monitor.Hub().Publish(monitor.Event{Type: "device", DeviceID: id})
	}
	for e.Type != "device" {
		if err := wsjson.Read(ctx, ws, &e); err != nil {
			t.Fatal(err)
		}
	}
	if e.DeviceID != mine.ID {
		t.Error("told of a device of another site")
	}
	// Switched off: what is open ends too.
	for _, u := range s.s.opt.Users.List() {
		if u.Name == "Vera" {
			u.Off = true
			if _, err := s.s.opt.Users.Update(u.ID, u); err != nil {
				t.Fatal(err)
			}
		}
	}
	for err == nil {
		err = wsjson.Read(ctx, ws, &e)
	}
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Error(err)
	}
	c.call("GET", "/api/v1/devices", "", 401)
}

// A client that wants the connection closed gets the refusal, not a broken connection.
func TestRefusalArrives(t *testing.T) {
	s := newSite(t)
	for range 300 {
		conn, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, "POST /api/v1/jobs HTTP/1.1\r\nHost: x\r\nConnection: close\r\nContent-Length: 2\r\n\r\n")
		io.WriteString(conn, "{}")
		b, err := io.ReadAll(conn)
		conn.Close()
		if err != nil || !strings.HasPrefix(string(b), "HTTP/1.1 401") {
			t.Fatalf("%v %q", err, b)
		}
	}
}

// The window, and a tab opened by a click on a notification, begin on the page that is wanted.
func TestAuthLink(t *testing.T) {
	s := New(Options{Mode: ModeDesktop, Token: "tok"})
	for to, want := range map[string]string{
		"":                       "/",
		"&to=/devices/ab12_x-1":  "/devices/ab12_x-1",
		"&to=/found":             "/found",
		"&to=//evil.example":     "/",
		"&to=/%5Cevil.example":   "/",
		"&to=https://evil.test/": "/",
		"&to=/a/../api":          "/",
	} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/auth?token=tok"+to, nil))
		if got := w.Header().Get("Location"); w.Code != 303 || got != want {
			t.Errorf("%s: %d %s", to, w.Code, got)
		}
	}
}
