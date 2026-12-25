package policy

import (
	"errors"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/backups"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/vulns"
)

func init() { driver.Register(plain{}) }

type plain struct{ driver.Driver }

func (plain) Info() driver.Info { return driver.Info{ID: "plain", Name: "Plain"} }

// The parts of the app, which say what the test wants.
type (
	seen    map[string]model.Snapshot
	open    struct{ o exposure.Overview }
	weak    struct{ o vulns.Overview }
	upd     struct{ o updates.Overview }
	backs   struct{ o backups.Overview }
	compare struct{ o templates.Overview }
)

func (x seen) Last(id string) model.Snapshot                           { return x[id] }
func (x *open) Overview(func(inventory.Device) bool) exposure.Overview { return x.o }
func (x *weak) Overview(func(inventory.Device) bool) vulns.Overview    { return x.o }
func (x *upd) Overview() updates.Overview                              { return x.o }
func (x *backs) Overview() backups.Overview                            { return x.o }
func (x *compare) Overview() templates.Overview                        { return x.o }

type rig struct {
	*Keeper
	t    *testing.T
	dir  string
	last seen
	open *open
	weak *weak
	upd  *upd
	back *backs
	cmp  *compare
}

var now = time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)

func ago(days int) time.Time { return now.AddDate(0, 0, -days) }

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), last: seen{}, open: &open{}, weak: &weak{}, upd: &upd{}, back: &backs{}, cmp: &compare{}}
	box, err := secrets.Open(r.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(r.dir, box)
	if err != nil {
		t.Fatal(err)
	}
	r.reopen(store)
	return r
}

func (r *rig) reopen(store *inventory.Store) {
	r.t.Helper()
	k, err := New(r.dir, Deps{Store: store, Monitor: r.last, Exposure: r.open, Vulns: r.weak, Updates: r.upd, Backups: r.back, Templates: r.cmp})
	if err != nil {
		r.t.Fatal(err)
	}
	k.now = func() time.Time { return now }
	r.Keeper = k
}

func (r *rig) device(name, site string) inventory.Device {
	r.t.Helper()
	d, err := r.Store.Create(inventory.Input{Driver: "plain", Host: name + ".lan", Name: name, Site: site})
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

func (r *rig) rule(x Rule) Rule {
	r.t.Helper()
	x, err := r.Save(x)
	if err != nil {
		r.t.Fatal(err)
	}
	return x
}

// one gives how the only rule stands on the only device.
func (r *rig) one() (string, string) {
	r.t.Helper()
	d := r.Make(Query{}).Devices[0]
	if len(d.Results) == 0 {
		return d.State, ""
	}
	return d.Results[0].State, d.Results[0].Text
}

func (r *rig) want(what, state, text string) {
	r.t.Helper()
	if s, x := r.one(); s != state || !strings.Contains(x, text) {
		r.t.Errorf("%s: %s %q, not %s %q", what, s, x, state, text)
	}
}

func TestServices(t *testing.T) {
	r := newRig(t)
	d := r.device("Shop", "")
	x := r.rule(Rule{Kind: Service, Services: []string{"telnet", "snmp"}, Reach: Off})
	r.want("never read", Unknown, "not read yet")
	r.open.o.Devices = []exposure.Row{{ID: d.ID, Reason: "It has no such list"}}
	r.want("cannot be read", Unknown, "no such list")
	row := &r.open.o.Devices[0]
	*row = exposure.Row{ID: d.ID, At: ago(1), Looked: []string{"snmp", "telnet"}}
	set := func(s ...model.Service) {
		row.Services = nil
		for _, v := range s {
			row.Services = append(row.Services, exposure.Finding{Service: v})
		}
	}
	r.want("both off", Kept, "")
	set(model.Service{ID: "telnet", Reach: model.ReachInside, Unsure: true}, model.Service{ID: "ssh", Reach: model.ReachInternet})
	r.want("on, though perhaps not reached", Broken, "Telnet is on, and can be reached from inside the network")
	set(model.Service{ID: "telnet", Reach: model.ReachSome}, model.Service{ID: "snmp", Reach: model.ReachSome})
	r.want("two alike", Broken, "Telnet and SNMP are on, and can be reached from some addresses on the internet")
	row.Looked = nil
	set()
	r.want("read by an older version", Unknown, "read again soon")
	row.Looked = []string{"snmp"}
	r.want("it does not know Telnet", Unknown, "does not tell about Telnet")
	set(model.Service{ID: "snmp", Reach: model.ReachInside})
	row.Looked = []string{"snmp"}
	r.want("one broken is enough", Broken, "SNMP")

	x.Reach = model.ReachInside
	r.rule(x)
	row.Looked = []string{"snmp", "telnet"}
	r.want("only inside", Kept, "")
	set(model.Service{ID: "snmp", Reach: model.ReachInside}, model.Service{ID: "snmp", Reach: model.ReachInternet})
	r.want("the widest counts", Broken, "SNMP can be reached from the whole internet")
	set(model.Service{ID: "snmp", Reach: model.ReachInternet, Unsure: true})
	r.want("the firewall is not clear", Unknown, "Perhaps SNMP")
	set(model.Service{ID: "snmp", Reach: model.ReachOutside})
	r.want("the net of the provider is not inside", Broken, "provider")

	x.Reach = model.ReachSome
	r.rule(x)
	r.want("not for the whole internet", Kept, "")
	row.At = ago(30)
	r.want("read long ago", Unknown, "last read on 24 Nov 2026")
	set(model.Service{ID: "snmp", Reach: model.ReachInternet})
	r.want("read long ago, and broken then", Broken, "SNMP")
}

func TestBackupUpdateVersion(t *testing.T) {
	r := newRig(t)
	d := r.device("Shop", "")
	x := r.rule(Rule{Kind: Backup, Days: 7})
	r.want("no backups for it", Unknown, "cannot be backed up")
	r.back.o.Devices = []backups.DeviceState{{ID: d.ID}}
	r.want("none", Broken, "There is no backup")
	r.back.o.Devices[0].LastOK = ago(8)
	r.want("old", Broken, "16 Dec 2026")
	r.back.o.Devices[0].LastOK = ago(6)
	r.want("new", Kept, "")

	x.Kind, x.Days = Update, 30
	r.rule(x)
	r.want("not known", Unknown, "not known")
	r.upd.o.Devices = []updates.Row{{ID: d.ID, State: updates.Unchecked}}
	u := &r.upd.o.Devices[0]
	r.want("not looked for", Unknown, "not looked for yet")
	*u = updates.Row{ID: d.ID, State: updates.Current, Installed: "7.16", Latest: "7.16", Checked: ago(1)}
	r.want("current", Kept, "")
	u.Checked = ago(20)
	r.want("looked for long ago", Unknown, "last looked for")
	*u = updates.Row{ID: d.ID, State: updates.Available, Installed: "7.16", Latest: "7.17", Checked: ago(1), Since: ago(10)}
	r.want("there is still time", Kept, "")
	u.Since = ago(31)
	r.want("too late", Broken, "Runs 7.16, though 7.17 is out, known since 23 Nov 2026")
	u.State = updates.Checking
	r.want("the same while it is checked again", Broken, "7.17")

	r.rule(Rule{ID: x.ID, Kind: Version, Version: " 7.16.2 ", Drivers: []string{"plain"}})
	r.want("from the updates", Broken, "Runs 7.16")
	r.last[d.ID] = model.Snapshot{Facts: &model.Facts{Firmware: "7.16.2 (stable)"}}
	r.want("the version itself", Kept, "")
	r.last[d.ID] = model.Snapshot{Facts: &model.Facts{Firmware: "7.9"}}
	r.want("numbers, not letters", Broken, "Runs 7.9")
	delete(r.last, d.ID)
	r.upd.o.Devices = nil
	r.want("never told", Unknown, "has not told")
}

func TestWeaknessAndTemplates(t *testing.T) {
	r := newRig(t)
	d := r.device("Shop", "")
	x := r.rule(Rule{Kind: Weakness, Score: 7})
	r.want("nothing known", Unknown, "Nothing is known")
	r.weak.o = vulns.Overview{Devices: []vulns.Row{{ID: d.ID, Set: "a"}}, Sources: []vulns.Source{{Fetched: ago(1)}},
		Sets:  map[string]*vulns.Set{"a": {Version: "7.1", Hits: []vulns.Hit{{ID: "CVE-1"}, {ID: "CVE-2"}, {ID: "CVE-3"}, {ID: "CVE-4"}}}},
		Vulns: map[string]vulns.Vuln{"CVE-1": {Score: 5, Exploited: "2026-01-01"}, "CVE-2": {Score: 9.8}, "CVE-3": {Score: 6.9}, "CVE-4": {}}}
	r.want("two of four", Broken, "Firmware 7.1 has CVE-1 and 1 more, 1 used in attacks")
	r.weak.o.Accepted = []vulns.Accepted{{ID: "CVE-1"}, {ID: "CVE-2", Device: "other"}}
	r.want("one set aside", Broken, "Firmware 7.1 has CVE-2")
	r.weak.o.Accepted[1].Device = d.ID
	r.want("both set aside", Kept, "")
	r.weak.o.Sources[0].Fetched = ago(40)
	r.want("an old list", Unknown, "list of vulnerabilities")

	r.rule(Rule{ID: x.ID, Kind: Template})
	r.want("no template", Unknown, "No watched template")
	row := func(name string, watch bool, t templates.Row) templates.Summary {
		t.ID = d.ID
		return templates.Summary{Name: name, Watch: watch, Devices: []templates.Row{t}}
	}
	r.cmp.o.Templates = []templates.Summary{row("Not watched", false, templates.Row{State: templates.Drift, Checked: ago(1), Count: 3})}
	r.want("not a watched one", Unknown, "No watched template")
	r.cmp.o.Templates = append(r.cmp.o.Templates, row("Base", true, templates.Row{State: templates.Match, Checked: ago(1)}))
	r.want("matches", Kept, "")
	r.cmp.o.Templates = append(r.cmp.o.Templates, row("Wi-Fi", true, templates.Row{State: templates.Match, Checked: ago(1), Skipped: 2}))
	r.want("not all compared", Unknown, "A part of Wi-Fi")
	r.cmp.o.Templates = append(r.cmp.o.Templates, row("NTP", true, templates.Row{State: templates.Drift, Checked: ago(1), Count: 1}))
	r.want("differs", Broken, "Differs from NTP")
}

func TestReport(t *testing.T) {
	r := newRig(t)
	a, b, c := r.device("Shop 2", "Lviv"), r.device("Shop 10", "Lviv"), r.device("Office", "Kyiv")
	r.device("Lonely", "")
	r.back.o.Devices = []backups.DeviceState{{ID: a.ID}, {ID: b.ID}, {ID: c.ID, LastOK: ago(1)}}
	lviv := r.rule(Rule{Kind: Backup, Days: 7, Sites: []string{"Lviv", "Kyiv"}})
	r.rule(Rule{Kind: Backup, Days: 30, Sites: []string{"Kyiv"}})
	names := func(p *Report) string {
		var out []string
		for _, d := range p.Devices {
			out = append(out, d.Name+" "+d.State)
		}
		return strings.Join(out, ", ")
	}
	p := r.Make(Query{})
	if got := names(p); got != "Shop 2 broken, Shop 10 broken, Office kept, Lonely none" {
		t.Error(got)
	}
	if p.Count != (Count{Kept: 1, Broken: 2, None: 1}) || p.Rules[0].Count != (Count{Kept: 1, Broken: 2}) || p.Rules[1].Count != (Count{Kept: 1}) {
		t.Errorf("%+v %+v", p.Count, p.Rules)
	}

	if _, err := r.Except(lviv.ID, Exception{Device: a.ID}, true); err == nil {
		t.Error("an exception without a reason")
	}
	if _, err := r.Except(lviv.ID, Exception{Device: a.ID, Note: "Being replaced", By: "Anna"}, true); err != nil {
		t.Fatal(err)
	}
	r.reopen(r.Store) // it is in the file
	p = r.Make(Query{Sites: []string{"Lviv"}})
	if got := names(p); got != "Shop 10 broken, Shop 2 kept" {
		t.Error(got)
	}
	if x := p.Excused(); len(x) != 1 || x[0].Results[0].Except.Note != "Being replaced" || p.Rules[0].Count != (Count{Broken: 1, Excepted: 1}) {
		t.Errorf("%+v %+v", x, p.Rules[0].Count)
	}
	// Who sees Kyiv only learns nothing of Lviv.
	p = r.Make(Query{Sees: func(s string) bool { return s == "Kyiv" }})
	if names(p) != "Office kept" || len(p.Rules) != 2 || strings.Join(p.Rules[0].Sites, "") != "Kyiv" || len(p.Rules[0].Except) != 0 {
		t.Errorf("%s %+v", names(p), p.Rules)
	}

	// A change of the rule leaves its exceptions; a removed device takes them along.
	lviv.Days, lviv.Except = 3, nil
	if x := r.rule(lviv); len(x.Except) != 1 {
		t.Errorf("%+v", x)
	}
	if _, err := r.Store.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	r.rule(lviv)
	if x := r.Make(Query{}).Rules[0]; len(x.Except) != 0 {
		t.Errorf("%+v", x)
	}
	if _, err := r.Remove(lviv.ID); err != nil || len(r.Make(Query{}).Rules) != 1 {
		t.Error(err)
	}
	if _, err := r.Remove(lviv.ID); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

func TestRules(t *testing.T) {
	r := newRig(t)
	for _, x := range []Rule{{}, {Kind: "x"}, {Kind: Service, Reach: Off}, {Kind: Service, Services: []string{"x"}, Reach: Off},
		{Kind: Service, Services: []string{"ssh"}, Reach: model.ReachInternet}, {Kind: Backup}, {Kind: Update, Days: 5000},
		{Kind: Version, Version: "7.1"}, {Kind: Version, Version: "new", Drivers: []string{"plain"}}, {Kind: Weakness}, {Kind: Weakness, Score: 11}} {
		if _, err := r.Save(x); err == nil {
			t.Errorf("accepted: %+v", x)
		}
	}
	for title, x := range map[string]Rule{
		"Telnet, FTP and SNMP: switched off":                         {Kind: Service, Services: []string{"telnet", "ftp", "snmp"}, Reach: Off, Days: 3},
		"Web pages without encryption: only from inside the network": {Kind: Service, Services: []string{"http"}, Reach: model.ReachInside},
		"A backup not older than a day":                              {Kind: Backup, Days: 1},
		"No vulnerabilities used in attacks or rated 7.5 or higher":  {Kind: Weakness, Score: 7.5},
	} {
		if x = r.rule(x); x.Title() != title || x.Kind == Service && x.Days != 0 {
			t.Errorf("%q %+v", x.Title(), x)
		}
	}
}
