package syslog

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/snmp"
	"nettoolbox/internal/topology"
)

func text(s string) snmp.Value { return snmp.Value{Type: snmp.Octets, Bytes: []byte(s)} }
func num(n int) snmp.Value     { return snmp.Value{Type: snmp.Integer, Int: int64(n)} }

func (r *rig) trap(from string, m *snmp.Message, k *snmp.Keys) (answer []byte) {
	r.t.Helper()
	b, err := m.Encode(k)
	if err != nil {
		r.t.Fatal(err)
	}
	r.takeTrap(packet{netip.MustParseAddr(from), string(b), true, func(b []byte) { answer = b }})
	return answer
}

func v2(oid string, binds ...snmp.Bind) *snmp.Message {
	return &snmp.Message{Version: snmp.V2c, Community: "s3cret", PDU: snmp.NewTrap(snmp.TrapV2, 9, oid, 100, binds...)}
}

func link(down bool, index, admin int, more ...snmp.Bind) *snmp.Message {
	n := fmt.Sprint(index)
	oid := snmp.LinkUp
	if down {
		oid = snmp.LinkDown
	}
	return v2(oid, append([]snmp.Bind{{OID: ifEntry + "1." + n, Value: num(index)}, {OID: ifEntry + "7." + n, Value: num(admin)}, {OID: ifEntry + "8." + n, Value: num(2)}}, more...)...)
}

func (r *rig) newest() string {
	r.t.Helper()
	l := r.find(Query{Limit: 1}).Entries
	if len(l) == 0 {
		return ""
	}
	if l[0].App != trapApp {
		r.t.Errorf("%+v", l[0])
	}
	return l[0].Level + "|" + l[0].Text
}

func TestTrapWords(t *testing.T) {
	r := newRig(t)
	id := r.device("Switch", "snmp", "10.0.0.2", model.Facts{})
	r.last[id] = model.Snapshot{Interfaces: []model.Interface{{ID: "Gi1/0/1", Name: "to roof", Index: 10101}, {ID: "Gi1/0/2", Name: "Gi1/0/2", Index: 10102}}}
	gw := r.device("Gateway", "routeros", "10.0.0.1", model.Facts{})
	r.last[gw] = model.Snapshot{Interfaces: []model.Interface{{ID: "*1", Name: "ether1"}}}
	ip := snmp.Value{Type: snmp.IPAddress, Bytes: []byte{10, 9, 9, 9}}
	v1 := func(enterprise string, generic, specific int, binds ...snmp.Bind) *snmp.Message {
		return &snmp.Message{Version: snmp.V1, Community: "s3cret", PDU: snmp.PDU{Kind: snmp.TrapV1, V1: &snmp.V1Trap{Enterprise: enterprise, Agent: []byte{10, 0, 0, 2}, Generic: generic, Specific: specific}, Binds: binds}}
	}
	for _, x := range []struct {
		from string
		m    *snmp.Message
		want string
	}{
		{"10.0.0.2", link(true, 10101, 1), "warning|Port Gi1/0/1 (to roof) is down"},
		{"10.0.0.2", link(true, 10102, 2), "info|Port Gi1/0/2 was turned off"},
		{"10.0.0.2", link(false, 10102, 1), "info|Port Gi1/0/2 is up"},
		{"10.0.0.2", link(true, 7, 1), "warning|Port number 7 is down"},
		{"10.0.0.2", link(true, 7, 1, snmp.Bind{OID: ifEntry + "2.7", Value: text("GigabitEthernet7")}, snmp.Bind{OID: "1.3.6.1.4.1.9.2.2.1.1.20.7", Value: text("administratively down")}), "info|Port GigabitEthernet7 was turned off"},
		{"10.0.0.1", link(true, 1, 1, snmp.Bind{OID: ifXEntry + "1.1", Value: text("ether1")}), "warning|Port ether1 is down"},
		{"10.0.0.2", v1("1.3.6.1.4.1.9.1.1", 4, 0, snmp.Bind{OID: "1.3.6.1.4.1.9.2.1.5.0", Value: ip}), "warning|Somebody asked over SNMP with a wrong community or login: 10.9.9.9"},
		{"10.0.0.2", v1("1.3.6.1.4.1.318", 6, 5, snmp.Bind{OID: "1.3.6.1.4.1.318.2.3.3.0", Value: text("UPS: On battery power")}), "error|UPS: runs on battery: UPS: On battery power"},
		{"10.0.0.2", v1("1.3.6.1.2.1.33.2", 6, 4, snmp.Bind{OID: "1.3.6.1.2.1.33.1.2.3.0", Value: num(12)}), "info|UPS: alarm over"},
		{"10.0.0.2", v2("1.3.6.1.4.1.12356.101.6.0.5", snmp.Bind{OID: "1.3.6.1.4.1.12356.1.0", Value: text("FG100")}, snmp.Bind{OID: "1.3.6.1.4.1.12356.2.0", Value: num(5)}), "info|Fortinet trap 1.3.6.1.4.1.12356.101.6.0.5: FG100, 1.3.6.1.4.1.12356.2.0=5"},
		{"10.0.0.2", v2("1.3.6.1.4.1.999999.1", snmp.Bind{OID: "1.2.3", Value: text("a\tb\nc")}), "info|Trap 1.3.6.1.4.1.999999.1: a b c"},
	} {
		r.trap(x.from, x.m, nil)
		if got := r.newest(); got != x.want {
			t.Errorf("got  %s\nwant %s", got, x.want)
		}
	}
	if l := r.find(Query{Text: "s3cret"}).Entries; len(l) > 0 {
		t.Error("the community is in the log")
	}

	// Of nobody known; passed on for a known one; not a trap at all.
	n := len(r.find(Query{}).Entries)
	r.trap("9.9.9.9", link(true, 1, 1), nil)
	r.takeTrap(packet{from: netip.MustParseAddr("10.0.0.2"), text: "nonsense"})
	r.trap("10.0.0.2", &snmp.Message{Version: snmp.V2c, PDU: snmp.PDU{Kind: snmp.Get}}, nil)
	if o := r.Receiver().Others; len(o) != 1 || o[0].Text != "Port number 1 is down" || len(r.find(Query{}).Entries) != n {
		t.Errorf("%+v", o)
	}
	r.trap("9.9.9.8", v1("1.3.6.1.4.1.9", 0, 0), nil)
	if l := r.find(Query{}).Entries; len(l) != n+1 || l[0].Device != id || l[0].Text != "Started" {
		t.Errorf("%+v", l[0])
	}

	// A text somebody waits for; an inform is answered.
	r.SaveWatch(Watch{Name: "UPS", Text: "on battery", Quiet: 1})
	in := v2("1.3.6.1.2.1.33.2.1")
	in.PDU.Kind = snmp.Inform
	a, err := snmp.Decode(r.trap("10.0.0.2", in, nil))
	if err != nil || a.PDU.Kind != snmp.Response || a.PDU.RequestID != 9 || len(a.PDU.Binds) != 2 {
		t.Errorf("%+v %v", a, err)
	}
	if len(r.told) != 1 || r.told[0] != "UPS: UPS: runs on battery" {
		t.Error(r.told)
	}
	if r.trap("9.9.9.9", in, nil) != nil {
		t.Error("a stranger is answered")
	}
}

func TestTrapV3(t *testing.T) {
	r := newRig(t)
	sec := snmp.Security{User: "watch", Auth: "SHA-256", AuthPassword: "signature-1", Priv: "AES", PrivPassword: "encryption-1"}
	add := func(host string, conf map[string]any, secret map[string]string) string {
		d, err := r.Store.Create(inventory.Input{Name: host, Driver: "snmp", Host: host, Config: conf, Secrets: secret})
		if err != nil {
			t.Fatal(err)
		}
		r.look()
		return d.ID
	}
	id := add("10.0.0.3", map[string]any{"version": "v3", "username": "watch", "auth": "SHA-256", "priv": "AES"}, map[string]string{"authPassword": "signature-1", "privPassword": "encryption-1"})
	add("10.0.0.4", map[string]any{"version": "v2c"}, map[string]string{"community": "x"})
	r.device("Router", "routeros", "10.0.0.5", model.Facts{})
	engine := []byte{0x80, 0, 0x1f, 0x88, 4, 'a', 'b'}
	send := func(from string, s snmp.Security, flags byte, engine []byte) string {
		m := &snmp.Message{Version: snmp.V3, ID: 4, Flags: flags, EngineID: engine, Boots: 2, Time: 77, User: s.User, ContextEngine: engine, PDU: snmp.NewTrap(snmp.TrapV2, 4, snmp.ColdStart, 1)}
		r.clock = r.clock.Add(2 * time.Second)
		before := len(r.find(Query{}).Entries)
		r.trap(from, m, s.Keys(engine))
		if len(r.find(Query{}).Entries) > before {
			return "kept"
		}
		for _, o := range r.Receiver().Others {
			if o.Address == from {
				return o.Why
			}
		}
		return ""
	}
	other := sec
	other.AuthPassword = "signature-2"
	who := sec
	who.User = "else"
	for _, x := range []struct {
		from   string
		sec    snmp.Security
		flags  byte
		engine []byte
		want   string
	}{
		{"10.0.0.3", other, 3, engine, "does not fit the passwords"},
		{"10.0.0.3", who, 3, engine, "user of the trap"},
		{"10.0.0.3", sec, 1, engine, "not signed or encrypted"},
		{"10.0.0.3", sec, 0, nil, "informs"},
		{"10.0.0.4", sec, 3, engine, "watched over SNMP v3"},
		{"10.0.0.5", sec, 3, engine, "Let it send v2c"},
		{"10.0.0.6", sec, 3, engine, "No device"},
		{"10.0.0.3", sec, 3, engine, "kept"},
		{"10.0.0.3", sec, 3, engine, "kept"},
	} {
		if got := send(x.from, x.sec, x.flags, x.engine); !strings.Contains(got, x.want) {
			t.Errorf("%s %v %d: %q, want %q", x.from, x.sec.User, x.flags, got, x.want)
		}
	}
	if l := r.find(Query{}).Entries; len(l) != 2 || l[0].Device != id || l[0].Text != "Started" {
		t.Errorf("%+v", l)
	}
	for _, o := range r.Receiver().Others {
		if o.Address == "10.0.0.3" {
			t.Errorf("still told: %+v", o)
		}
	}
	r.look()
	if o := r.Receiver().Others; len(o) != 3 {
		t.Errorf("%+v", o)
	}
}

func TestPorts(t *testing.T) {
	r := newRig(t)
	id := r.device("Switch", "snmp", "10.0.0.2", model.Facts{})
	r.device("Hall", "routeros", "10.0.0.20", model.Facts{})
	ports := func(at time.Time, up ...bool) {
		r.last[id] = model.Snapshot{State: model.StateOnline, CheckedAt: at, Interfaces: []model.Interface{
			{ID: "Gi1", Name: "Gi1", Index: 1, Up: up[0]}, {ID: "Gi2", Name: "roof", Index: 2, Up: up[1]}, {ID: "Gi3", Name: "Gi3", Index: 3, Up: up[2]}}}
	}
	ports(r.clock, true, true, true)
	r.ends = map[string]map[string]topology.End{id: {"Gi1": {ID: "hall", Name: "ap-hall"}, "roof": {ID: "gw", Name: "gw"}}}
	say := func(want string) {
		t.Helper()
		if r.bad[id] != want {
			t.Errorf("%q, want %q", r.bad[id], want)
		}
	}
	from := "10.0.0.2"
	r.trap(from, link(true, 3, 1), nil) // a computer
	say("")
	if r.polls != 1 {
		t.Error(r.polls)
	}
	r.trap(from, link(true, 1, 1), nil)
	say("Port to ap-hall (Gi1) is down")
	first := r.clock
	r.clock = r.clock.Add(10 * time.Second)
	r.trap(from, link(true, 1, 1), nil) // told twice
	r.trap(from, link(true, 2, 1), nil)
	say("Ports to ap-hall (Gi1) and gw (Gi2) are down")
	if r.again != 1 || !r.since[id].Equal(first) || r.polls != 2 {
		t.Error(r.again, r.since[id], r.polls)
	}

	r.readAgain(r.clock)
	r.readAgain(r.clock.Add(pollAgain))
	r.readAgain(r.clock.Add(time.Hour))
	if r.polls != 3 { // once more for the last trap
		t.Error(r.polls)
	}

	// The program is started again; it still knows.
	r.bad = map[string]string{}
	r.reopen(r.Store)
	say("Ports to ap-hall (Gi1) and gw (Gi2) are down")
	r.trap(from, link(false, 2, 1), nil)
	say("Port to ap-hall (Gi1) is down")

	// The trap that it is up was lost: a reading says so, but not one right after the trap.
	ports(r.clock.Add(time.Second), true, true, true)
	r.checkPorts()
	say("Port to ap-hall (Gi1) is down")
	ports(r.clock.Add(2*time.Minute), false, true, true)
	r.checkPorts()
	say("Port to ap-hall (Gi1) is down")
	ports(r.clock.Add(2*time.Minute), true, true, true)
	r.checkPorts()
	say("")
	if len(r.down) != 0 {
		t.Error(r.down)
	}

	// Turned off on purpose, and away because we restart what is behind it.
	r.trap(from, link(true, 1, 2), nil)
	say("")
	ports(r.clock, true, true, true)
	r.soon["hall"] = true
	r.trap(from, link(true, 1, 1), nil)
	say("")
	delete(r.soon, "hall")
	r.checkPorts()
	say("Port to ap-hall (Gi1) is down")
	if _, err := r.Store.Delete(id); err != nil {
		t.Fatal(err)
	}
	r.checkPorts()
	if len(r.down) != 0 {
		t.Error("of a device that was removed")
	}
}

func TestReceiveTraps(t *testing.T) {
	r := newRig(t)
	r.device("A", "rutos", "127.0.0.1", model.Facts{})
	r.Service.now = time.Now
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	at := freePort(t)
	if err := r.SetSettings(Settings{Port: 514, Days: 1, MB: 20, Traps: true, TrapPort: at}); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", at))
	if err != nil {
		t.Fatal(err)
	}
	m := v2(snmp.WarmStart)
	m.PDU.Kind = snmp.Inform
	b, _ := m.Encode(nil)
	buf := make([]byte, 1500)
	for i := range 100 { // until the port is open
		c.Write(b)
		c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		if n, err := c.Read(buf); err == nil {
			if a, err := snmp.Decode(buf[:n]); err != nil || a.PDU.RequestID != 9 {
				t.Error(a, err)
			}
			break
		} else if i == 99 {
			t.Fatal("no answer to an inform", r.Receiver().TrapFault)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s := r.State(func(string) bool { return true }); !s.On || s.Fault != "" || len(s.Heard) != 1 {
		t.Errorf("%+v", s)
	}
	// Somebody has the port for IPv4 only.
	u, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	r.SetSettings(Settings{Port: 514, Days: 1, MB: 20, Traps: true, TrapPort: u.LocalAddr().(*net.UDPAddr).Port})
	for i := 0; !strings.Contains(r.Receiver().TrapFault, "Another program"); i++ {
		if i > 200 {
			t.Fatal("no word about it: ", r.Receiver().TrapFault)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}
