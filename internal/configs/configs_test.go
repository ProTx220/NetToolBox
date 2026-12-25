package configs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/secrets"
)

const v1 = `# 2026-12-08 09:00:00 by RouterOS 7.16.1
# software id = AB12-CD34
#
# model = RB5009UG+S+
/interface bridge
add admin-mac=48:A9:8A:10:00:02 auto-mac=no comment=defconf name=bridge
/ip address
add address=192.168.88.1/24 comment=defconf interface=bridge network=\
    192.168.88.0
/ip firewall filter
add action=accept chain=input comment="defconf: accept established,related,untracked" \
    connection-state=established,related,untracked
add action=drop chain=input comment="defconf: drop invalid" connection-state=invalid
add action=accept chain=input comment="defconf: accept ICMP" protocol=icmp
/system identity
set name=core-rb5009
`

func TestCommands(t *testing.T) {
	c := Commands(v1)
	if c[0] != "# software id = AB12-CD34" {
		t.Errorf("the time stamp is kept: %q", c[0])
	}
	want := "add address=192.168.88.1/24 comment=defconf interface=bridge network=192.168.88.0"
	if c[6] != want {
		t.Errorf("joined line %q", c[6])
	}
	if len(c) != 13 {
		t.Errorf("%d commands: %q", len(c), c)
	}
}

func TestDiff(t *testing.T) {
	v2 := strings.Replace(v1, "# 2026-12-08 09:00:00", "# 2026-12-09 10:30:00", 1)
	if d := Diff(v1, v2); d.Added+d.Removed != 0 || len(d.Hunks) != 0 {
		t.Fatalf("only the time stamp changed: %+v", d)
	}
	v2 = strings.Replace(v2, `add action=drop chain=input comment="defconf: drop invalid" connection-state=invalid
`, "", 1)
	v2 = strings.Replace(v2, "set name=core-rb5009", "set name=core-rb5009-new", 1)
	v2 = strings.Replace(v2, "/system identity", "/ip service\nset telnet disabled=yes\n/system identity", 1)
	d := Diff(v1, v2)
	if d.Added != 3 || d.Removed != 2 {
		t.Fatalf("+%d -%d %+v", d.Added, d.Removed, d)
	}
	if len(d.Hunks) != 1 { // the changes are close: one hunk
		t.Fatalf("hunks %+v", d.Hunks)
	}
	h := d.Hunks[0]
	if h.Section != "/ip address" || h.Lines[0].Op != " " { // the menu the hunk starts in
		t.Errorf("hunk starts %q %+v", h.Section, h.Lines[0])
	}
	var got []string
	for _, l := range h.Lines {
		if l.Op != " " {
			got = append(got, l.Op+l.Text)
		}
	}
	want := []string{
		`-add action=drop chain=input comment="defconf: drop invalid" connection-state=invalid`,
		"+/ip service", "+set telnet disabled=yes",
		"-set name=core-rb5009", "+set name=core-rb5009-new",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes\n%s", strings.Join(got, "\n"))
	}
}

func TestDiffFar(t *testing.T) {
	var a, b strings.Builder
	a.WriteString("/ip firewall address-list\n")
	b.WriteString("/ip firewall address-list\n")
	for i := range 200 {
		fmt.Fprintf(&a, "add address=10.0.%d.0/24 list=lan\n", i)
		if i == 20 || i == 150 {
			continue
		}
		fmt.Fprintf(&b, "add address=10.0.%d.0/24 list=lan\n", i)
	}
	b.WriteString("/system clock\nset time-zone-name=Europe/Kyiv\n")
	d := Diff(a.String(), b.String())
	if d.Added != 2 || d.Removed != 2 || len(d.Hunks) != 3 {
		t.Fatalf("+%d -%d, %d hunks", d.Added, d.Removed, len(d.Hunks))
	}
	if d.Hunks[2].Section != "/ip firewall address-list" || len(d.Hunks[0].Lines) != 7 {
		t.Errorf("hunks %+v", d.Hunks)
	}
	// A new section is its own menu.
	if l := d.Hunks[2].Lines; l[len(l)-1].Text != "set time-zone-name=Europe/Kyiv" || l[len(l)-1].B != 201 {
		t.Errorf("last hunk %+v", l)
	}

	var c strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&c, "set x=%d\n", i)
	}
	if d := Diff(a.String(), c.String()); !d.TooLarge {
		t.Error("a whole other file was worked out line by line")
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	box, err := secrets.Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	s := New(dir, box)
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	m1, same, err := s.Save("dev1", v1, ".rsc", "7.16.1", "  first   one ", at)
	if err != nil || same || m1.Note != "first one" || !m1.First || m1.Added != 13 {
		t.Fatalf("%+v %v %v", m1, same, err)
	}
	// The same configuration exported again is not kept twice.
	again := strings.Replace(v1, "09:00:00", "09:05:00", 1)
	m, same, err := s.Save("dev1", again, ".rsc", "7.16.1", "", at.Add(5*time.Minute))
	if err != nil || !same || m.ID != m1.ID {
		t.Fatalf("again %+v %v %v", m, same, err)
	}
	v2 := strings.Replace(v1, "set name=core-rb5009", "set name=edge", 1)
	m2, _, err := s.Save("dev1", v2, ".rsc", "7.16.2", "", at.Add(time.Hour))
	if err != nil || m2.Added != 1 || m2.Removed != 1 || m2.First {
		t.Fatalf("second %+v %v", m2, err)
	}
	list, _ := s.List("dev1")
	if len(list) != 2 || list[0].ID != m2.ID || !list[1].First {
		t.Fatalf("list %+v", list)
	}
	_, text, err := s.Get("dev1", m2.ID)
	if err != nil || text != v2 {
		t.Fatalf("get %v", err)
	}
	// Encrypted on disk.
	raw, _ := os.ReadFile(filepath.Join(dir, "configs", "dev1", m2.ID+".cfg"))
	if strings.Contains(string(raw), "set name=edge") {
		t.Error("the text is in clear")
	}
	if _, _, err := s.Get("dev1", "../x"); err != ErrNotFound {
		t.Errorf("a path got through: %v", err)
	}
	if err := s.Remove("dev1", m1.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("dev1", m1.ID); err != ErrNotFound {
		t.Errorf("removed twice: %v", err)
	}
	if err := s.Forget("dev1"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List("dev1"); len(list) != 0 {
		t.Errorf("left %+v", list)
	}
}
