package inventory

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (s *Store) must(t *testing.T, f Field) Field {
	t.Helper()
	f, err := s.SaveField(f)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFieldValues(t *testing.T) {
	for _, tc := range []struct{ kind, in, out string }{
		{"text", "  a\tb\n", "a b"}, {"text", strings.Repeat("x", 501), "!"},
		{"number", "3,50", "3.50"}, {"number", "+7", "7"}, {"number", "-0.5", "-0.5"}, {"number", "1e5", "!"}, {"number", "NaN", "!"}, {"number", "1,000.5", "!"},
		{"date", "2027-02-28", "2027-02-28"}, {"date", "1.2.2027", "2027-02-01"}, {"date", "31.12.2026", "2026-12-31"}, {"date", "2027-02-29", "!"}, {"date", "12/31/2026", "!"},
		{"choice", "GOLD", "Gold"}, {"choice", "tin", "!"},
		{"yes", "TRUE", "yes"}, {"yes", "0", "no"}, {"yes", "maybe", "!"},
		{"link", "https://wiki.example/x?a=1", "https://wiki.example/x?a=1"}, {"link", "javascript:alert(1)", "!"}, {"link", "javascript://x/%0aalert(1)", "!"}, {"link", "ftp://x/y", "!"}, {"link", "wiki.example", "!"}, {"link", "https:///x", "!"},
		{"number", " ", ""}, {"link", "", ""},
	} {
		got, err := Field{Name: "F", Type: tc.kind, Options: []string{"Gold", "Silver"}}.clean(tc.in)
		if err != nil {
			if got = "!"; !strings.HasPrefix(err.Error(), "F: ") {
				t.Error(err)
			}
		}
		if got != tc.out {
			t.Errorf("%s %q: %q, want %q", tc.kind, tc.in, got, tc.out)
		}
	}
}

func TestFieldsAreChecked(t *testing.T) {
	s, _ := newStore(t)
	f := s.must(t, Field{Name: "  Contract   no ", Type: "text", Options: []string{"dropped"}, Column: true})
	if f.Name != "Contract no" || f.Options != nil || f.ID == "" || !f.Column {
		t.Errorf("%+v", f)
	}
	c := s.must(t, Field{Name: "Plan", Type: "choice", Options: []string{" Gold ", "", "gold", "Silver"}})
	if !slices.Equal(c.Options, []string{"Gold", "Silver"}) {
		t.Errorf("%q", c.Options)
	}
	for why, bad := range map[string]Field{
		"give the field a name":           {Type: "text"},
		"longer than 40":                  {Name: strings.Repeat("y", 41), Type: "text"},
		"braces":                          {Name: "a}}b", Type: "text"},
		"already; choose":                 {Name: "GROUP", Type: "text"},
		"has “serial” already":            {Name: "serial", Type: "text"},
		"has “API over tls” already":      {Name: "API over tls", Type: "text"}, // a setting of a driver
		"a field “contract NO” already":   {Name: "contract NO", Type: "text"},
		"what there is to choose from":    {Name: "Z", Type: "choice", Options: []string{" "}},
		"choose what kind":                {Name: "Z", Type: "colour"},
		"there is no such field any more": {ID: "gone", Name: "Z", Type: "text"},
	} {
		if _, err := s.SaveField(bad); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", why, err)
		}
	}
	if len(s.Fields()) != 2 {
		t.Errorf("%+v", s.Fields())
	}
	if _, err := s.SaveField(Field{ID: f.ID, Name: "CONTRACT NO", Type: "text"}); err != nil {
		t.Error("its own name:", err)
	}
	for len(s.Fields()) < maxFields {
		s.must(t, Field{Name: fmt.Sprint("No ", len(s.Fields())), Type: "text"})
	}
	if _, err := s.SaveField(Field{Name: "One more", Type: "text"}); err == nil {
		t.Error("too many")
	}
}

func TestFieldsOfDevices(t *testing.T) {
	s, dir := newStore(t)
	text, num := s.must(t, Field{Name: "Contract", Type: "text"}), s.must(t, Field{Name: "Height", Type: "number"})
	a, err := s.Create(Input{Driver: "two", Host: "10.0.0.1", Name: "A", Site: "Kyiv", Group: " Roof ", Fields: map[string]string{text.ID: "12", num.ID: "3,5"}})
	if err != nil || a.Group != "Roof" || a.Fields[num.ID] != "3.5" || a.Public().Group != "Roof" || a.Public().Fields[text.ID] != "12" {
		t.Fatalf("%+v %v", a, err)
	}
	b, _ := s.Create(Input{Driver: "two", Host: "10.0.0.2", Name: "B", Fields: map[string]string{text.ID: "x-7"}})
	if _, err := s.Create(Input{Driver: "two", Host: "10.0.0.3", Fields: map[string]string{"gone": "1"}}); err != ErrNoField {
		t.Error(err)
	}
	if _, err := s.Create(Input{Driver: "two", Host: "10.0.0.3", Fields: map[string]string{num.ID: "tall"}}); err == nil || len(s.List()) != 2 {
		t.Error("a device with a bad value", err)
	}

	// What an update does not name stays.
	a, err = s.Update(a.ID, Input{Driver: "two", Host: "10.0.0.1", Name: "A", Group: "Cellar", Fields: map[string]string{num.ID: ""}})
	if err != nil || !maps.Equal(a.Fields, map[string]string{text.ID: "12"}) || a.Group != "Cellar" {
		t.Errorf("%+v %v", a, err)
	}

	// Many at once: all or none.
	roof := "Roof"
	if _, err := s.Label(Labels{IDs: []string{a.ID, b.ID}, Group: &roof, Fields: map[string]string{num.ID: "x"}}); err == nil {
		t.Error("a bad value for many")
	}
	if d, _ := s.Get(a.ID); d.Group != "Cellar" {
		t.Error("half of a refused change was kept")
	}
	list, err := s.Label(Labels{IDs: []string{a.ID, b.ID}, Group: &roof, Fields: map[string]string{num.ID: "10", text.ID: ""}})
	if err != nil || list[0].Group != "Roof" || list[1].Group != "Roof" || !maps.Equal(list[1].Fields, map[string]string{num.ID: "10"}) {
		t.Errorf("%+v %v", list, err)
	}
	if list, _ = s.Label(Labels{IDs: []string{a.ID}, AddTags: []string{"x"}}); list[0].Group != "Roof" || list[0].Fields[num.ID] != "10" {
		t.Errorf("only a tag was asked for: %+v", list[0])
	}
	if list[0].UpdatedAt != a.UpdatedAt {
		t.Error("a label must not make the session reconnect")
	}
	if use := s.FieldUse(); use[num.ID] != 2 || use[text.ID] != 0 {
		t.Error(use)
	}

	// A changed field: the values go with it, or it does not change.
	s.Label(Labels{IDs: []string{a.ID}, Fields: map[string]string{text.ID: "gold"}})
	s.Label(Labels{IDs: []string{b.ID}, Fields: map[string]string{text.ID: "tin"}})
	_, err = s.SaveField(Field{ID: text.ID, Name: "Contract", Type: "choice", Options: []string{"Gold"}})
	if err == nil || err.Error() != "the value on B does not fit: Contract: “tin” is not one of Gold" {
		t.Error(err)
	}
	_, err = s.SaveField(Field{ID: text.ID, Name: "Contract", Type: "number"})
	if err == nil || !strings.HasPrefix(err.Error(), "the values on 2 devices do not fit. The first is on A: ") {
		t.Error(err)
	}
	if d, _ := s.Get(a.ID); d.Fields[text.ID] != "gold" || s.Fields()[0].Type != "text" {
		t.Error("a refused change left something behind")
	}
	s.must(t, Field{ID: text.ID, Name: "Plan", Type: "choice", Options: []string{"Gold", "Tin"}})
	if d, _ := s.Get(b.ID); d.Fields[text.ID] != "Tin" {
		t.Errorf("%+v", d.Fields)
	}

	if err := s.OrderFields([]string{num.ID}); err != nil || s.Fields()[0].ID != num.ID {
		t.Error(err, s.Fields())
	}
	if f, err := s.DeleteField(num.ID); err != nil || f.Name != "Height" {
		t.Error(f, err)
	}
	if _, err := s.DeleteField(num.ID); err != ErrNoField {
		t.Error(err)
	}
	if d, _ := s.Get(a.ID); len(d.Fields) != 1 {
		t.Errorf("a value without its field: %+v", d.Fields)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "devices.json")); strings.Contains(string(b), num.ID) {
		t.Error("the file still has the removed field")
	}

	// It is there after a restart.
	again, err := Open(dir, s.box)
	if err != nil || len(again.Fields()) != 1 || again.Fields()[0].Name != "Plan" {
		t.Fatal(err, again.Fields())
	}
	if d, _ := again.Get(a.ID); d.Group != "Roof" || d.Fields[text.ID] != "Gold" {
		t.Errorf("%+v", d)
	}
}

func TestImportFields(t *testing.T) {
	s, _ := newStore(t)
	until, plan := s.must(t, Field{Name: "Paid until", Type: "date"}), s.must(t, Field{Name: "Plan", Type: "choice", Options: []string{"Gold", "Tin"}})
	old, _ := s.Create(Input{Driver: "two", Host: "10.0.0.1", Site: "Kyiv", Group: "Roof", Fields: map[string]string{until.ID: "2026-01-01", plan.ID: "Tin"}})
	res, err := s.Import("Address;Group;PAID UNTIL;Model\n10.0.0.1;;31.12.2027;x\n10.0.0.2;Cellar;;x\n10.0.0.3;;soon;x\n", ImportOptions{Driver: "two", Update: true})
	if err != nil || !slices.Equal(res.Ignored, []string{"Model"}) {
		t.Fatal(err, res.Ignored)
	}
	if d, _ := s.Get(old.ID); d.Group != "" || d.Site != "Kyiv" || !maps.Equal(d.Fields, map[string]string{until.ID: "2027-12-31", plan.ID: "Tin"}) {
		t.Errorf("%+v", d)
	}
	if d, _ := s.Get(res.Rows[1].ID); d.Group != "Cellar" || len(d.Fields) != 0 {
		t.Errorf("%+v", d)
	}
	if r := res.Rows[2]; r.Action != "error" || r.Error != "Paid until: “soon” is not a date like 2027-01-31" {
		t.Errorf("%+v", r)
	}
	// A column without the group leaves it, an empty cell takes a value away.
	if _, err := s.Import("Address,Plan\n10.0.0.2,gold\n10.0.0.1,\n", ImportOptions{Driver: "two", Update: true}); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Get(res.Rows[1].ID); d.Group != "Cellar" || d.Fields[plan.ID] != "Gold" {
		t.Errorf("%+v", d)
	}
	if d, _ := s.Get(old.ID); d.Fields[plan.ID] != "" || d.Fields[until.ID] == "" {
		t.Errorf("%+v", d)
	}
}

func TestFill(t *testing.T) {
	s, _ := newStore(t)
	f := s.must(t, Field{Name: "VLAN of guests", Type: "number"})
	d := Device{Name: "R1", Group: "Roof", Fields: map[string]string{f.ID: "40"}}
	x := s.Filler()
	if got, err := x.Fill(d, "{{NAME}} {{ group }} {{vlan OF guests}} {x}", nil); err != nil || got != "R1 Roof 40 {x}" {
		t.Error(got, err)
	}
	if err := x.Check("{{Vlan of guests}} {{host}}"); err != nil {
		t.Error(err)
	}
	if err := x.Check("{{vlan}}"); err == nil || err.Error() != "there is no field {{vlan}}; use {{name}}, {{site}}, {{group}}, {{host}} or {{VLAN of guests}}" {
		t.Error(err)
	}
	if _, err := x.Fill(Device{}, "{{VLAN of guests}}", nil); err == nil || !strings.HasPrefix(err.Error(), "the device has no VLAN of guests") {
		t.Error(err)
	}
	// The field went after the text was written: nothing may be sent.
	s.DeleteField(f.ID)
	if _, err := s.Filler().Fill(d, "vlan {{VLAN of guests}}", nil); err == nil {
		t.Error("a field that is gone")
	}
}

func TestAt(t *testing.T) {
	d := Device{Site: "Kyiv", Group: "Roof"}
	for _, tc := range []struct {
		sites  []string
		groups []Group
		want   bool
	}{
		{nil, nil, false}, {[]string{"Kyiv"}, nil, true}, {nil, []Group{{"Kyiv", "Roof"}}, true},
		{nil, []Group{{"Lviv", "Roof"}}, false}, {[]string{"Lviv"}, []Group{{"Kyiv", "Roof"}}, true},
	} {
		if d.At(tc.sites, tc.groups) != tc.want {
			t.Error(tc)
		}
	}
	if (Device{Site: "Kyiv"}).At(nil, []Group{{"Kyiv", ""}}) {
		t.Error("no group is not a group")
	}
}

func TestFieldNotWritten(t *testing.T) {
	s, _ := newStore(t)
	f := s.must(t, Field{Name: "Plan", Type: "text"})
	path := s.path
	s.path = filepath.Join(path, "nowhere") // a folder that cannot be
	if _, err := s.SaveField(Field{ID: f.ID, Name: "Other", Type: "text"}); err == nil {
		t.Fatal("it was written")
	}
	if _, err := s.DeleteField(f.ID); err == nil || len(s.Fields()) != 1 || s.Fields()[0].Name != "Plan" {
		t.Errorf("what the file does not have is used: %v %+v", err, s.Fields())
	}
}
