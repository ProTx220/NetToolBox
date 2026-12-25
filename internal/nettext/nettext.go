// Package nettext reads the output of ping, traceroute and nslookup, as BusyBox (routers) and the
// usual Linux tools print it.
package nettext

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"nettoolbox/internal/model"
)

const maxPackets = 1000 // of one run; more is a broken output

var (
	pingHead  = regexp.MustCompile(`(?m)^PING \S+ \(([^)\s]+)\)`)
	pingReply = regexp.MustCompile(`(?m)(icmp_seq|seq)=(\d+).*?time[=<]\s*([\d.]+)\s*ms(.*)$`)
	pingCount = regexp.MustCompile(`(\d+) packets transmitted, (\d+) (?:packets )?received`)
)

func clean(out string) string {
	return strings.TrimRight(strings.ReplaceAll(out, "\r\n", "\n"), "\n \t")
}

var (
	toolSays = regexp.MustCompile(`(?m)^(?:ping6?|traceroute6?|nslookup): (?:sendto: )?(.+)$`)
	headLine = regexp.MustCompile(`^(?:PING|traceroute6? to) `)
)

// problem is why a tool did not start ("ping: bad address 'nowhere'").
func problem(out string) string {
	why := ""
	if m := toolSays.FindStringSubmatch(out); m != nil {
		why = strings.TrimSpace(m[1])
	} else {
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l != "" && !headLine.MatchString(l) {
				why = l
				break
			}
		}
	}
	if why == "" {
		return "The device printed no result"
	}
	return strings.ToUpper(why[:1]) + why[1:]
}

func Ping(out string) model.Ping {
	out = clean(out)
	p := model.Ping{Output: out, Replies: []model.PingReply{}}
	if m := pingHead.FindStringSubmatch(out); m != nil {
		p.Address = m[1]
	}
	times := map[int]float64{}
	last := -1
	for _, m := range pingReply.FindAllStringSubmatch(out, -1) {
		seq, err := strconv.Atoi(m[2])
		ms, err2 := strconv.ParseFloat(m[3], 64)
		if err != nil || err2 != nil || seq >= maxPackets {
			continue
		}
		if m[1] == "icmp_seq" {
			seq-- // iputils counts from 1, BusyBox from 0
		}
		if _, again := times[seq]; again || seq < 0 {
			continue // a duplicate
		}
		times[seq] = ms
		last = max(last, seq)
	}
	m := pingCount.FindStringSubmatch(out)
	if m == nil {
		// No summary: cut off, or it never started.
		if len(times) == 0 {
			p.Problem = problem(out)
			return p
		}
		p.Sent, p.Received = last+1, len(times)
	} else {
		p.Sent, _ = strconv.Atoi(m[1])
		p.Received, _ = strconv.Atoi(m[2])
	}
	for i := range min(p.Sent, maxPackets) {
		r := model.PingReply{}
		if ms, ok := times[i]; ok {
			r.Ms = model.F(ms)
		}
		p.Replies = append(p.Replies, r)
	}
	return p
}

var (
	traceHead = regexp.MustCompile(`(?m)^traceroute6? to \S+ \(([^)\s]+)\)`)
	hopLine   = regexp.MustCompile(`^\s*(\d+)\s+(.*)$`)
)

// Traceroute reads lines like
//
//	5  a.example.net (192.0.2.1)  10.1 ms  b.example.net (192.0.2.2)  11 ms !H  *
func Traceroute(out string) model.Trace {
	out = clean(out)
	t := model.Trace{Output: out, Hops: []model.Hop{}}
	if m := traceHead.FindStringSubmatch(out); m != nil {
		t.Address = m[1]
	}
	for _, line := range strings.Split(out, "\n") {
		m := hopLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 1 || n > 255 {
			continue
		}
		h := model.Hop{N: n, Nodes: []model.HopNode{}, Times: []*float64{}}
		words := strings.Fields(m[2])
		for i := 0; i < len(words); i++ {
			w := words[i]
			next := ""
			if i+1 < len(words) {
				next = words[i+1]
			}
			switch {
			case w == "*":
				h.Times = append(h.Times, nil)
			case next == "ms":
				if ms, err := strconv.ParseFloat(strings.TrimPrefix(w, "<"), 64); err == nil {
					h.Times = append(h.Times, &ms)
				}
				i++
			case strings.HasPrefix(w, "!"):
				h.Note = hopNote(w)
			case strings.HasPrefix(next, "(") && strings.HasSuffix(next, ")"):
				addNode(&h, strings.Trim(next, "()"), w)
				i++
			case isAddr(w), hostName.MatchString(w):
				addNode(&h, w, "")
			}
		}
		t.Hops = append(t.Hops, h)
	}
	if len(t.Hops) == 0 {
		t.Problem = problem(out)
		return t
	}
	for _, node := range t.Hops[len(t.Hops)-1].Nodes {
		t.Reached = t.Reached || node.Address == t.Address
	}
	return t
}

func isAddr(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

// A hop printed by name only (no address in brackets) keeps the name as its address.
var hostName = regexp.MustCompile(`^[A-Za-z0-9_-]*[A-Za-z][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)+\.?$`)

func addNode(h *model.Hop, addr, name string) {
	if !isAddr(addr) && !hostName.MatchString(addr) {
		return
	}
	if name == addr {
		name = ""
	}
	for _, n := range h.Nodes {
		if n.Address == addr {
			return
		}
	}
	h.Nodes = append(h.Nodes, model.HopNode{Address: addr, Name: name})
}

func hopNote(w string) string {
	switch strings.ToUpper(w) {
	case "!H":
		return "Host unreachable"
	case "!N":
		return "Network unreachable"
	case "!P":
		return "Protocol unreachable"
	case "!X", "!A", "!C":
		return "Blocked by a firewall"
	case "!F", "!F-1":
		return "Packet too big"
	}
	return "Refused (" + w + ")"
}

var dnsAddress = regexp.MustCompile(`^Address(?:es)?(?: \d+)?:\s*(\S+)\s*(\S*)`)

// Lookup reads nslookup. The first Address belongs to the server, the others to names.
func Lookup(out string) model.Lookup {
	out = clean(out)
	l := model.Lookup{Output: out, Answers: []model.DNSAnswer{}}
	add := func(name, typ, value string) {
		a := model.DNSAnswer{Name: strings.TrimSuffix(name, "."), Type: typ, Value: strings.TrimSuffix(value, ".")}
		for _, b := range l.Answers {
			if a == b {
				return
			}
		}
		l.Answers = append(l.Answers, a)
	}
	name, trouble := "", ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Server:"):
			l.Server = strings.TrimSpace(line[len("Server:"):])
		case strings.HasPrefix(line, "Name:"):
			name = strings.TrimSpace(line[len("Name:"):])
		case strings.HasPrefix(line, "** ") || strings.HasPrefix(line, ";;") || strings.HasPrefix(line, "nslookup: "):
			if trouble == "" {
				trouble = strings.TrimSpace(strings.TrimPrefix(strings.TrimLeft(line, "*; "), "nslookup: "))
			}
		case strings.Contains(line, "canonical name = "):
			a, b, _ := strings.Cut(line, "canonical name = ")
			add(strings.TrimSpace(a), "CNAME", b)
		case strings.Contains(line, "name = "):
			a, b, _ := strings.Cut(line, "name = ")
			add(strings.TrimSpace(a), "PTR", b)
		default:
			m := dnsAddress.FindStringSubmatch(line)
			if m == nil || name == "" {
				continue // the server's own address
			}
			if ip, err := netip.ParseAddr(m[1]); err == nil {
				typ := "A"
				if ip.Is6() {
					typ = "AAAA"
				}
				if m[1] == name { // an address was asked for: "Address 1: 192.0.2.1 host.example.net"
					if m[2] != "" {
						add(name, "PTR", m[2])
					}
					continue
				}
				add(name, typ, m[1])
			}
		}
	}
	// One of the two questions (A and AAAA) may fail while the other has an answer.
	if len(l.Answers) == 0 {
		switch {
		case strings.Contains(trouble, "NXDOMAIN"):
			l.Problem = "There is no such name"
		case trouble != "":
			l.Problem = trouble
		case l.Server != "":
			l.Problem = "The server has no address for this name"
		default:
			l.Problem = problem(out)
		}
	}
	return l
}
