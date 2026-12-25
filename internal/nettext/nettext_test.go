package nettext

import (
	"fmt"
	"strings"
	"testing"

	"nettoolbox/internal/model"
)

func times(list []*float64) string {
	var out []string
	for _, ms := range list {
		if ms == nil {
			out = append(out, "*")
		} else {
			out = append(out, fmt.Sprint(*ms))
		}
	}
	return strings.Join(out, " ")
}

func replies(p model.Ping) string {
	var list []*float64
	for _, r := range p.Replies {
		list = append(list, r.Ms)
	}
	return times(list)
}

func TestPing(t *testing.T) {
	for _, c := range []struct {
		name, out, want string
	}{
		{"busybox, one lost", "PING 8.8.8.8 (8.8.8.8): 56 data bytes\r\n" +
			"64 bytes from 8.8.8.8: seq=0 ttl=117 time=20.512 ms\r\n" +
			"64 bytes from 8.8.8.8: seq=2 ttl=117 time=18.004 ms\r\n\r\n" +
			"--- 8.8.8.8 ping statistics ---\r\n3 packets transmitted, 2 packets received, 33% packet loss\r\n" +
			"round-trip min/avg/max = 18.004/19.258/20.512 ms\r\n",
			"8.8.8.8 3/2 [20.512 * 18.004] "},
		{"iputils, a duplicate", "PING one.one (1.1.1.1) 56(84) bytes of data.\n" +
			"64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=9.81 ms\n" +
			"64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=9.99 ms (DUP!)\n" +
			"2 packets transmitted, 1 received, +1 duplicates, 50% packet loss, time 1001ms\n" +
			"rtt min/avg/max/mdev = 9.810/9.810/9.810/0.000 ms\n",
			"1.1.1.1 2/1 [9.81 *] "},
		{"nobody answers", "PING 10.9.9.9 (10.9.9.9): 56 data bytes\n\n--- 10.9.9.9 ping statistics ---\n" +
			"5 packets transmitted, 0 packets received, 100% packet loss\n",
			"10.9.9.9 5/0 [* * * * *] "},
		{"cut off", "PING a (10.0.0.1): 56 data bytes\n64 bytes from 10.0.0.1: seq=0 ttl=64 time=1.5 ms\n64 bytes from 10.0.0.1: seq=1 ttl=64 time=2 ms",
			"10.0.0.1 2/2 [1.5 2] "},
		{"no such name", "ping: bad address 'nowhere'\n", " 0/0 [] Bad address 'nowhere'"},
		{"no route", "PING 9.9.9.9 (9.9.9.9): 56 data bytes\nping: sendto: Network unreachable\n", "9.9.9.9 0/0 [] Network unreachable"},
		{"nothing", "", " 0/0 [] The device printed no result"},
	} {
		p := Ping(c.out)
		if got := fmt.Sprintf("%s %d/%d [%s] %s", p.Address, p.Sent, p.Received, replies(p), p.Problem); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestTraceroute(t *testing.T) {
	tr := Traceroute(`traceroute to example.net (192.0.2.9), 30 hops max, 46 byte packets
 1  192.168.1.1 (192.168.1.1)  0.561 ms  0.402 ms  0.398 ms
 2  10.64.0.1  20.1 ms  *  22 ms
 3  *  *  *
 4  a.example.org (198.51.100.1)  30 ms  b.example.org (198.51.100.2)  31 ms  a.example.org (198.51.100.1)  32 ms
 5  example.net (192.0.2.9)  40.5 ms  41 ms  42 ms
`)
	var got []string
	for _, h := range tr.Hops {
		got = append(got, fmt.Sprintf("%d %v %s", h.N, h.Nodes, times(h.Times)))
	}
	want := []string{
		"1 [{192.168.1.1 }] 0.561 0.402 0.398",
		"2 [{10.64.0.1 }] 20.1 * 22",
		"3 [] * * *",
		"4 [{198.51.100.1 a.example.org} {198.51.100.2 b.example.org}] 30 31 32",
		"5 [{192.0.2.9 example.net}] 40.5 41 42",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || !tr.Reached || tr.Address != "192.0.2.9" {
		t.Errorf("%v\n%s", tr.Reached, strings.Join(got, "\n"))
	}

	tr = Traceroute("traceroute to 192.0.2.9 (192.0.2.9), 30 hops max\n 1  10.0.0.1 (10.0.0.1)  1 ms !H  2 ms !H  *\n")
	if tr.Reached || tr.Hops[0].Note != "Host unreachable" || times(tr.Hops[0].Times) != "1 2 *" {
		t.Errorf("%+v", tr)
	}
	tr = Traceroute("traceroute to one.one (one.one), 30 hops max\n 1  10.0.0.1  1 ms  2 ms  3 ms\n 2  one.one  9 ms  9 ms  9 ms\n")
	if !tr.Reached || len(tr.Hops[1].Nodes) != 1 || tr.Hops[1].Nodes[0].Address != "one.one" {
		t.Errorf("by name: %+v", tr)
	}
	if tr = Traceroute("traceroute: bad address 'x'\n"); tr.Problem != "Bad address 'x'" || len(tr.Hops) != 0 {
		t.Errorf("%+v", tr)
	}
}

func TestLookup(t *testing.T) {
	for _, c := range []struct{ name, out, want string }{
		{"busybox", "Server:\t\t127.0.0.1\nAddress:\t127.0.0.1:53\n\nNon-authoritative answer:\n" +
			"www.example.net\tcanonical name = example.net\nName:\texample.net\nAddress: 192.0.2.9\n\nName:\texample.net\nAddress: 2001:db8::9\n",
			"127.0.0.1 [{www.example.net CNAME example.net} {example.net A 192.0.2.9} {example.net AAAA 2001:db8::9}] "},
		{"old busybox", "Server:    127.0.0.1\nAddress 1: 127.0.0.1 localhost\n\nName:      example.net\nAddress 1: 192.0.2.9 host.example.net\n",
			"127.0.0.1 [{example.net A 192.0.2.9}] "},
		{"old busybox, an address", "Server:    127.0.0.1\nAddress 1: 127.0.0.1 localhost\n\nName:      192.0.2.9\nAddress 1: 192.0.2.9 host.example.net\n",
			"127.0.0.1 [{192.0.2.9 PTR host.example.net}] "},
		{"an address", "Server:\t\t127.0.0.1\nAddress:\t127.0.0.1#53\n\n9.2.0.192.in-addr.arpa\tname = host.example.net.\n",
			"127.0.0.1 [{9.2.0.192.in-addr.arpa PTR host.example.net}] "},
		{"no such name", "Server:\t\t127.0.0.1\nAddress:\t127.0.0.1:53\n\n** server can't find nope.example: NXDOMAIN\n\n** server can't find nope.example: NXDOMAIN\n",
			"127.0.0.1 [] There is no such name"},
		{"only IPv4", "Server:\t\t127.0.0.1\nAddress:\t127.0.0.1:53\n\nName:\ta\nAddress: 192.0.2.1\n\n** server can't find a: SERVFAIL\n",
			"127.0.0.1 [{a A 192.0.2.1}] "},
		{"no DNS", ";; connection timed out; no servers could be reached\n", " [] connection timed out; no servers could be reached"},
	} {
		l := Lookup(c.out)
		if got := fmt.Sprintf("%s %v %s", l.Server, l.Answers, l.Problem); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}
