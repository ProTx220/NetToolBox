package snapshots

import (
	"strings"
	"testing"

	"nettoolbox/internal/config"
)

// A list as RutOS gives it: its ids say where an entry stands and change with it.
func forwards(data ...any) *Snapshot {
	return &Snapshot{Sections: []Section{{Path: "/fw/config", Menu: []string{"Firewall"}, Title: "Forwards", Kind: config.Collection,
		Methods: []string{"GET", "POST", "DELETE"}, ItemPath: "/fw/config/{id}", ItemMethods: []string{"PUT"}, Secret: []string{"pw"}, Data: data}}}
}

func TestAgainstList(t *testing.T) {
	have := forwards(
		map[string]any{"id": "cfg0192bd", "name": "ssh", "port": "22", "to": map[string]any{"ip": "10.0.0.2", "zone": "lan"}, "pw": "****"},
		map[string]any{"id": "cfg0292bd", "name": "web", "port": float64(80)},
		map[string]any{"id": "cfg0392bd", "name": "own", "dynamic": true},
	)
	w := Wanted{Path: "/fw/config", Menu: []string{"Firewall"}, Title: "Forwards", Kind: config.Collection, Key: []string{"name"}, Entries: []map[string]any{
		{"name": "web", "port": "80"},
		{"name": "ssh", "port": "2222", "to": map[string]any{"ip": "10.0.0.2", "zone": "lan"}, "pw": "x"},
	}}
	kinds := func(d Diff) string {
		var out []string
		for _, c := range d.Changes {
			out = append(out, string(c.Kind)+" "+c.Item+" "+c.Field)
		}
		return strings.Join(out, ", ")
	}
	d := Against(have, []Wanted{w}, nil)
	if kinds(d) != "changed ssh port" || d.Changes[0].Before != "2222" || len(d.Skipped) != 1 || !strings.Contains(d.Skipped[0].Reason, "ssh pw") {
		t.Errorf("%s %+v", kinds(d), d.Skipped)
	}
	w.Ordered = true
	d = Against(have, []Wanted{w}, nil)
	if kinds(d) != "changed ssh port, reordered  " || d.Changes[1].Blocked == "" {
		t.Errorf("%s", kinds(d))
	}
	w.Ordered, w.Only = false, true
	w.Entries = w.Entries[1:]
	d = Against(have, []Wanted{w}, func(_ string, e map[string]any) string {
		if e["name"] == "web" {
			return "needed"
		}
		return ""
	})
	if kinds(d) != "changed ssh port, added web " || d.Changes[1].Blocked != "needed" {
		t.Errorf("%s %+v", kinds(d), d.Changes)
	}
	if s := PlanAll(d); len(s) != 1 || s[0].path != "/fw/config/cfg0192bd" {
		t.Errorf("%+v", s)
	}
	// Known by all its values: a rule that differs is another one.
	w.Key, w.Only = nil, false
	if d = Against(have, []Wanted{w}, nil); kinds(d) != "removed ssh " {
		t.Errorf("%s", kinds(d))
	}
	if d = Against(&Snapshot{}, []Wanted{w}, nil); len(d.Changes) != 0 || len(d.Skipped) != 1 {
		t.Errorf("%+v", d)
	}
}

func TestMoves(t *testing.T) {
	have := forwards(map[string]any{"id": "*1", "name": "c"}, map[string]any{"id": "*2", "name": "x"}, map[string]any{"id": "*3", "name": "b"}, map[string]any{"id": "*4", "name": "a"})
	have.Sections[0].ItemMethods = []string{"PUT", "MOVE"}
	w := Wanted{Path: "/fw/config", Kind: config.Collection, Key: []string{"name"}, Ordered: true, Entries: []map[string]any{{"name": "a"}, {"name": "b"}, {"name": "c"}}}
	got := ""
	for _, s := range Moves(have, w) {
		got += s.path + ">" + s.body.(map[string]any)["before"].(string) + " "
	}
	if got != "/fw/config/*3>*1 /fw/config/*4>*3 " {
		t.Error(got)
	}
	if d := Against(have, []Wanted{w}, nil); len(d.Changes) != 1 || d.Changes[0].Blocked != "" {
		t.Errorf("%+v", d.Changes)
	}
}
