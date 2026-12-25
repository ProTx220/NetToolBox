package rutos

import (
	"os"
	"path/filepath"
	"testing"

	"nettoolbox/internal/config"
)

// The full specification is 4 MB, so it is not in testdata: the test uses the one TeltoBox (or an
// earlier NetToolBox run) downloaded, and is skipped without it.
func loadCachedSpec(t *testing.T, file string) *Spec {
	t.Helper()
	for _, d := range teltoboxSpecDirs() {
		raw, err := os.ReadFile(filepath.Join(d, file))
		if err != nil {
			continue
		}
		s, err := ParseSpec(raw, file)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	t.Skipf("%s not cached on this machine", file)
	return nil
}

func countPages(n *config.Node) int {
	c := 0
	if n.Page {
		c++
	}
	for _, ch := range n.Children {
		c += countPages(ch)
	}
	return c
}

func TestSpecTreeAndPortForwards(t *testing.T) {
	s := loadCachedSpec(t, "7.20_v1.12.json")
	if s.APIVersion != "1.12" || s.Firmware != "7.20" {
		t.Fatalf("version %q firmware %q", s.APIVersion, s.Firmware)
	}
	tree := s.Tree("RUTX11")
	pages := countPages(&tree.Root)
	if pages < 100 {
		t.Fatalf("only %d pages for a RUTX11", pages)
	}
	t.Logf("%d settings pages, %d search entries", pages, len(tree.Search))

	p, ok := s.Page([]string{"Network", "Firewall", "Port Forwards"}, "RUTX11")
	if !ok || len(p.Sections) == 0 {
		t.Fatal("no Port Forwards page")
	}
	var pf *config.Section
	for i := range p.Sections {
		if p.Sections[i].Path == "/firewall/port_forwards/config" {
			pf = &p.Sections[i]
		}
	}
	if pf == nil || pf.Kind != config.Collection || pf.ItemPath != "/firewall/port_forwards/config/{id}" {
		t.Fatalf("port forwards section = %+v", pf)
	}
	keys := map[string]config.Field{}
	var order []string
	for _, f := range pf.Fields {
		keys[f.Key] = f
		order = append(order, f.Key)
	}
	if keys["enabled"].Input != "switch" || !keys["enabled"].BoolAsString {
		t.Fatalf("enabled = %+v", keys["enabled"])
	}
	if f := keys["proto"]; !f.Array {
		t.Fatalf("proto should be a list: %+v", f)
	}
	selects := 0
	for _, f := range pf.Fields {
		if f.Input == "select" && len(f.Options) > 0 {
			selects++
		}
	}
	if selects == 0 {
		t.Fatal("no select fields with options")
	}
	if id, ok := keys["id"]; ok && !id.ReadOnly {
		t.Fatal("id must be read-only")
	}
	t.Logf("port forward fields: %v", order)
}

func TestSpecNestedSectionHasParams(t *testing.T) {
	s := loadCachedSpec(t, "7.20_v1.12.json")
	found := false
	for _, ep := range s.endpoints {
		if ep.kind == config.Collection && len(ep.params) > 0 && ep.params[0].Source != "" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no nested collection with a parameter source")
	}
}

func TestModelFiltersPages(t *testing.T) {
	s := loadCachedSpec(t, "7.20_v1.12.json")
	// A model without mobile hardware gets fewer pages than one with it.
	if a, b := countPages(&s.Tree("RUTX10").Root), countPages(&s.Tree("RUTX11").Root); a >= b {
		t.Fatalf("RUTX10 %d pages, RUTX11 %d: model filter not applied", a, b)
	}
}

func TestFirmwareAndChoice(t *testing.T) {
	cases := map[string]string{"RUTX_R_00.07.20": "7.20", "RUT2M_R_00.07.24.3": "7.24.3", "7.12": "7.12"}
	for in, want := range cases {
		if got := firmwareVersion(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
	var idx docIndex
	idx = append(idx, struct {
		Devices []struct {
			DeviceName string                             `json:"deviceName"`
			Versions   map[string][]struct{ Name string } `json:"versions"`
		} `json:"devices"`
	}{})
	idx[0].Devices = append(idx[0].Devices, struct {
		DeviceName string                             `json:"deviceName"`
		Versions   map[string][]struct{ Name string } `json:"versions"`
	}{DeviceName: "RUTX11", Versions: map[string][]struct{ Name string }{
		"7.18": {{"7.18_v1.10.json"}},
		"7.20": {{"7.20_v1.12.json"}, {"7.20_v1.12.1.json"}},
		"7.26": {{"7.26_v1.18.json"}},
	}})
	for fw, want := range map[string]string{"7.20": "7.20_v1.12.1.json", "7.22": "7.20_v1.12.1.json", "7.10": "7.18_v1.10.json", "7.30": "7.26_v1.18.json"} {
		if got, _ := chooseSpec(idx, "RUTX11", fw); got != want {
			t.Errorf("fw %s -> %s, want %s", fw, got, want)
		}
	}
}

// Certificates of a VPN are sent to the entry itself.
func TestFileFieldsCanBeUploaded(t *testing.T) {
	s := loadCachedSpec(t, "7.20_v1.12.json")
	p, ok := s.Page([]string{"Services", "VPN", "OpenVPN"}, "RUTX11")
	if !ok {
		t.Fatal("no OpenVPN page")
	}
	for _, sec := range p.Sections {
		if sec.Path != "/openvpn/config" {
			continue
		}
		for _, f := range sec.Fields {
			if f.Key == "ca" {
				if f.Input != "file" || !f.Upload || sec.FileUpload != "item" {
					t.Fatalf("ca = %+v, upload %q", f, sec.FileUpload)
				}
				return
			}
		}
	}
	t.Fatal("no ca field")
}

// "/wireguard/{id}/peers/config" does not say whose peers these are: the entries of "/wireguard/config".
func TestParamSourceFromPath(t *testing.T) {
	list := `{"get":{"responses":{"200":{"content":{"application/json":{"schema":{"properties":{"data":{"type":"array"}}}}}}}},"x-web":{"menu":["VPN"]}`
	raw := `{"paths":{
		"/wireguard/config":` + list + `},
		"/wireguard/{id}/peers/config":` + list + `,"parameters":[{"in":"path","name":"id"}]},
		"/modems/{id}/sims/config":` + list + `,"parameters":[{"in":"path","name":"id"}]}}}`
	sp, err := ParseSpec([]byte(raw), "test")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := sp.Page([]string{"VPN"}, "")
	if !ok || len(p.Sections) != 2 {
		t.Fatalf("%+v", p)
	}
	if got := p.Sections[1].Params[0]; got.Source != "/wireguard/config" || got.Field != "id" || got.Label != "Wireguard" {
		t.Errorf("%+v", got)
	}
}
