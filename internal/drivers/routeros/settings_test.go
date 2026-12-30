package routeros

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/drivers/routeros/api"
	"nettoolbox/internal/drivers/routeros/rostest"
)

func pages(n *config.Node) []string {
	var out []string
	if n.Page {
		out = append(out, config.PathKey(n.Path))
	}
	for _, c := range n.Children {
		out = append(out, pages(c)...)
	}
	return out
}

func fieldsOf(t *testing.T, sec config.Section) map[string]config.Field {
	t.Helper()
	out := map[string]config.Field{}
	for _, f := range sec.Fields {
		out[f.Key] = f
	}
	return out
}

func TestSettingsTree(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6}
		s := open(t, start(t, srv), "pw")
		tree, err := s.ConfigTree(context.Background())
		if err != nil {
			t.Fatalf("v6=%v %v", v6, err)
		}
		got := strings.Join(pages(&tree.Root), " ")
		// DHCP server: the mock cannot inspect it, but print shows its leases.
		want := "Interfaces/VLAN IP/Addresses IP/DNS IP/DHCP server IP/Firewall/Filter rules IP/Services System/Identity System/Clock System/NTP client System/Users System/SNMP"
		if v6 { // the same as with the leases
			want = strings.Replace(want, "IP/DNS ", "IP/Routes IP/DNS ", 1)
			want = strings.Replace(want, "System/SNMP", "System/Scheduler System/SNMP", 1)
		}
		if got != want {
			t.Errorf("v6=%v pages %q", v6, got)
		}
		if !strings.HasPrefix(tree.Source, "RouterOS 7.") {
			t.Errorf("source %q", tree.Source)
		}
		i := slices.IndexFunc(tree.Search, func(e config.SearchEntry) bool { return config.PathKey(e.Path) == "IP/DNS" })
		if i < 0 || !slices.Contains(tree.Search[i].Fields, "/ip/dns/static") {
			t.Errorf("search %+v", tree.Search)
		}
	}
}

func TestSettingsPage(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw"}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()

	p, err := s.ConfigPage(ctx, []string{"IP", "Addresses"})
	if err != nil {
		t.Fatal(err)
	}
	sec := p.Sections[0]
	if sec.Kind != config.Collection || sec.Path != "/ip/address" || sec.ItemPath != "/ip/address/{id}" ||
		!slices.Equal(sec.Methods, []string{"GET", "POST"}) || !slices.Equal(sec.ItemMethods, []string{"PUT", "DELETE"}) {
		t.Errorf("section %+v", sec)
	}
	keys := []string{}
	for _, f := range sec.Fields {
		keys = append(keys, f.Key)
	}
	if strings.Join(keys, ",") != "enabled,address,interface,network,comment" {
		t.Errorf("fields %v", keys)
	}
	f := fieldsOf(t, sec)
	if f["enabled"].Input != "switch" || f["enabled"].Default != true || f["address"].Help != "Local IP address" {
		t.Errorf("fields %+v", f)
	}

	p, err = s.ConfigPage(ctx, []string{"IP", "DNS"})
	if err != nil || len(p.Sections) != 2 {
		t.Fatalf("dns %+v %v", p, err)
	}
	dns := fieldsOf(t, p.Sections[0])
	if p.Sections[0].Kind != config.Single || !slices.Equal(p.Sections[0].Methods, []string{"GET", "PUT"}) {
		t.Errorf("dns section %+v", p.Sections[0])
	}
	if dns["allow-remote-requests"].Input != "switch" || dns["allow-remote-requests"].Type != "boolean" {
		t.Errorf("switch %+v", dns["allow-remote-requests"])
	}
	// A range behind a named symbol.
	if c := dns["cache-size"]; c.Type != "integer" || c.Format != "64..4294967295" {
		t.Errorf("cache size %+v", c)
	}
	if m := dns["max-udp-packet-size"]; m.Type != "integer" || m.Format != "50..65507" || m.Label != "Max UDP packet size" {
		t.Errorf("udp %+v", m)
	}
	if ty := fieldsOf(t, p.Sections[1])["type"]; ty.Input != "select" || len(ty.Options) != 9 || ty.Options[0].Value != "A" {
		t.Errorf("record type %+v", ty)
	}

	// The router names five words and "..."; the form has them all. A chain may also be one of the user's.
	p, err = s.ConfigPage(ctx, []string{"IP", "Firewall", "Filter rules"})
	if err != nil {
		t.Fatal(err)
	}
	fw := fieldsOf(t, p.Sections[0])
	if a := fw["action"]; a.Input != "select" || len(a.Options) != 10 {
		t.Errorf("action %+v", a)
	}
	if c := fw["chain"]; c.Input != "input" || len(c.Options) != 3 || c.Options[0].Value != "input" {
		t.Errorf("chain %+v", c)
	}
	if to := fw["address-list-timeout"]; to.Input != "input" || len(to.Options) != 2 {
		t.Errorf("timeout %+v", to)
	}
	if pr := fw["protocol"]; pr.Input != "input" || len(pr.Options) != 6 {
		t.Errorf("protocol %+v", pr)
	}

	p, err = s.ConfigPage(ctx, []string{"System", "Users"})
	if err != nil {
		t.Fatal(err)
	}
	if pw := fieldsOf(t, p.Sections[0])["password"]; !pw.Secret {
		t.Errorf("password %+v", pw)
	}
	p, err = s.ConfigPage(ctx, []string{"IP", "Services"})
	if err != nil {
		t.Fatal(err)
	}
	// Services cannot be added or removed; "numbers" is not a field.
	svc := p.Sections[0]
	if !slices.Equal(svc.Methods, []string{"GET"}) || !slices.Equal(svc.ItemMethods, []string{"PUT"}) {
		t.Errorf("services %+v", svc)
	}
	if _, ok := fieldsOf(t, svc)["numbers"]; ok {
		t.Error("numbers is a field")
	}
	if _, err := s.ConfigPage(ctx, []string{"IP", "Nope"}); err == nil {
		t.Error("a page out of the catalogue")
	}
}

// Without /console/inspect, the fields are what print gives.
func TestSettingsPageV6(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw", V6: true}
	s := open(t, start(t, srv), "pw")
	p, err := s.ConfigPage(context.Background(), []string{"IP", "Addresses"})
	if err != nil {
		t.Fatal(err)
	}
	f := fieldsOf(t, p.Sections[0])
	if _, ok := f["dynamic"]; ok || f["enabled"].Input != "switch" || f["address"].Input != "input" {
		t.Errorf("fields %+v", f)
	}
	// What print leaves out because it is not set, and the lists that are still empty.
	p, err = s.ConfigPage(context.Background(), []string{"IP", "Firewall", "Filter rules"})
	if err != nil {
		t.Fatal(err)
	}
	f = fieldsOf(t, p.Sections[0])
	if f["dst-port"].Input != "input" || f["log"].Input != "switch" || f["enabled"].Input != "switch" || p.Sections[0].Fields[1].Key != "chain" {
		t.Errorf("filter fields %+v", p.Sections[0].Fields)
	}
	for ros := range oldFields {
		if _, _, ok := sectionOf("/" + ros); !ok {
			t.Errorf("fields of %s, which is not in the catalogue", ros)
		}
	}
}

func TestSettingsReadWrite(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6}
		s := open(t, start(t, srv), "pw")
		ctx := context.Background()
		if _, err := s.ConfigPage(ctx, []string{"IP", "DNS"}); err != nil {
			t.Fatal(err)
		}

		v, err := s.ConfigRead(ctx, "/ip/dns", false)
		if err != nil {
			t.Fatal(err)
		}
		dns := v.(map[string]any)
		if dns["allow-remote-requests"] != true || dns["servers"] != "1.1.1.1,9.9.9.9" {
			t.Errorf("v6=%v dns %v", v6, dns)
		}
		if !v6 && dns["cache-size"] != int64(2048) {
			t.Errorf("cache size %#v", dns["cache-size"])
		}
		if _, err := s.ConfigWrite(ctx, "PUT", "/ip/dns", map[string]any{"allow-remote-requests": false, "servers": []any{"8.8.8.8", "1.0.0.1"}}); err != nil {
			t.Fatal(err)
		}
		v, _ = s.ConfigRead(ctx, "/ip/dns", false)
		if d := v.(map[string]any); d["allow-remote-requests"] != false || d["servers"] != "8.8.8.8,1.0.0.1" {
			t.Errorf("v6=%v after set %v", v6, d)
		}

		// Add, switch off, read one, remove.
		res, err := s.ConfigWrite(ctx, "POST", "/ip/address", map[string]any{"address": "10.30.0.1/24", "interface": "ether3", "enabled": true})
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.(map[string]any)["id"].(string)
		if !strings.HasPrefix(id, "*") {
			t.Fatalf("v6=%v added %v", v6, res)
		}
		if _, err := s.ConfigWrite(ctx, "PUT", "/ip/address/"+id, map[string]any{"enabled": false, "comment": "lab"}); err != nil {
			t.Fatal(err)
		}
		v, err = s.ConfigRead(ctx, "/ip/address/"+id, false)
		if err != nil {
			t.Fatal(err)
		}
		if e := v.(map[string]any); e["enabled"] != false || e["comment"] != "lab" || e["id"] != id || e["address"] != "10.30.0.1/24" {
			t.Errorf("v6=%v entry %v", v6, e)
		}
		if !slices.ContainsFunc(srv.Asked(), func(c string) bool { return c == "/ip/address/set" }) {
			t.Errorf("asked %v", srv.Asked())
		}
		if _, err := s.ConfigWrite(ctx, "DELETE", "/ip/address/"+id, nil); err != nil {
			t.Fatal(err)
		}
		v, _ = s.ConfigRead(ctx, "/ip/address", false)
		if n := len(v.([]map[string]any)); n != 4 {
			t.Errorf("v6=%v %d addresses after the removal", v6, n)
		}
		if _, err := s.ConfigRead(ctx, "/ip/address/"+id, false); err == nil {
			t.Error("a removed entry read")
		}

		// The identity has a menu of its own.
		if _, err := s.ConfigWrite(ctx, "PUT", "/system/identity", map[string]any{"name": "lab-rb"}); err != nil {
			t.Fatal(err)
		}
		if v, _ := s.ConfigRead(ctx, "/system/identity", false); v.(map[string]any)["name"] != "lab-rb" {
			t.Errorf("identity %v", v)
		}
	}
}

// What the router said about arguments, word for word (CHR 7.25.3).
func TestChoices(t *testing.T) {
	d := func(rows ...any) (out []defRow) {
		for i := 0; i < len(rows); i += 3 {
			out = append(out, defRow{nested: rows[i].(int), symbol: rows[i+1].(string), text: rows[i+2].(string)})
		}
		return out
	}
	for _, c := range []struct {
		name, input, options string
		defs                 []defRow
	}{
		{"list", "select", "all none dynamic static", d(0, "List", "", 1, "", "all | none | dynamic | static", 2, "all", "contains all interfaces", 2, "none", "contains no interfaces")},
		{"gateway", "input", "lo ether1", d(0, "Gateway", "Address[%Interface][@VRF]", 1, "Address", "IPv4 | IPv6 | Interface", 2, "IPv4", "IPv4 address",
			2, "IPv6", "IPv6 address", 2, "Interface", "lo | ether1", 1, "Interface", "lo | ether1", 1, "VRF", "main")},
		{"endpoint-address", "input", "", d(0, "EndpointAddress", "Address", 1, "Address", "IPv4 | IPv6 | Hostname", 2, "IPv4", "IPv4 address", 2, "IPv6", "IPv6 address", 2, "Hostname", "string value")},
		{"arp-timeout", "input", "auto", d(0, "ArpTimeout", "ArpTimeout | ArpTimeout", 1, "ArpTimeout", "", 2, "", "auto", 1, "ArpTimeout", "time interval")},
		{"start-time", "input", "startup", d(0, "StartTime", "Startup | Time", 1, "Startup", "", 2, "", "startup", 1, "Time", "Hour:Min:Sec", 2, "Hour", "00..24", 2, "Min", "00..59", 2, "Sec", "00..59")},
		{"days", "input", "always never", d(0, "Days", "Day | Day", 1, "Day", "", 2, "", "always | never", 1, "Day", "sun|mon|tue|wed|thu|fri|sat[,Day*]")},
		{"ddns-enabled", "select", "yes auto", d(0, "DdnsEnabled", "yes | auto")},
		{"log", "switch", "", d(0, "Log", "yes | no")},
	} {
		f := fieldOf(c.name, "", c.defs, choiceOf(c.defs))
		var opts []string
		for _, o := range f.Options {
			opts = append(opts, o.Value)
		}
		if f.Input != c.input || strings.Join(opts, " ") != c.options {
			t.Errorf("%s: %s %v", c.name, f.Input, opts)
		}
	}
}

// A connection that falls silent in the middle of a page is given up, and the page still comes whole.
func TestSettingsStall(t *testing.T) {
	defer func(d time.Duration) { inspectPatience = d }(inspectPatience)
	inspectPatience = 200 * time.Millisecond
	srv := &rostest.Server{User: "admin", Password: "pw", StallAfter: 12}
	s := open(t, start(t, srv), "pw")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := s.ConfigPage(ctx, []string{"IP", "Firewall", "Filter rules"})
	if err != nil {
		t.Fatal(err)
	}
	if a := fieldsOf(t, p.Sections[0])["action"]; len(a.Options) != 10 {
		t.Errorf("action %+v", a)
	}
}

// Emptied fields: unset where the menu has it, else set to nothing.
func TestSettingsClear(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw"}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	if _, err := s.ConfigWrite(ctx, "PUT", "/ip/firewall/filter/*3", map[string]any{"protocol": "", "comment": "", "action": "drop"}); err != nil {
		t.Fatal(err)
	}
	v, _ := s.ConfigRead(ctx, "/ip/firewall/filter/*3", false)
	e := v.(map[string]any)
	if _, ok := e["protocol"]; ok || e["comment"] != "" || e["action"] != "drop" {
		t.Errorf("entry %v", e)
	}
	if _, err := s.ConfigWrite(ctx, "POST", "/ip/firewall/filter", map[string]any{"chain": "input", "protocol": ""}); err != nil {
		t.Errorf("an empty field of a new entry: %v", err)
	}
}

// A refusal is not a missing menu, though RouterOS 7 gives neither a category.
func TestMissing(t *testing.T) {
	for msg, want := range map[string]bool{"no such command": true, "no such command prefix": true, "no such command or directory (wifi)": true,
		"failure: already have such address": false, "not enough permissions (9)": false, "no such item (4)": false} {
		if missing(&api.Error{Message: msg}) != want {
			t.Error(msg)
		}
	}
	for msg, want := range map[string]string{"missing =address=": "address", "value of vlan-id out of range (1..4094)": "vlan-id",
		"invalid value x for vlan-id, an integer required": "vlan-id", "invalid value  for percent, an integer required": "percent",
		"input does not match any value of action": "action", "invalid value for argument network": "network",
		"missing value(s) of argument(s) address": "address", "ambiguous value of protocol, more than one possible value matches input": "protocol",
		"failure: already have such address": ""} {
		var we *config.WriteError
		errors.As(settingsError(&api.Error{Message: msg}), &we)
		got := ""
		if len(we.Fields) > 0 {
			got = we.Fields[0].Field
		}
		if got != want {
			t.Errorf("%q names %q", msg, got)
		}
	}
}

func TestSettingsErrors(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw"}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	field := func(err error) string {
		var we *config.WriteError
		if !errors.As(err, &we) || len(we.Fields) == 0 {
			return ""
		}
		return we.Fields[0].Field
	}
	_, err := s.ConfigWrite(ctx, "POST", "/ip/address", map[string]any{"interface": "ether3"})
	if field(err) != "address" {
		t.Errorf("missing address: %v", err)
	}
	_, err = s.ConfigWrite(ctx, "POST", "/interface/vlan", map[string]any{"name": "v9", "vlan-id": float64(5000), "interface": "bridge"})
	if field(err) != "vlan-id" {
		t.Errorf("out of range: %v", err)
	}
	_, err = s.ConfigWrite(ctx, "PUT", "/ip/firewall/filter/*1", map[string]any{"action": "explode"})
	if field(err) != "action" {
		t.Errorf("bad choice: %v", err)
	}
	// Dynamic entries are the router's.
	if _, err = s.ConfigWrite(ctx, "PUT", "/ip/address/*2", map[string]any{"comment": "x"}); err == nil {
		t.Error("a dynamic address changed")
	}
	// Only the menus of the catalogue, and no words of one's own.
	for _, p := range []string{"/system/script", "/system/reset-configuration", "/ip/address/../../user", "/"} {
		if _, err := s.ConfigRead(ctx, p, false); err == nil {
			t.Errorf("read %s", p)
		}
		if _, err := s.ConfigWrite(ctx, "POST", p, map[string]any{"name": "x"}); err == nil {
			t.Errorf("write %s", p)
		}
	}
	if _, err := s.ConfigWrite(ctx, "PUT", "/ip/dns", map[string]any{"servers=1.1.1.1 =allow-remote-requests": "yes"}); err != nil {
		t.Errorf("odd key: %v", err)
	}
	for _, c := range srv.Asked() {
		if strings.Contains(c, "reset") || strings.Contains(c, "script") {
			t.Errorf("asked %s", c)
		}
	}
	if _, err := s.ConfigWrite(ctx, "DELETE", "/ip/dns", nil); err == nil {
		t.Error("removed the DNS settings")
	}
}

// Single settings have an "enabled" of their own, which is no "disabled" turned round.
func TestSingleEnabled(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		s := open(t, start(t, &rostest.Server{User: "admin", Password: "pw", V6: v6}), "pw")
		ctx := context.Background()
		if _, err := s.ConfigWrite(ctx, "PUT", "/system/ntp/client", map[string]any{"enabled": true, "servers": "10.0.0.1"}); err != nil {
			t.Fatal(err)
		}
		v, err := s.ConfigRead(ctx, "/system/ntp/client", false)
		if m, _ := v.(map[string]any); err != nil || m["enabled"] != true || m["servers"] != "10.0.0.1" {
			t.Errorf("v6=%v %v %v", v6, v, err)
		}
	}
}

func TestMove(t *testing.T) {
	s := open(t, start(t, &rostest.Server{User: "admin", Password: "pw"}), "pw")
	ctx := context.Background()
	p, err := s.ConfigPage(ctx, []string{"IP", "Firewall", "Filter rules"})
	if err != nil || !slices.Contains(p.Sections[0].ItemMethods, "MOVE") {
		t.Fatalf("%v %v", p, err)
	}
	if _, err := s.ConfigWrite(ctx, "MOVE", "/ip/firewall/filter/*4", map[string]any{"before": "*2"}); err != nil {
		t.Fatal(err)
	}
	v, _ := s.ConfigRead(ctx, "/ip/firewall/filter", false)
	ids := ""
	for _, e := range v.([]map[string]any) {
		ids += e["id"].(string)
	}
	if ids != "*1*4*2*3" {
		t.Error(ids)
	}
	if _, err := s.ConfigWrite(ctx, "MOVE", "/ip/firewall/filter/*4", map[string]any{}); err == nil {
		t.Error("moved nowhere")
	}
	if _, err := s.ConfigWrite(ctx, "MOVE", "/ip/address/*1", map[string]any{"before": "*3"}); err == nil {
		t.Error("a list without an order")
	}
}
