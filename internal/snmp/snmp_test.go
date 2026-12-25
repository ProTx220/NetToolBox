package snmp_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/snmp"
	"nettoolbox/internal/snmp/snmptest"
)

var bg = context.Background()

func serve(t *testing.T, a *snmptest.Agent) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go a.Serve(pc)
	return pc.LocalAddr().String()
}

func client(t *testing.T, o snmp.Options) *snmp.Client {
	t.Helper()
	if o.Wait == 0 {
		o.Wait = 150 * time.Millisecond
	}
	c, err := snmp.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func objects() map[string]snmp.Value {
	out := map[string]snmp.Value{
		"1.3.6.1.2.1.1.1.0":  snmptest.Text("A switch\r\n"),
		"1.3.6.1.2.1.1.2.0":  snmptest.OID("1.3.6.1.4.1.4294967295.1"),
		"1.3.6.1.2.1.1.3.0":  snmptest.Ticks(time.Hour),
		"1.3.6.1.2.1.31.1.6": snmptest.Count64(1 << 63),
		"1.3.6.1.2.1.99.1.0": snmptest.Int(-40),
	}
	for i := 1; i <= 120; i++ {
		out[fmt.Sprintf("1.3.6.1.2.1.2.2.1.2.%d", i)] = snmptest.Text(fmt.Sprintf("port %d", i))
		out[fmt.Sprintf("1.3.6.1.2.1.2.2.1.10.%d", i)] = snmptest.Count32(4_000_000_000 + uint64(i))
	}
	return out
}

func check(t *testing.T, what string, c *snmp.Client, old bool) {
	t.Helper()
	got, err := c.Get(bg, "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.77.0", "1.3.6.1.2.1.1.2.0", "1.3.6.1.2.1.31.1.6", "1.3.6.1.2.1.99.1.0")
	if err != nil {
		t.Errorf("%s: %v", what, err)
		return
	}
	if got["1.3.6.1.2.1.1.1.0"].Text() != "A switch" || got["1.3.6.1.2.1.1.2.0"].OID != "1.3.6.1.4.1.4294967295.1" ||
		got["1.3.6.1.2.1.99.1.0"].Int != -40 || got["1.3.6.1.2.1.77.0"].Exists() || !old && got["1.3.6.1.2.1.31.1.6"].Uint != 1<<63 {
		t.Errorf("%s: %+v", what, got)
	}
	rows, err := c.Walk(bg, "1.3.6.1.2.1.2.2.1.2", 1000)
	if err != nil || len(rows) != 120 || rows[1].Index != "2" || rows[119].Value.Text() != "port 120" {
		t.Errorf("%s: %v, %d rows", what, err, len(rows))
	}
	if rows, err = c.Walk(bg, "1.3.6.1.2.1.2.2.1.10", 30); err != nil || len(rows) != 30 || rows[29].Value.Uint != 4_000_000_030 {
		t.Errorf("%s: %v, %d rows", what, err, len(rows))
	}
	if rows, err = c.Walk(bg, "1.3.6.1.2.1.99", 30); err != nil || len(rows) != 1 { // the last of all
		t.Errorf("%s: %v, %d rows", what, err, len(rows))
	}
}

func TestVersions(t *testing.T) {
	a := &snmptest.Agent{Community: "secret", Objects: objects}
	at := serve(t, a)
	for _, v := range []int{snmp.V1, snmp.V2c} {
		check(t, fmt.Sprint("v", v), client(t, snmp.Options{Address: at, Version: v, Community: "secret"}), v == snmp.V1)
	}
	c := client(t, snmp.Options{Address: at, Version: snmp.V2c, Community: "wrong", Wait: 20 * time.Millisecond})
	if _, err := c.Get(bg, "1.3.6.1.2.1.1.1.0"); !errors.Is(err, snmp.ErrTimeout) {
		t.Error(err)
	}
	small := &snmptest.Agent{Community: "x", Objects: objects, MaxSize: 300}
	check(t, "too big", client(t, snmp.Options{Address: serve(t, small), Version: snmp.V2c, Community: "x"}), false)
	lost := &snmptest.Agent{Community: "x", Objects: objects, Fragile: 500}
	check(t, "long answers are lost", client(t, snmp.Options{Address: serve(t, lost), Version: snmp.V2c, Community: "x", Wait: 30 * time.Millisecond}), false)
}

func TestV3(t *testing.T) {
	users := []snmp.Security{{User: "open"}}
	for _, auth := range snmp.AuthNames() {
		users = append(users, snmp.Security{User: auth, Auth: auth, AuthPassword: "signature 1"})
		for _, priv := range snmp.PrivNames() {
			users = append(users, snmp.Security{User: auth + priv, Auth: auth, AuthPassword: "signature 1", Priv: priv, PrivPassword: "encryption 2"})
		}
	}
	a := &snmptest.Agent{Users: users, Objects: objects}
	at := serve(t, a)
	for _, u := range users {
		check(t, u.User, client(t, snmp.Options{Address: at, Version: snmp.V3, Security: u}), false)
	}

	u := users[2]
	for what, change := range map[string]func(*snmp.Security){
		"no such user":                   func(u *snmp.Security) { u.User = "nobody" },
		"wrong signature password":       func(u *snmp.Security) { u.AuthPassword = "another 1" },
		"wrong encryption password":      func(u *snmp.Security) { u.PrivPassword = "another 2" },
		"does not sign or encrypt like ": func(u *snmp.Security) { u.Priv, u.PrivPassword = "", "" },
	} {
		x := u
		change(&x)
		if _, err := client(t, snmp.Options{Address: at, Version: snmp.V3, Security: x}).Get(bg, "1.3.6.1.2.1.1.1.0"); !errors.Is(err, snmp.ErrAuth) || !strings.Contains(err.Error(), what) {
			t.Errorf("%s: %v", what, err)
		}
	}

	// After a restart its clock is another one, and nobody notices.
	c := client(t, snmp.Options{Address: at, Version: snmp.V3, Security: u})
	check(t, "before", c, false)
	a.Restart()
	check(t, "after a restart", c, false)

	for _, bad := range []snmp.Security{{}, {User: "x", Priv: "AES", PrivPassword: "12345678"}, {User: "x", Auth: "SHA", AuthPassword: "short"}, {User: "x", Auth: "ROT13", AuthPassword: "12345678"}} {
		if _, err := snmp.New(snmp.Options{Version: snmp.V3, Security: bad}); err == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
}

func TestAway(t *testing.T) {
	a := &snmptest.Agent{Community: "x", Objects: objects}
	c := client(t, snmp.Options{Address: serve(t, a), Version: snmp.V2c, Community: "x", Wait: 30 * time.Millisecond})
	check(t, "there", c, false)
	a.Silence(true)
	if _, err := c.Walk(bg, "1.3.6.1.2.1.2", 100); !errors.Is(err, snmp.ErrTimeout) {
		t.Error(err)
	}
	a.Silence(false)
	n := a.Asked()
	check(t, "back", c, false)
	if n = a.Asked() - n; n > 20 { // it asks for many rows at once again
		t.Errorf("%d questions", n)
	}
	ctx, cancel := context.WithCancel(bg)
	a.Silence(true)
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := c.Get(ctx, "1.3.6.1.2.1.1.1.0"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}

	pc, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	addr := pc.LocalAddr().String()
	pc.Close()
	start := time.Now()
	_, err := client(t, snmp.Options{Address: addr, Version: snmp.V2c, Wait: time.Second}).Get(bg, "1.3.6.1.2.1.1.1.0")
	if !errors.Is(err, snmp.ErrRefused) || time.Since(start) > 900*time.Millisecond {
		t.Error(err, time.Since(start))
	}
}

func TestBroken(t *testing.T) {
	u := snmp.Security{User: "u", Auth: "SHA", AuthPassword: "12345678", Priv: "AES", PrivPassword: "12345678"}
	k := u.Keys([]byte("engine"))
	whole := [][]byte{}
	for _, m := range []*snmp.Message{
		{Version: snmp.V2c, Community: "x", PDU: snmp.PDU{Kind: snmp.Response, Binds: []snmp.Bind{{OID: "1.3.6.1", Value: snmptest.Text("abc")}, {OID: "2.999.3", Value: snmptest.OID("1.0.8802")}}}},
		{Version: snmp.V3, Flags: 3, User: "u", EngineID: []byte("engine"), PDU: snmp.PDU{Kind: snmp.Response, Binds: []snmp.Bind{{OID: "1.3.6.1", Value: snmptest.Int(5)}}}},
	} {
		b, err := m.Encode(k)
		if err != nil {
			t.Fatal(err)
		}
		r, err := snmp.Decode(b)
		if err != nil || r.Open(k) != nil || len(r.PDU.Binds) != len(m.PDU.Binds) || r.PDU.Binds[0].OID != "1.3.6.1" {
			t.Fatalf("%v %+v", err, r)
		}
		if len(r.PDU.Binds) == 2 && (r.PDU.Binds[1].OID != "2.999.3" || r.PDU.Binds[1].Value.OID != "1.0.8802") {
			t.Errorf("%+v", r.PDU.Binds)
		}
		whole = append(whole, b)
	}
	// Whatever is changed or cut off, nothing falls over, and what was signed does not pass.
	for n, b := range whole {
		for i := range b {
			for _, x := range []byte{0, 1, 0x7f, 0x80, 0x84, 0xff} {
				c := append([]byte{}, b...)
				c[i] ^= x
				if r, err := snmp.Decode(c); err == nil && r.Open(k) == nil && n == 1 && x != 0 && r.Flags&1 != 0 {
					t.Fatalf("changed byte %d passed", i)
				}
			}
			if _, err := snmp.Decode(b[:i]); err == nil {
				t.Fatalf("half a message of %d bytes passed", i)
			}
		}
	}
}

func TestCompare(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want int
	}{{"1.3.6.2", "1.3.6.10", -1}, {"1.3.6", "1.3.6.0", -1}, {"1.3.6.1", "1.3.6.1", 0}, {"1.3.7", "1.3.6.9", 1}} {
		if got := snmp.Compare(x.a, x.b); got != x.want {
			t.Errorf("%s %s: %d", x.a, x.b, got)
		}
	}
}
