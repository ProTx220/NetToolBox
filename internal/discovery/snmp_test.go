package discovery

import (
	"context"
	"net"
	"testing"
	"time"

	"nettoolbox/internal/snmp"
	"nettoolbox/internal/snmp/snmptest"
)

func TestSNMP(t *testing.T) {
	var at []string
	for _, a := range []*snmptest.Agent{
		{Community: "public", Objects: snmptest.Host("files", "10.0.0.3").Objects, Users: []snmp.Security{{User: "x"}}},
		{Community: "public", NoBulk: true, Objects: snmptest.Printer("BRN").Objects},
		{Community: "secret", Objects: snmptest.Switch("sw", "10.0.0.2").Objects, Users: []snmp.Security{{User: "x"}}, EngineID: []byte{0x80, 0, 0, 9, 3, 0, 0x1b, 0x54, 1, 2, 3}},
		{Community: "secret", Objects: snmptest.Printer("silent").Objects},
	} {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		go a.Serve(pc)
		at = append(at, pc.LocalAddr().String())
	}
	l, err := ScanSNMP(context.Background(), Options{Wait: 400 * time.Millisecond, Targets: at, NoBroadcast: true})
	if err != nil || len(l) != 3 {
		t.Fatal(err, l)
	}
	got := map[string]Device{}
	for _, d := range l {
		if d.Port == 0 || d.IPv4 != "127.0.0.1" {
			t.Errorf("%+v", d)
		}
		got[d.Platform] = d
	}
	if d := got["Linux"]; d.Identity != "files" || d.Board != "x86_64" || d.MAC != "02:00:00:00:00:01" {
		t.Errorf("%+v", d)
	}
	if d := got["Brother"]; d.Identity != "BRN" || d.Version != "1.12" {
		t.Errorf("%+v", d)
	}
	if d := got["Cisco"]; d.MAC != "00:1b:54:01:02:03" || d.Identity != "" { // its community is not known, its id is
		t.Errorf("%+v", d)
	}
}

func TestNeighbours(t *testing.T) {
	for _, a := range neighbours() {
		if !a.Is4() || a.IsLoopback() {
			t.Error(a)
		}
	}
}
