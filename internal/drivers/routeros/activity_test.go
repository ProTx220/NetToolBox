package routeros

import (
	"context"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/rostest"
	"nettoolbox/internal/model"
)

func TestClients(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6, Step: 5 * time.Millisecond}
		s := open(t, start(t, srv), "pw")
		ctx := context.Background()
		list, err := s.Clients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		by := map[string]model.Client{}
		for _, c := range list {
			by[c.IP] = c
		}
		mac := by["192.168.88.10"]
		want := model.ClientOnline
		if v6 { // RouterOS 6 says only that the ARP entry is complete
			want = model.ClientIdle
		}
		if mac.Name != "macbook" || mac.MAC != "3c:22:fb:10:aa:01" || mac.Interface != "bridge" ||
			mac.State != want || mac.LeaseSec == nil || *mac.LeaseSec != 492 {
			t.Errorf("v6=%v macbook %+v", v6, mac)
		}
		// On Wi-Fi now: online whatever the ARP table says, with its signal.
		phone := by["192.168.88.11"]
		if phone.State != model.ClientOnline || phone.Signal == nil || *phone.Signal != -61 ||
			!strings.Contains(strings.Join(phone.Sources, ","), "wifi") {
			t.Errorf("v6=%v phone %+v", v6, phone)
		}
		if p := by["192.168.88.50"]; p.Name != "printer" || p.State != model.ClientUnknown {
			t.Errorf("v6=%v printer %+v", v6, p)
		}
		if !v6 {
			if f := by["192.168.88.77"]; f.State != model.ClientOffline {
				t.Errorf("failed ARP entry %+v", f)
			}
		}
		if list[len(list)-1].IP != "" && !v6 { // the Wi-Fi client with no address goes last
			t.Errorf("order: last is %+v", list[len(list)-1])
		}
	}
}

func TestScanAndWake(t *testing.T) {
	old := scanFor
	scanFor = time.Second
	defer func() { scanFor = old }()
	srv := &rostest.Server{User: "admin", Password: "pw", Step: 5 * time.Millisecond}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	if err := s.ScanStart(ctx); err != nil {
		t.Fatal(err)
	}
	var st driver.ScanStatus
	for range 200 {
		st, _ = s.ScanStatus(ctx)
		if !st.Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Only the private LANs (bridge, vlan20) are scanned, never ether1 with its public address.
	asked := strings.Join(srv.Asked(), " ")
	if st.Running || st.Found != 3 || strings.Count(asked, "/tool/ip-scan") != 2 {
		t.Fatalf("scan %+v, asked %s", st, asked)
	}
	list, _ := s.Clients(ctx)
	found := false
	for _, c := range list {
		if c.IP == "192.168.88.30" && c.Name == "NAS" && c.State == model.ClientOnline && c.Interface == "bridge" {
			found = true
		}
	}
	if !found {
		t.Errorf("scan result missing: %+v", list)
	}

	if err := s.Wake(ctx, "3c-22-fb-10-aa-01", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Wake(ctx, "nope", ""); err == nil {
		t.Error("woke a non-MAC")
	}
	if len(srv.Woken) != 1 || srv.Woken[0] != "3C:22:FB:10:AA:01@bridge" {
		t.Errorf("woken %v", srv.Woken)
	}
}

func TestNeighborsAndLog(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw"}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	ns, err := s.Neighbors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ns) != 3 {
		t.Fatalf("neighbors %+v", ns)
	}
	sw := ns[0]
	if sw.Identity != "sw-floor2" || sw.Interface != "ether2,bridge" || sw.RemotePort != "ether24" ||
		sw.MAC != "48:A9:8A:20:00:01" || sw.UptimeSec == nil || *sw.UptimeSec != 21*86400+4*3600 ||
		strings.Join(sw.Protocols, ",") != "mndp,lldp" || sw.Caps != "bridge" {
		t.Errorf("switch %+v", sw)
	}

	all, err := s.Log(ctx, driver.LogQuery{Limit: 100})
	if err != nil || len(all) != 7 {
		t.Fatalf("log %d %v", len(all), err)
	}
	if all[0].Text != "user admin logged in from 192.168.88.10 via api" || all[0].Group != "system" || all[0].Sender != "account" {
		t.Errorf("newest %+v", all[0])
	}
	levels := map[string]string{}
	for _, e := range all {
		levels[e.ID] = e.Level
	}
	if levels["*4"] != "error" || levels["*6"] != "warning" || levels["*3"] != "info" {
		t.Errorf("levels %v", levels)
	}
	dhcp, _ := s.Log(ctx, driver.LogQuery{Group: "dhcp", Limit: 100})
	found, _ := s.Log(ctx, driver.LogQuery{Search: "LINK", Limit: 1})
	if len(dhcp) != 1 || len(found) != 1 || found[0].ID != "*6" {
		t.Errorf("dhcp %+v, search %+v", dhcp, found)
	}
	if _, err := s.Log(ctx, driver.LogQuery{Group: "nope"}); err == nil {
		t.Error("an unknown log was read")
	}
}

func TestTools(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6, Step: 5 * time.Millisecond}
		s := open(t, start(t, srv), "pw")
		ctx := context.Background()

		p, err := s.Ping(ctx, "example.com", false)
		if err != nil {
			t.Fatal(err)
		}
		if p.Address != "93.184.215.14" || p.Sent != 5 || len(p.Replies) != 5 || p.Replies[0].Ms == nil ||
			*p.Replies[0].Ms != 11.1 || !strings.Contains(p.Output, "sent=5") {
			t.Errorf("ping %+v", p)
		}
		lost, _ := s.Ping(ctx, "10.0.0.99", false)
		if lost.Received != 0 || len(lost.Replies) != 5 || lost.Replies[4].Ms != nil {
			t.Errorf("lost ping %+v", lost)
		}
		bad, err := s.Ping(ctx, "no.such.name", false)
		if err != nil || bad.Problem != "Could not resolve hostname" {
			t.Errorf("bad name: %+v %v", bad, err)
		}
		if _, err := s.Ping(ctx, `x"]; /system/reboot; [:put "`, false); err == nil {
			t.Error("a script got through as a host")
		}

		tr, err := s.Traceroute(ctx, "8.8.8.8", false)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Hops) != 5 || !tr.Reached || len(tr.Hops[0].Times) != 3 || *tr.Hops[0].Times[2] != 1.3 ||
			len(tr.Hops[2].Nodes) != 0 || tr.Hops[2].Times[0] != nil {
			t.Errorf("trace %+v", tr)
		}
		if ts := tr.Hops[3].Times; (ts[0] != nil) != v6 || ts[1] == nil || *ts[1] != 13.2 { // RouterOS 7: no answer yet in the first table
			t.Errorf("v6=%v waiting hop %+v", v6, tr.Hops[3])
		}

		l, err := s.Lookup(ctx, "mikrotik.com")
		if err != nil || len(l.Answers) != 1 || l.Answers[0].Value != "159.148.147.251" || l.Answers[0].Type != "A" ||
			l.Server != "1.1.1.1, 9.9.9.9" {
			t.Errorf("v6=%v lookup %+v %v", v6, l, err)
		}
		if l, _ := s.Lookup(ctx, "no.such.name"); l.Problem != map[bool]string{false: "DNS name does not exist", true: "Could not resolve hostname"}[v6] || len(l.Answers) != 0 {
			t.Errorf("v6=%v lookup of nothing %+v", v6, l)
		}
	}
}

func TestMillis(t *testing.T) {
	for in, want := range map[string]float64{"12ms345us": 12.345, "12ms": 12, "1s5ms": 1005, "345us": 0.345} {
		if got, ok := Millis(in); !ok || got != want {
			t.Errorf("Millis(%q) = %v", in, got)
		}
	}
	if _, ok := Millis("timeout"); ok {
		t.Error("timeout read as a time")
	}
}
