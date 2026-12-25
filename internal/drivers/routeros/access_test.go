package routeros

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"nettoolbox/internal/drivers/routeros/rostest"
	"nettoolbox/internal/model"
)

// rules: "chain=input action=drop in-interface=ether1", one a line, as an export has them.
func rules(text string) (out rows) {
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		r := map[string]string{}
		for _, w := range strings.Fields(l) {
			k, v, _ := strings.Cut(w, "=")
			r[k] = v
		}
		out = append(out, r)
	}
	return out
}

func router(filter string) map[string]rows {
	return map[string]rows{
		"/ip/service": rules("name=ssh port=22\nname=telnet port=23 address=192.168.0.0/16\nname=winbox port=8291 available-from=198.51.100.0/24,10.0.0.0/8\n" +
			"name=ftp port=21 disabled=true\nname=www-ssl port=443 invalid=true\nname=ssh port=22 dynamic=true connection=true"),
		"/ip/address":            rules("address=192.168.88.1/24 interface=bridge\naddress=203.0.113.10/24 interface=ether1"),
		"/ip/route":              rules("gateway=203.0.113.1 active=true"),
		"/interface/list":        rules("name=WAN\nname=LAN\nname=both include=WAN,LAN\nname=notwan include=both exclude=WAN"),
		"/interface/list/member": rules("list=WAN interface=ether1\nlist=LAN interface=bridge"),
		"/ip/firewall/filter":    rules(filter),
	}
}

func reaches(a model.Access) string {
	var out []string
	for _, s := range a.Services {
		v := s.ID + ":" + s.Reach
		if s.Unsure {
			v += "?"
		}
		out = append(out, v)
	}
	return strings.Join(out, " ")
}

func TestFirewall(t *testing.T) {
	const drop = "\nchain=input action=drop in-interface-list=WAN"
	for name, c := range map[string]struct{ rules, ssh string }{
		"no rules":              {"", "internet"},
		"another chain":         {"chain=forward action=drop", "internet"},
		"dropped":               {"chain=input action=accept connection-state=established,related" + drop, "inside"},
		"factory":               {"chain=input action=drop connection-state=invalid\nchain=input action=accept protocol=icmp\nchain=input action=drop in-interface-list=!LAN", "inside"},
		"switched off":          {"chain=input action=drop in-interface=ether1 disabled=true", "internet"},
		"other port":            {"chain=input action=drop protocol=tcp dst-port=23,8000-9000", "internet"},
		"the port in a range":   {"chain=input action=drop protocol=tcp dst-port=1-1024", "inside"},
		"other protocol":        {"chain=input action=drop protocol=udp dst-port=22", "internet"},
		"let in first":          {"chain=input protocol=tcp dst-port=22" + drop, "internet"},
		"limited is open":       {"chain=input action=accept protocol=tcp dst-port=22 limit=5,5:packet" + drop, "internet"},
		"limited drop":          {"chain=input action=drop protocol=tcp dst-port=22 connection-limit=3,32", "internet"},
		"for one address":       {"chain=input action=accept src-address=198.51.100.7" + drop, "some"},
		"for a list":            {"chain=input action=accept src-address-list=office" + drop, "some"},
		"for a private one":     {"chain=input action=accept src-address=10.0.0.0/8" + drop, "inside"},
		"all but a list":        {"chain=input action=drop src-address-list=!office", "some"},
		"all but the LAN":       {"chain=input action=drop src-address=!192.168.88.0/24", "inside"},
		"blacklist":             {"chain=input action=drop src-address-list=bad", "internet"},
		"jump":                  {"chain=input action=jump jump-target=wan in-interface=ether1\nchain=wan action=return protocol=udp\nchain=wan action=drop", "inside"},
		"jump and back":         {"chain=input action=jump jump-target=wan\nchain=wan action=return protocol=tcp\nchain=wan action=drop", "internet"},
		"jump of some":          {"chain=input action=jump jump-target=ok src-address-list=office" + drop + "\nchain=ok action=accept", "some"},
		"round and round":       {"chain=input action=jump jump-target=input", "internet?"},
		"cannot be judged":      {"chain=input action=drop packet-mark=odd", "internet?"},
		"list of lists":         {"chain=input action=drop in-interface-list=both", "inside"},
		"list without":          {"chain=input action=drop in-interface-list=notwan", "internet"},
		"new only":              {"chain=input action=drop connection-state=new in-interface=ether1", "inside"},
		"not established":       {"chain=input action=drop connection-state=!established,related", "inside"},
		"another address of it": {"chain=input action=drop dst-address=203.0.113.11", "internet"},
		"its address":           {"chain=input action=drop dst-address=203.0.113.10", "inside"},
		"VPN only":              {"chain=input action=accept ipsec-policy=in,ipsec" + drop, "inside"},
	} {
		a := parseAccess(router(c.rules))
		got := map[string]string{}
		for _, v := range strings.Fields(reaches(a)) {
			k, r, _ := strings.Cut(v, ":")
			got[k] = r
		}
		if got["ssh"] != c.ssh || len(a.Services) != 3 || len(a.Looked) != 15 || got["telnet"] != "inside" {
			t.Errorf("%s: %v, want ssh %s", name, got, c.ssh)
		}
		if want := map[string]string{"internet": "some", "internet?": "some?"}[c.ssh]; want != "" && got["winbox"] != want && !strings.Contains(c.rules, "dst-port") {
			t.Errorf("%s: winbox %s", name, got["winbox"])
		}
	}
}

func TestWaysOut(t *testing.T) {
	r := router("")
	// Behind another router, nobody from the internet gets here.
	r["/ip/address"] = rules("address=192.168.88.1/24 interface=bridge\naddress=100.70.1.2/24 interface=ether1")
	if a := parseAccess(r); reaches(a) != "ssh:inside telnet:inside winbox:inside" || a.Public != nil {
		t.Errorf("%+v", a)
	}
	for want, x := range map[string]string{
		"ether1":     "gateway=203.0.113.1",
		"ether5":     "gateway=203.0.113.1 immediate-gw=203.0.113.1%ether5",
		"pppoe-out1": "gateway=pppoe-out1",
		"lte1":       "gateway=lte1@main",
		"ether1,wg1": "gateway=203.0.113.1@main,wg1",
		"":           "gateway=203.0.113.1 disabled=true",
	} {
		if got := strings.Join(ways(rules(x), []route{{mustPrefix("203.0.113.10/24"), "ether1"}}), ","); got != want {
			t.Errorf("%s: %q", x, got)
		}
	}
	six := []map[string]string{{"gateway": "10.0.0.1,10.1.0.1", "gateway-status": "10.0.0.1 reachable via  ether1,10.1.0.1 reachable via  ether2"}}
	if got := strings.Join(ways(six, nil), ","); got != "ether1,ether2" {
		t.Error(got)
	}

	// IPv6 has a firewall of its own, and often none.
	r = router("chain=input action=drop in-interface=ether1")
	r["/ipv6/address"] = rules("address=2a01:4f8:1::1/64 interface=bridge\naddress=fe80::1/64 interface=ether1")
	r["/ipv6/route"] = rules("gateway=fe80::99%ether1")
	if got := reaches(parseAccess(r)); got != "ssh:internet telnet:inside winbox:inside" { // the last two take IPv4 addresses only
		t.Error(got)
	}
	r["/ipv6/firewall/filter"] = rules("chain=input action=drop in-interface-list=WAN")
	if got := reaches(parseAccess(r)); got != "ssh:inside telnet:inside winbox:inside" {
		t.Error(got)
	}

	// The raw table is asked first.
	r = router("")
	r["/ip/firewall/raw"] = rules("chain=prerouting action=accept src-address=198.51.100.0/24\nchain=prerouting action=drop in-interface=ether1 protocol=tcp")
	if got := reaches(parseAccess(r)); got != "ssh:some telnet:inside winbox:some" {
		t.Error(got)
	}
}

func TestOtherServices(t *testing.T) {
	r := router("")
	r["/ip/service"] = nil
	r["/snmp"] = rules("enabled=yes")
	r["/snmp/community"] = rules("name=public addresses=::/0,0.0.0.0/0 read-access=true write-access=true security=none\nname=secret addresses=10.0.0.0/8 read-access=true security=private")
	r["/ip/dns"], r["/ip/proxy"] = rules("allow-remote-requests=true"), rules("enabled=true port=3128")
	r["/ip/socks"], r["/tool/bandwidth-server"] = rules("enabled=false"), rules("enabled=yes")
	a := parseAccess(r)
	if got := reaches(a); got != "snmp:internet dns:internet proxy:internet btest:internet" {
		t.Error(got)
	}
	if s := a.Services[0]; !s.Guessable || !s.Write || !s.Plain || s.Proto != "udp" || a.Services[2].Port != "3128" {
		t.Errorf("%+v", a.Services)
	}
	r["/snmp/community"] = rules("name=public addresses=::/0 read-access=true security=none") // as it comes from the factory
	if s := parseAccess(r).Services[0]; s.Reach != "internet" || s.From != nil {
		t.Errorf("%+v", s)
	}
	r["/snmp/community"] = rules("name=secret addresses=10.0.0.0/8 read-access=true security=private")
	if s := parseAccess(r).Services[0]; s.Reach != "inside" || s.Plain || s.Guessable {
		t.Errorf("%+v", s)
	}
}

func TestAccess(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6}
		s := open(t, start(t, srv), "pw")
		a, err := s.Access(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got := reaches(a); got != "http:inside ssh:inside api:inside winbox:inside dns:inside btest:inside" || len(a.Public) != 1 {
			t.Errorf("%v %s", a.Public, got)
		}
		if _, err := s.run(context.Background(), "/ip/firewall/filter/set", "=.id=*4", "=disabled=yes"); err != nil {
			t.Fatal(err)
		}
		if a, _ = s.Access(context.Background()); !strings.HasPrefix(reaches(a), "http:internet ssh:internet api:internet") {
			t.Error(reaches(a))
		}
	}
}
func mustPrefix(s string) netip.Prefix { return netip.MustParsePrefix(s) }
