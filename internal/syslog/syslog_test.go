package syslog

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "nettoolbox/internal/drivers/routeros"
	_ "nettoolbox/internal/drivers/rutos"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/topology"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		// RouterOS: remote-log-format default, syslog, iso8601, cef
		"system,error,critical login failure for user guest from 192.168.88.17 via ssh":                                                                                            "2||system|login failure for user guest from 192.168.88.17 via ssh",
		"firewall,info input: in:ether1 out:(unknown 0), proto TCP":                                                                                                                "6||firewall|input: in:ether1 out:(unknown 0), proto TCP",
		"wireless,info AA:BB:CC:00:11:22@wlan1: disconnected, received deauth":                                                                                                     "6||wireless|AA:BB:CC:00:11:22@wlan1: disconnected, received deauth",
		"<27>Nov 18 10:43:49 MikroTik login failure for user guest from 192.168.88.17 via ssh":                                                                                     "3|MikroTik||login failure for user guest from 192.168.88.17 via ssh",
		"<30>2025-03-16T17:48:26.0000+0200 mt-hap log action changed by admin":                                                                                                     "6|mt-hap||log action changed by admin",
		"<30>Nov  8 10:43:49 gw system,info,account user admin logged in":                                                                                                          "6|gw|system,account|user admin logged in",
		`Nov 18 10:43:49 MikroTik CEF:0|MikroTik|CHR QEMU (i440FX + PIIX, 1996)|7.25.1|10|system,error,critical|High|dvchost=MikroTik dvc=192.168.88.30 msg=login failure for a=b`: "2|MikroTik|system|login failure for a=b",
		// OpenWrt with and without a name
		"<30>Dec 23 10:00:00 Teltonika-RUT955 dnsmasq-dhcp[1234]: DHCPACK(br-lan) 192.168.1.5": "6|Teltonika-RUT955|dnsmasq-dhcp|DHCPACK(br-lan) 192.168.1.5",
		"<4>Dec 23 10:00:00 kernel: [ 12.5] eth0: link down":                                   "4||kernel|[ 12.5] eth0: link down",
		// UniFi, old and new
		`<30>("U7P,0418d6809ce2,v3.7.11.5131") hostapd: ath4: STA 34:02:86:45:8e:e0 IEEE 802.11: disassociated`:                                                           "6||hostapd|ath4: STA 34:02:86:45:8e:e0 IEEE 802.11: disassociated|0418d6809ce2",
		"<30>Dec 23 10:00:00 U6-Pro,AABBCCDDEEFF,U6-Pro-6.7.31+15618: hostapd[99]: wifi0ap0: up":                                                                          "6|U6-Pro|hostapd|wifi0ap0: up|aabbccddeeff",
		"<30>Dec 23 10:00:00 APHall f091234518f6,UAP-AC-Pro-Gen2-6.2.49+14111: /usr/sbin/hostapd[1]: ath0: up":                                                            "6|APHall|hostapd|ath0: up|f091234518f6",
		`<14>Dec 23 10:00:00 Dream-Machine CEF:0|Ubiquiti|UniFi Network|9.4.19|544|Admin Accessed|5|src=10.0.0.5 UNIFIhost=Office msg=anna opened the console suser=anna`: "4|Dream-Machine|UniFi Network|Admin Accessed: anna opened the console",
		// RFC 5424
		`<165>1 2026-12-23T10:43:49.003Z box app 77 ID47 [x@1 a="\"]" b="2"][y@1] An event`: "5|box|app|An event",
		"<34>1 2026-12-23T10:43:49Z - su - - - 'su root' failed":                            "2||su|'su root' failed",
		// anything else is text
		"hello":               "6|||hello",
		"<999>x":              "6|||<999>x",
		"<13>\x1b[31mred\x00": "5|||[31mred",
		"1 apple a day":       "6|||1 apple a day",
		"":                    "6|||",
	} {
		m := parse(in, netip.Addr{})
		got := fmt.Sprintf("%d|%s|%s|%s", m.level, m.host, m.app, m.text)
		if m.mac != "" {
			got += "|" + m.mac
		}
		if got != want {
			t.Errorf("%q:\n got %s\nwant %s", in, got, want)
		}
	}
	if m := parse(strings.Repeat("ж", 5000), netip.Addr{}); len(m.text) > maxText+3 || !strings.HasSuffix(m.text, "ж…") {
		t.Errorf("%d", len(m.text))
	}
}

type rig struct {
	*Service
	t     *testing.T
	dir   string
	clock time.Time
	mu    sync.Mutex
	last  map[string]model.Snapshot
	told  []string
	polls int
	bad   map[string]string
	since map[string]time.Time
	again int
	soon  map[string]bool // restarts we asked for
	ends  map[string]map[string]topology.End
}

func (r *rig) Last(id string) model.Snapshot { return r.last[id] }
func (r *rig) Event(id, kind, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.told = append(r.told, text)
}

func (r *rig) PollSoon([]string)       { r.polls++ }
func (r *rig) Renew(string, string)    { r.again++ }
func (r *rig) Expected(id string) bool { return r.soon[id] }
func (r *rig) Trouble(id, kind, text string, since time.Time) {
	r.bad[id], r.since[id] = text, since
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), clock: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), last: map[string]model.Snapshot{},
		bad: map[string]string{}, since: map[string]time.Time{}, soon: map[string]bool{}}
	box, err := secrets.Open(r.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := inventory.Open(r.dir, box)
	if err != nil {
		t.Fatal(err)
	}
	r.reopen(store)
	return r
}

func (r *rig) reopen(store *inventory.Store) {
	s, err := New(r.dir, Deps{Store: store, Monitor: r, Alerts: r, Ends: func() map[string]map[string]topology.End { return r.ends }})
	if err != nil {
		r.t.Fatal(err)
	}
	s.now = func() time.Time { return r.clock }
	r.Service = s
	r.t.Cleanup(func() { s.log.close() })
}

func (r *rig) device(name, driver, host string, f model.Facts, addrs ...string) string {
	r.t.Helper()
	d, err := r.Store.Create(inventory.Input{Name: name, Driver: driver, Host: host, Site: "Lviv", Config: map[string]any{"username": "a"}, Secrets: map[string]string{"password": "b", "community": "c"}})
	if err != nil {
		r.t.Fatal(err)
	}
	r.last[d.ID] = model.Snapshot{Facts: &f, Interfaces: []model.Interface{{Addrs: addrs}}}
	r.look()
	return d.ID
}

func (r *rig) send(from, text string) { r.take(packet{from: netip.MustParseAddr(from), text: text}) }

func (r *rig) find(q Query) Page {
	r.t.Helper()
	if q.Limit == 0 {
		q.Limit = 100
	}
	p, err := r.Search(q)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func TestWhose(t *testing.T) {
	r := newRig(t)
	gw := r.device("Gateway", "routeros", "10.0.0.1:8728", model.Facts{Hostname: "gw", MAC: "AA:BB:CC:00:00:01"}, "192.168.1.1/24")
	a := r.device("Shop A", "rutos", "https://203.0.113.5:8443", model.Facts{Hostname: "shop-a"}, "192.168.1.1/24", "172.16.0.2/24")
	b := r.device("Shop B", "rutos", "http://203.0.113.5:8444", model.Facts{Hostname: "Shop B router"})
	for _, x := range []struct{ from, text, want string }{
		{"10.0.0.1", "system,info hello", gw},
		{"::ffff:10.0.0.1", "system,info hello", gw},
		{"172.16.0.2", "<30>Dec 23 10:00:00 other: x", a}, // the address of an interface
		{"192.168.1.1", "system,info hello", ""},          // which two of them have
		{"192.168.1.1", "<30>Dec 23 10:00:00 shop-a app: x", a},
		{"203.0.113.5", "<30>Dec 23 10:00:00 SHOP-A app: x", a}, // two behind one address
		{"203.0.113.5", "<30>Dec 23 10:00:00 Shop B router app: x", b},
		{"203.0.113.5", "<30>Dec 23 10:00:00 app: x", ""},
		{"10.0.0.1", "<30>Dec 23 10:00:00 shop-a app: x", a}, // behind the gateway
		{"10.0.0.1", "<30>Dec 23 10:00:00 printer app: x", gw},
		{"8.8.8.8", "<30>Dec 23 10:00:00 x,aabbcc000001,y-1: app: x", gw},
		{"8.8.8.8", "system,info hello", ""},
	} {
		n := len(r.find(Query{}).Entries)
		r.send(x.from, x.text)
		got := ""
		if l := r.find(Query{}).Entries; len(l) > n {
			got = l[0].Device
			if strings.HasPrefix(x.text, "<") && (l[0].App != "app" && l[0].App != "other" || l[0].Text != "x") && got != gw {
				t.Errorf("%q: %+v", x.text, l[0])
			}
		}
		if got != x.want {
			t.Errorf("%s %q: %q, want %q", x.from, x.text, got, x.want)
		}
	}
	o := r.Receiver().Others
	if len(o) != 3 || r.State(func(string) bool { return true }).Heard[a].Count != 4 {
		t.Errorf("%+v %+v", o, r.heard[a])
	}
	r.device("New", "rutos", "8.8.8.8", model.Facts{})
	if o := r.Receiver().Others; len(o) != 2 {
		t.Errorf("still a stranger: %+v", o)
	}
}

func TestChain(t *testing.T) { // of the firewall, in a message without topics
	r := newRig(t)
	r.device("Gateway", "routeros", "10.0.0.1", model.Facts{Hostname: "Main router"})
	r.send("10.0.0.1", "<30>Nov 18 10:43:49 Main router input: in:ether1 out:(unknown 0)")
	r.send("10.0.0.1", "<30>Nov 18 10:43:49 gw input: in:ether1")
	l := r.find(Query{}).Entries
	if l[1].App != "" || l[1].Text != "input: in:ether1 out:(unknown 0)" || l[0].Text != "input: in:ether1" {
		t.Errorf("%+v", l)
	}
}

func TestSearch(t *testing.T) {
	r := newRig(t)
	r.log.max = 4000
	a := r.device("A", "routeros", "10.0.0.1", model.Facts{})
	b := r.device("B", "routeros", "10.0.0.2", model.Facts{})
	begin := r.clock
	for i := range 400 {
		r.clock = begin.Add(time.Duration(i) * time.Minute)
		from, level := "10.0.0.1", "info"
		if i%10 == 0 {
			from = "10.0.0.2"
		}
		if i%100 == 0 {
			level = "error"
		}
		r.send(from, fmt.Sprintf("dhcp,%s Lease %d Given", level, i))
		if i%7 == 0 {
			r.log.flush()
		}
	}
	if len(r.log.parts) < 5 {
		t.Fatalf("%d parts", len(r.log.parts))
	}
	r.log.packing.Wait()
	if z, _ := filepath.Glob(filepath.Join(r.dir, "syslog", "*.gz")); len(z) != len(r.log.parts)-1 {
		t.Errorf("%d squeezed of %d", len(z), len(r.log.parts))
	}
	// Page by page nothing is missing or twice.
	n, q := 399, Query{Limit: 33}
	for {
		p := r.find(q)
		for _, e := range p.Entries {
			if e.Text != fmt.Sprintf("Lease %d Given", n) || !e.Time.Equal(begin.Add(time.Duration(n)*time.Minute)) {
				t.Fatalf("%d: %+v", n, e)
			}
			n--
		}
		if p.Next == "" {
			break
		}
		q.Cursor = p.Next
	}
	if n != -1 {
		t.Errorf("ended at %d", n)
	}
	count := func(q Query) int { return len(r.find(q).Entries) }
	q = Query{Limit: 1000}
	if k := count(q); k != 400 {
		t.Error(k)
	}
	q.Sees = func(id string) bool { return id == b }
	if k := count(q); k != 40 {
		t.Error(k)
	}
	q.Level = "error"
	if k := count(q); k != 4 {
		t.Error(k)
	}
	if k := count(Query{Limit: 1000, Text: "lease 39"}); k != 11 {
		t.Error(k)
	}
	if k := count(Query{Limit: 1000, Since: begin.Add(10 * time.Minute), Until: begin.Add(20 * time.Minute)}); k != 11 {
		t.Error(k)
	}
	if _, err := r.Search(Query{Cursor: "x"}); err == nil {
		t.Error("a cursor of nonsense")
	}

	// After a start that followed a cut: the broken line is gone, the rest is there.
	r.log.close()
	last := r.log.path(r.log.parts[len(r.log.parts)-1])
	f, _ := os.OpenFile(last, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("1234\tab")
	f.Close()
	r.reopen(r.Store)
	r.log.max = 4000
	r.send("10.0.0.1", "system,info up again")
	if p := r.find(Query{Limit: 2}); p.Entries[0].Text != "up again" || p.Entries[1].Text != "Lease 399 Given" || p.Entries[0].Device != a {
		t.Errorf("%+v", p.Entries)
	}

	// The old goes, by age and by size.
	r.log.tidy(r.clock, 2*time.Hour, 1<<30)
	if k := count(Query{Limit: 1000}); k < 121 || k > 220 {
		t.Errorf("%d left", k)
	}
	r.log.tidy(r.clock, 1000*time.Hour, 1)
	if len(r.log.parts) != 1 || r.find(Query{Limit: 1}).Entries[0].Text != "up again" {
		t.Errorf("%+v", r.log.parts)
	}
}

func TestLimit(t *testing.T) {
	r := newRig(t)
	id := r.device("A", "routeros", "10.0.0.1", model.Facts{})
	for range burst + 50 {
		r.send("10.0.0.1", "system,info flood")
	}
	h := r.State(func(string) bool { return true }).Heard[id]
	if h.Count != burst || h.Dropped != 50 {
		t.Errorf("%+v", h)
	}
	r.clock = r.clock.Add(time.Second)
	r.send("10.0.0.1", "system,info calm")
	if r.heard[id].count != burst+1 {
		t.Error("still held")
	}
	for i := range 200 {
		r.send(fmt.Sprintf("9.9.9.%d", i), "x")
	}
	if len(r.others) != maxOthers {
		t.Error(len(r.others))
	}
}

func TestWatch(t *testing.T) {
	r := newRig(t)
	r.device("A", "routeros", "10.0.0.1", model.Facts{})
	for _, bad := range []Watch{{Text: "x", Quiet: 1}, {Name: "x", Quiet: 1}, {Name: "x", Text: "y"}, {Name: "x", Text: "y", Quiet: 1, Level: "z"}, {ID: "no", Name: "x", Text: "y", Quiet: 1}} {
		if _, err := r.SaveWatch(bad); err == nil {
			t.Errorf("taken: %+v", bad)
		}
	}
	w, err := r.SaveWatch(Watch{Name: "Failed logins", Text: "Login Failure", Quiet: 30})
	if err != nil {
		t.Fatal(err)
	}
	r.SaveWatch(Watch{Name: "Elsewhere", Text: "login", Quiet: 30, Sites: []string{"Kyiv"}})
	r.SaveWatch(Watch{Name: "Errors", Level: "error", Quiet: 1})
	r.send("10.0.0.1", "system,info user logged in")
	r.send("10.0.0.1", "system,error,critical login failure for user x")
	r.send("10.0.0.1", "system,error,critical login failure for user y")
	if got := strings.Join(r.told, "|"); got != "Failed logins: login failure for user x|Errors: login failure for user x" {
		t.Error(got)
	}
	r.clock = r.clock.Add(31 * time.Minute)
	r.send("10.0.0.1", "system,info login failure")
	if len(r.told) != 3 {
		t.Error(r.told)
	}
	r.reopen(r.Store)
	if l := r.Watches(); len(l) != 3 || l[0].Text != "Login Failure" {
		t.Errorf("%+v", l)
	}
	if _, err := r.DeleteWatch(w.ID); err != nil || len(r.Watches()) != 2 {
		t.Error(err)
	}
}

// freePort is free for both: what TCP has free UDP may not have.
func freePort(t *testing.T) int {
	for range 50 {
		l, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		u, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
		l.Close()
		if err == nil {
			u.Close()
			return port
		}
	}
	t.Fatal("no free port")
	return 0
}

func TestReceive(t *testing.T) {
	r := newRig(t)
	id := r.device("A", "rutos", "127.0.0.1", model.Facts{})
	r.Service.now = time.Now
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	port := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for _, bad := range []Settings{{}, {Port: 1, Days: 0, MB: 50}, {Port: 1, Days: 1, MB: 1}, {On: true, Traps: true, Port: 5000, TrapPort: 5000, Days: 1, MB: 50}} {
		if r.SetSettings(bad) == nil {
			t.Errorf("taken: %+v", bad)
		}
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 300 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what, r.Receiver().Fault)
	}
	open := func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	if open() {
		t.Fatal("listens without being asked")
	}
	if err := r.SetSettings(Settings{On: true, Port: port, Days: 1, MB: 20}); err != nil {
		t.Fatal(err)
	}
	wait("does not listen", open)
	u, _ := net.Dial("udp", addr)
	fmt.Fprint(u, "<30>Dec 23 10:00:00 dnsmasq[1]: over udp\n")
	c, _ := net.Dial("tcp", addr)
	fmt.Fprint(c, "<30>Dec 23 10:00:00 a: line one\r\n\n<30>Dec 23 10:00:00 a: line two\n20 <30>a: counted\nlines")
	fmt.Fprint(c, "14 <30>a: counted\n"+strings.Repeat("y", maxLine+10)+"\n7 of them\n")
	c.Close()
	has := func(text string) bool {
		p, _ := r.Search(Query{Text: text, Limit: 10})
		return len(p.Entries) == 1 && p.Entries[0].Device == id
	}
	for _, x := range []string{"over udp", "line one", "line two", "counted lines", "7 of them"} {
		wait("missing: "+x, func() bool { return has(x) })
	}
	p, _ := r.Search(Query{Limit: 50})
	if len(p.Entries) != 7 {
		t.Errorf("%d: %.900v", len(p.Entries), p.Entries)
	}

	// A port somebody has: it says so, and takes it once it is free.
	port = freePort(t)
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatal(err)
	}
	r.SetSettings(Settings{On: true, Port: port, Days: 1, MB: 20})
	wait("no fault", func() bool { return strings.Contains(r.Receiver().Fault, "Another program") })
	if open() {
		t.Error("the old port is open")
	}
	l.Close()
	addr = fmt.Sprintf("127.0.0.1:%d", port)
	r.SetSettings(Settings{On: true, Port: port, Days: 1, MB: 20})
	wait("does not come back", func() bool { return r.Receiver().Fault == "" && open() })
	r.SetSettings(Settings{Port: port, Days: 1, MB: 20})
	wait("still open", func() bool { return !open() })
	cancel()
	<-done
}
