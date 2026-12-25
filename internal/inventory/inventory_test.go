package inventory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/secrets"
)

type fake struct{ id, vendor, name string }

func (f fake) Info() driver.Info {
	return driver.Info{ID: f.id, Vendor: f.vendor, Name: f.name, Fields: []driver.Field{
		{Key: "username", Label: "Username", Type: "text", Default: "admin", Required: true},
		{Key: "password", Label: "Password", Type: "password", Secret: true, Required: f.id == "one"},
		{Key: "tls", Label: "API over TLS", Type: "bool", Default: false},
	}}
}
func (fake) Open(driver.Target) (driver.Session, error) { return nil, context.Canceled }

func init() {
	driver.Register(fake{"one", "Teltonika", "RutOS"})
	driver.Register(fake{"two", "MikroTik", "RouterOS"})
	driver.Register(fake{"wifi", "Ubiquiti", "UniFi"})
	driver.Register(fake{"wisp", "Ubiquiti", "UISP"})
}

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestImport(t *testing.T) {
	s, dir := newStore(t)
	first, err := s.Create(Input{Driver: "one", Host: "10.0.0.1", Name: "Office", Site: "Kyiv", Tags: []string{"core"}, Note: "keep",
		Secrets: map[string]string{"password": "old"}})
	if err != nil {
		t.Fatal(err)
	}
	// As Excel saves it here: a byte order mark, semicolons, a column of our export it cannot use.
	file := "\ufeffName;Address;Type;Site;Tags;Password;API over TLS;Model\r\n" +
		"Office 1;10.0.0.1;;Lviv;edge, Core, core;;;RUT\r\n" +
		"Warehouse;10.0.0.2:8729;mikrotik;'=Odesa;;p;w;yes;x\r\n" + // one field too many: the password is "p"
		"\"Shop; new\";10.0.0.3;MikroTik;;;\" s3cret \";yes;\r\n" +
		";;;;;;;\r\n" +
		"No password;10.0.0.4;one;;;;;\r\n" +
		"Twice;10.0.0.3;MikroTik;;;;;\r\n" +
		"Cisco;10.0.0.5;ios;;;;;\r\n" +
		"No address;;one;;;x;;\r\n"
	dry, err := s.Import(file, ImportOptions{Driver: "one", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.List()) != 1 {
		t.Fatal("a dry run changed the list")
	}
	var got []string
	for _, r := range dry.Rows {
		got = append(got, strings.TrimSuffix(r.Action+" "+r.Error, " "))
	}
	want := []string{"skip", `error API over TLS: "w" is neither yes nor no`, "add", "error Password is required",
		"error Same address as line 4", `error Unknown type "ios"`, "error No address"}
	if !slices.Equal(got, want) {
		t.Errorf("rows\n%q, want\n%q", got, want)
	}
	if !slices.Equal(dry.Ignored, []string{"Model"}) {
		t.Errorf("ignored %v", dry.Ignored)
	}

	res, err := s.Import(file, ImportOptions{Driver: "one", Update: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows[0].Action != "update" || res.Rows[0].ID != first.ID || res.Rows[2].ID == "" {
		t.Errorf("%+v", res.Rows)
	}
	d, _ := s.Get(first.ID)
	if d.Name != "Office 1" || d.Site != "Lviv" || !slices.Equal(d.Tags, []string{"edge", "Core"}) || d.Note != "keep" {
		t.Errorf("updated: %+v", d)
	}
	if tg, _ := s.Target(d); tg.Secrets["password"] != "old" {
		t.Error("an empty password in the file replaced the saved one")
	}
	d, _ = s.Get(res.Rows[2].ID)
	if tg, _ := s.Target(d); d.Name != "Shop; new" || d.Driver != "two" || tg.Secrets["password"] != " s3cret " || d.Config["tls"] != true {
		t.Errorf("added: %+v", d)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "devices.json")); strings.Contains(string(b), "s3cret") || !strings.Contains(string(b), "Shop; new") {
		t.Error("devices.json: the password is readable, or the device is missing")
	}

	for file, msg := range map[string]string{"": "empty", "10.0.0.1,admin,pw\n": "Address"} {
		if _, err := s.Import(file, ImportOptions{Driver: "one"}); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: %v", file, err)
		}
	}
}

func TestLabel(t *testing.T) {
	s, _ := newStore(t)
	a, _ := s.Create(Input{Driver: "two", Host: "10.0.0.1", Site: "Kyiv", Tags: []string{" core ", "Core", "", "a,b"}})
	b, _ := s.Create(Input{Driver: "two", Host: "10.0.0.2"})
	if !slices.Equal(a.Tags, []string{"core", "a b"}) {
		t.Errorf("tags %q", a.Tags)
	}
	list, err := s.Label(Labels{IDs: []string{a.ID, b.ID}, AddTags: []string{"edge", "CORE"}, RemoveTags: []string{"A B"}})
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	if !slices.Equal(list[0].Tags, []string{"core", "edge"}) || list[0].Site != "Kyiv" || !slices.Equal(list[1].Tags, []string{"edge", "CORE"}) {
		t.Errorf("%+v", list)
	}
	if list[0].UpdatedAt != a.UpdatedAt {
		t.Error("labels must not make the session reconnect")
	}
	none := ""
	if list, _ = s.Label(Labels{IDs: []string{a.ID}, Site: &none}); list[0].Site != "" || len(list[0].Tags) != 2 {
		t.Errorf("site cleared: %+v", list[0])
	}
	if _, err := s.Label(Labels{IDs: []string{a.ID, "nope"}, AddTags: []string{"x"}}); err != ErrNotFound {
		t.Error(err)
	}
	if d, _ := s.Get(a.ID); slices.Contains(d.Tags, "x") {
		t.Error("half of a failed change was kept")
	}
}

func TestFindDriver(t *testing.T) {
	for _, tc := range []struct{ text, was, id, err string }{
		{"mikrotik", "", "two", ""}, {"TWO", "", "two", ""}, {"MikroTik RouterOS", "", "two", ""},
		{"Ubiquiti UISP", "", "wisp", ""}, {"ubiquiti unifi", "wisp", "wifi", ""},
		{"Ubiquiti", "wisp", "wisp", ""}, {"Ubiquiti", "one", "", `type "Ubiquiti" can be Ubiquiti UniFi or Ubiquiti UISP`},
		{"Cisco", "", "", `unknown type "Cisco"`},
	} {
		id, err := findDriver(tc.text, tc.was)
		if got := errText(err); id != tc.id || got != tc.err {
			t.Errorf("%q, was %q: %q, %q", tc.text, tc.was, id, got)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
