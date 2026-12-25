package discovery

import (
	"context"
	"net"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestDecode(t *testing.T) {
	in := Device{MAC: "48:A9:8A:10:00:02", Identity: "core-rb5009", Version: "7.16.1 (stable)", Platform: "MikroTik",
		Board: "RB5009UG+S+", SoftwareID: "ABCD-1234", Interface: "bridge", IPv4: "192.168.88.1", IPv6: "fe80::4aa9:8aff:fe10:2",
		UptimeSec: 795600}
	got, ok := Decode(Encode(in, 7))
	if !ok || got != in {
		t.Fatalf("got %+v", got)
	}
	if _, ok := Decode([]byte{0, 0, 0, 0}); ok {
		t.Error("a probe is not a device")
	}
	// Cut short, and a length past the end: what fits is kept, nothing panics.
	b := Encode(in, 1)
	for n := range b {
		Decode(b[:n])
	}
	bad := append(Encode(Device{Identity: "x\x00\x1b[31my"}, 1), 0, 5, 0xff, 0xff)
	if d, _ := Decode(bad); d.Identity != "x[31my" {
		t.Errorf("identity %q", d.Identity)
	}
}

// ours leaves out the routers of the network the test runs in: they tell of themselves now and then.
func ours(list []Device) []Device {
	return slices.DeleteFunc(list, func(d Device) bool { return d.From != "127.0.0.1" })
}

func TestScan(t *testing.T) {
	var conns []string
	for _, d := range []Device{
		{MAC: "48:A9:8A:20:00:01", Identity: "sw-floor2", IPv4: "192.168.88.2", Board: "CRS326-24G-2S+"},
		{MAC: "48:A9:8A:10:00:02", Identity: "core", IPv4: "192.168.88.1"},
	} {
		c, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		go Respond(c, func() Device { return d })
		conns = append(conns, c.LocalAddr().String())
	}
	// The second answers twice (two targets): one entry.
	ctx := context.Background()
	got, err := Scan(ctx, Options{Wait: 300 * time.Millisecond, Targets: append(conns, conns[1]), NoBroadcast: true})
	if err != nil {
		t.Fatal(err)
	}
	if got = ours(got); len(got) != 2 || got[0].Identity != "core" || got[1].Board != "CRS326-24G-2S+" || got[0].From != "127.0.0.1" {
		t.Fatalf("found %+v", got)
	}
	// Cancelled: back at once.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	start := time.Now()
	Scan(cctx, Options{Wait: 5 * time.Second, NoBroadcast: true})
	if time.Since(start) > time.Second {
		t.Error("a cancelled scan waited")
	}
}

// WinBox, or another NetToolBox, has the port open as well: an answer to it reaches only one of them.
func TestScanSharedPort(t *testing.T) {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go Respond(c, func() Device { return Device{MAC: "48:A9:8A:10:00:02", Identity: "core"} })
	lc := net.ListenConfig{Control: control}
	for range 8 {
		other, err := lc.ListenPacket(context.Background(), "udp4", ":"+strconv.Itoa(Port))
		if err != nil {
			t.Skip("the port is taken: ", err)
		}
		defer other.Close()
	}
	got, err := Scan(context.Background(), Options{Wait: 300 * time.Millisecond, Targets: []string{c.LocalAddr().String()}, NoBroadcast: true})
	if got = ours(got); err != nil || len(got) != 1 {
		t.Errorf("found %+v, %v", got, err)
	}
}
