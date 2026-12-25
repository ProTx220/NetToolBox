package discovery

import (
	"context"
	"net"
	"testing"
	"time"
)

func tlv(t byte, v string) string { return string([]byte{t, byte(len(v) >> 8), byte(len(v))}) + v }

func packet(version, cmd byte, body string) []byte {
	return append([]byte{version, cmd, byte(len(body) >> 8), byte(len(body))}, body...)
}

func TestDecodeUbiquiti(t *testing.T) {
	in := Device{MAC: "80:2A:A8:64:A7:12", Identity: "roof-west", Platform: "N5N", Board: "NanoStation M5", SSID: "link", IPv4: "10.20.30.5",
		UptimeSec: 795600, Image: "XW.ar934x.v6.3.16.33429.241004.1620"}
	got, ok := DecodeUbiquiti(EncodeUbiquiti(in))
	in.Version, in.addrs = "6.3.16", "10.20.30.5"
	if !ok || got != in || got.Family() != "airos" {
		t.Fatalf("%+v, %s", got, got.Family())
	}
	// Version 2, as UniFi devices answer.
	mac := "\x74\xac\xb9\x00\x02\x01"
	b := packet(2, 6, tlv(2, mac+"\x0a\x0a\x00\x14")+tlv(1, mac)+tlv(3, "BZ.mt7622.v6.6.77+15402.240829.1455")+tlv(0x0b, "U6-Pro")+
		tlv(0x0c, "U6P")+tlv(0x15, "U6-Pro")+tlv(0x16, "6.6.77.15402")+tlv(0x17, "\x01")+tlv(0x77, "?"))
	d, ok := DecodeUbiquiti(b)
	if !ok || d.IPv4 != "10.10.0.20" || d.Version != "6.6.77.15402" || !d.New || d.Family() != "unifi" {
		t.Errorf("%+v, %s", d, d.Family())
	}
	for n := range b { // cut short: what fits is kept, nothing panics
		DecodeUbiquiti(b[:n])
	}
	for name, p := range map[string][]byte{"probe": {1, 0, 0, 0}, "probe 2": {2, 8, 0, 0}, "MNDP": Encode(in, 7), "no MAC": packet(1, 0, tlv(0x0b, "x")),
		"length past the end": packet(1, 0, "\x0b\xff\xffx")} {
		if d, ok := DecodeUbiquiti(p); ok {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

func TestFamily(t *testing.T) {
	for _, tc := range []struct{ image, platform, want string }{
		{"WA.ar934x.v8.7.17.48152.250620.2132", "LAP-120", "airos"}, {"XM.ar7240.v5.6.6", "LM5", "airos"}, {"2WA.v8.7.4", "R2AC", "airos"},
		{"EdgeRouter.ER-e100.v1.9.0.4901118.160804.1131", "ERLite-3", "edge"}, {"UDMPRO.al324.v4.3.6", "UDMPRO", "console"},
		{"US.bcm5334x.v7.1.26", "US24P250", "unifi"}, {"AF.v4.1.0", "AF5XHD", ""}, {"", "", ""},
	} {
		if got := (Device{Image: tc.image, Platform: tc.platform}).Family(); got != tc.want {
			t.Errorf("%s, %s: %q", tc.image, tc.platform, got)
		}
	}
}

func TestScanUbiquiti(t *testing.T) {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go RespondUbiquiti(c, func() []Device {
		return []Device{{MAC: "80:2A:A8:00:00:02", Identity: "b", IPv4: "10.0.0.2"}, {MAC: "80:2A:A8:00:00:01", Identity: "a", IPv4: "10.0.0.1"}}
	})
	got, err := ScanUbiquiti(context.Background(), Options{Wait: 300 * time.Millisecond, Targets: []string{c.LocalAddr().String()}, NoBroadcast: true})
	if err != nil || len(got) != 2 || got[0].Identity != "a" || got[0].From != "127.0.0.1" || got[1].IPv4 != "10.0.0.2" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestFill(t *testing.T) { // the answers of two versions of the protocol
	d := Device{MAC: "x", Identity: "roof"}
	d.fill(Device{MAC: "y", Version: "8.7", SSID: "s", UptimeSec: 5, New: true})
	if d != (Device{MAC: "x", Identity: "roof", Version: "8.7", SSID: "s", UptimeSec: 5, New: true}) {
		t.Errorf("%+v", d)
	}
}
