package inventory

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParsePlace(t *testing.T) {
	for text, want := range map[string]string{
		"50.4501, 30.5234": "50.4501, 30.5234", "50.4501,30.5234": "50.4501, 30.5234", " 50.4501 30.5234 ": "50.4501, 30.5234",
		"50,4501; 30,5234": "50.4501, 30.5234", "50,4501 30,5234": "50.4501, 30.5234", "50,4501, 30,5234": "50.4501, 30.5234", "50.45°, 30.52°": "50.45, 30.52",
		"-33.85678901, +151": "-33.856789, 151", "0;0": "0, 0", "": "", "  ": "",
		"50": "!", "50,45,30,52": "!", "a, b": "!", "50.45, 30.52, 7": "!", "NaN, 1": "!", "1e1, 2": "!", "91, 181": "!", "120.5, 30.1": "!", "50, 200": "!", ";": "!",
	} {
		p, err := ParsePlace(text)
		got := "!"
		if err == nil {
			got = ""
			if p != nil {
				got = p.String()
			}
		}
		if got != want {
			t.Errorf("%q: %q %v, want %q", text, got, err, want)
		}
	}
	if _, err := ParsePlace("120.5, 30.1"); !strings.Contains(err.Error(), "comes first") {
		t.Error(err)
	}
}

func placed(d Device) string {
	if d.Place == nil {
		return ""
	}
	return d.Place.String()
}

func TestPlaces(t *testing.T) {
	s, dir := newStore(t)
	at := "50.1, 30.2"
	d, err := s.Create(Input{Driver: "two", Host: "a.lan", Site: "Office", Place: &at})
	if err != nil || placed(d) != at || d.Public().Place == nil {
		t.Fatalf("%+v %v", d, err)
	}
	bad := "north"
	if _, err := s.Update(d.ID, Input{Driver: "two", Host: "a.lan", Place: &bad}); err == nil {
		t.Error("a word is no place")
	}
	if d, err = s.Update(d.ID, Input{Driver: "two", Host: "a.lan", Site: "Office"}); err != nil || placed(d) != at {
		t.Errorf("not told is not changed: %+v %v", d, err)
	}
	was := d.UpdatedAt
	if d, err = s.PlaceDevice(d.ID, nil); err != nil || d.Place != nil || d.UpdatedAt != was {
		t.Errorf("%+v %v", d, err)
	}
	if _, err := s.PlaceDevice("x", nil); err == nil {
		t.Error("no such device")
	}
	for _, name := range []string{"", "Nowhere"} {
		if s.PlaceSite(name, &Place{1, 2}) == nil {
			t.Errorf("%q is no site", name)
		}
	}
	if err := s.PlaceSite("Office", &Place{1, 2}); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir, s.box)
	if err != nil || !reflect.DeepEqual(again.Places(), map[string]Place{"Office": {1, 2}}) {
		t.Fatalf("%v %v", again.Places(), err)
	}
	// Nobody is there for a while.
	lab := func(site string) {
		if _, err := s.Label(Labels{IDs: []string{d.ID}, Site: &site}); err != nil {
			t.Fatal(err)
		}
	}
	if lab("Else"); len(s.Places()) != 0 {
		t.Error(s.Places())
	}
	if lab("Office"); len(s.Places()) != 1 {
		t.Error(s.Places())
	}
	path := s.path
	s.path = filepath.Join(path, "nowhere")
	if s.PlaceSite("Office", nil) == nil || len(s.Places()) != 1 {
		t.Error("it was not written, and is gone")
	}
	if _, err := s.PlaceDevice(d.ID, &Place{3, 4}); err == nil || s.List()[0].Place != nil {
		t.Error("it was not written, and has moved")
	}
	s.path = path
	if err := s.PlaceSite("Office", nil); err != nil || len(s.Places()) != 0 {
		t.Error(err, s.Places())
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

func TestImportPlaces(t *testing.T) {
	s, _ := newStore(t)
	imp := func(text string, dry bool) []ImportRow {
		t.Helper()
		r, err := s.Import(text, ImportOptions{Driver: "two", Update: true, DryRun: dry})
		if err != nil || len(r.Ignored) > 0 {
			t.Fatal(err, r.Ignored)
		}
		return r.Rows
	}
	first := "Address,Site,Location,Site location\na.lan,Office,,\"50.1, 30.2\"\nb.lan,Office,\"50.11, 30.2\",\nc.lan,Mast,,\"49.5, 24\"\n"
	imp(first, true)
	if len(s.Places()) != 0 {
		t.Error("a try has put a site on the map")
	}
	for _, r := range imp(first, false) {
		if r.Action != "add" {
			t.Errorf("%+v", r)
		}
	}
	if p := s.Places(); p["Office"] != (Place{50.1, 30.2}) || p["Mast"] != (Place{49.5, 24}) {
		t.Error(p)
	}
	by := func(host string) Device {
		for _, d := range s.List() {
			if d.Host == host {
				return d
			}
		}
		t.Fatal(host)
		return Device{}
	}
	if placed(by("a.lan")) != "" || placed(by("b.lan")) != "50.11, 30.2" {
		t.Error("the devices are somewhere else")
	}
	// An empty cell clears the place of a device, as other cells do, and says nothing about a site.
	imp("Address;Site;Location;Site location\nb.lan;Office;;\n", false)
	if placed(by("b.lan")) != "" || len(s.Places()) != 2 {
		t.Error(placed(by("b.lan")), s.Places())
	}
	imp("Address;Latitude;Longitude\na.lan;50,5;30,25\nb.lan;;\n", false)
	if placed(by("a.lan")) != "50.5, 30.25" || placed(by("b.lan")) != "" {
		t.Error(placed(by("a.lan")))
	}
	imp("Address,Site,Site location\na.lan,Office,\"60, 60\"\n", true)
	if s.Places()["Office"] != (Place{50.1, 30.2}) {
		t.Error("a try has moved a site")
	}
	rows := imp("Address,Site,Location,Site location\na.lan,Office,there,\nb.lan,,,\"1, 2\"\nc.lan,Mast,,\"49.6, 24\"\nd.lan,Mast,,\"49.7, 24\"\ne.lan,Mast,,here\n", false)
	for i, want := range []string{"not a place", "no site", "", "Mast is at another place in line 4", "not a place"} {
		if (rows[i].Action == "error") != (want != "") || !strings.Contains(rows[i].Error, want) {
			t.Errorf("line %d: %+v", rows[i].Line, rows[i])
		}
	}
	if s.Places()["Mast"] != (Place{49.6, 24}) || s.Places()["Office"] != (Place{50.1, 30.2}) {
		t.Error(s.Places())
	}
}
