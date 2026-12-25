package routeros

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/api"
	"nettoolbox/internal/model"
)

var _ driver.Diagnoser = (*session)(nil)

// hostOK: names and addresses only. The host goes into a RouterOS script for a lookup, so nothing that
// could end a string or start an expression gets through, whatever the caller checked.
var hostOK = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,253}$`)

func checkHost(host string) error {
	if !hostOK.MatchString(host) {
		return &config.WriteError{Message: "Not a host name or address"}
	}
	return nil
}

// trapProblem: the router refused the test ("could not resolve", a bad address). For the person that is
// the result, not a failure of the app.
func trapProblem(err error) (string, bool) {
	var te *api.Error
	if errors.As(err, &te) {
		return resolveProblem(te.Message), true
	}
	return "", false
}

// --- ping ---

// Ping sends 5 packets, a second apart, as RutOS does.
func (s *session) Ping(ctx context.Context, host string, _ bool) (model.Ping, error) {
	if err := checkHost(host); err != nil {
		return model.Ping{}, err
	}
	items, err := s.run(ctx, "/ping", "=address="+host, "=count=5")
	if p, ok := trapProblem(err); ok {
		return model.Ping{Replies: []model.PingReply{}, Problem: p}, nil
	}
	if err != nil {
		return model.Ping{}, err
	}
	return parsePing(items), nil
}

var timeRe = regexp.MustCompile(`(\d+(?:\.\d+)?)(us|ms|s)`)

// Millis of a RouterOS time: "12ms345us" (RouterOS 7), "12ms" (6), "1s5ms", "345us".
func Millis(v string) (float64, bool) {
	ms, found := 0.0, false
	for _, m := range timeRe.FindAllStringSubmatch(v, -1) {
		f, _ := strconv.ParseFloat(m[1], 64)
		switch m[2] {
		case "us":
			f /= 1000
		case "s":
			f *= 1000
		}
		ms += f
		found = true
	}
	return ms, found
}

func parsePing(items []map[string]string) model.Ping {
	p := model.Ping{Replies: []model.PingReply{}}
	var out strings.Builder
	for _, e := range items {
		if p.Address == "" {
			p.Address = e["host"]
		}
		if n, err := strconv.Atoi(e["sent"]); err == nil {
			p.Sent = n
		}
		if n, err := strconv.Atoi(e["received"]); err == nil {
			p.Received = n
		}
		if e["seq"] == "" { // a summary line, not a packet
			continue
		}
		r := model.PingReply{}
		if ms, ok := Millis(e["time"]); ok && e["status"] == "" {
			r.Ms = &ms
		}
		p.Replies = append(p.Replies, r)
		fmt.Fprintf(&out, "seq=%s host=%s", e["seq"], e["host"])
		if r.Ms != nil {
			fmt.Fprintf(&out, " size=%s ttl=%s time=%s\n", e["size"], e["ttl"], e["time"])
		} else {
			fmt.Fprintf(&out, " %s\n", firstNonEmpty(e["status"], "timeout"))
		}
	}
	if p.Sent == 0 {
		p.Sent = len(p.Replies)
	}
	if len(items) > 0 {
		last := items[len(items)-1]
		fmt.Fprintf(&out, "sent=%d received=%d packet-loss=%s", p.Sent, p.Received, firstNonEmpty(last["packet-loss"], "?")+"%")
		if last["avg-rtt"] != "" {
			fmt.Fprintf(&out, " min-rtt=%s avg-rtt=%s max-rtt=%s", last["min-rtt"], last["avg-rtt"], last["max-rtt"])
		}
	}
	p.Output = out.String()
	return p
}

// --- traceroute ---

// traceTime is enough for 30 silent hops, a second each, and the rounds after that.
const traceTime = 90 * time.Second

// Traceroute sends 3 probes to every hop. RouterOS answers with the whole table again and again (each time
// a new ".section"): every hop so far, how many probes it was sent and the time of the latest one.
func (s *session) Traceroute(ctx context.Context, host string, _ bool) (model.Trace, error) {
	if err := checkHost(host); err != nil {
		return model.Trace{}, err
	}
	tctx, cancel := context.WithTimeout(ctx, traceTime)
	defer cancel()
	items, err := s.run(tctx, "/tool/traceroute", "=address="+host, "=count=3", "=max-hops=30")
	if err != nil && len(items) > 0 && tctx.Err() != nil && ctx.Err() == nil {
		err = nil // out of time on the way to a silent host: what is known so far
	}
	if p, ok := trapProblem(err); ok {
		return model.Trace{Hops: []model.Hop{}, Problem: p}, nil
	}
	if err != nil {
		return model.Trace{}, err
	}
	return parseTrace(host, items), nil
}

// hopTimes: the time of every probe of hop i, nil for a lost one. A table may repeat a probe already
// seen, or show it before its answer came, so the last word about each probe number counts.
func hopTimes(rounds [][]map[string]string, i int) []*float64 {
	byProbe := map[int]*float64{}
	var probes []int
	for n, r := range rounds {
		if i >= len(r) {
			continue
		}
		probe, err := strconv.Atoi(r[i]["sent"])
		if err != nil {
			probe = n + 1
		}
		if _, ok := byProbe[probe]; !ok {
			probes = append(probes, probe)
		}
		byProbe[probe] = nil
		if ms, ok := hopMillis(r[i]["last"]); ok && r[i]["address"] != "" {
			byProbe[probe] = &ms
		}
	}
	out := []*float64{}
	for _, p := range probes {
		out = append(out, byProbe[p])
	}
	return out
}

// hopMillis: RouterOS 7 gives plain milliseconds ("8.7"), RouterOS 6 a time ("12ms").
func hopMillis(v string) (float64, bool) {
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return f, true
	}
	return Millis(v)
}

func parseTrace(host string, items []map[string]string) model.Trace {
	var rounds [][]map[string]string
	section := "\x01"
	for _, e := range items {
		if e[".section"] != section || len(rounds) == 0 {
			section = e[".section"]
			rounds = append(rounds, nil)
		}
		rounds[len(rounds)-1] = append(rounds[len(rounds)-1], e)
	}
	t := model.Trace{Hops: []model.Hop{}}
	if len(rounds) == 0 {
		return t
	}
	final := rounds[len(rounds)-1]
	var out strings.Builder
	fmt.Fprintf(&out, "%-3s %-40s %-6s %-4s %-9s %-9s %-9s %-9s\n", "#", "ADDRESS", "LOSS", "SENT", "LAST", "AVG", "BEST", "WORST")
	for i, e := range final {
		h := model.Hop{N: i + 1, Nodes: []model.HopNode{}, Times: []*float64{}}
		if a := e["address"]; a != "" {
			h.Nodes = append(h.Nodes, model.HopNode{Address: a})
		}
		h.Times = hopTimes(rounds, i)
		if st := firstNonEmpty(e["status"], e["error"]); st != "" && st != "timeout" {
			h.Note = st
		}
		t.Hops = append(t.Hops, h)
		fmt.Fprintf(&out, "%-3d %-40s %-6s %-4s %-9s %-9s %-9s %-9s %s\n", i+1, e["address"], e["loss"], e["sent"],
			e["last"], e["avg"], e["best"], e["worst"], e["status"])
	}
	if n := len(t.Hops); n > 0 {
		last := t.Hops[n-1]
		if len(last.Nodes) > 0 {
			addr := last.Nodes[0].Address
			if ip, err := netip.ParseAddr(host); err == nil {
				t.Reached = addr == ip.String()
			} else {
				t.Reached = strings.TrimSuffix(final[n-1]["loss"], "%") != "100" // a name: the last hop that answers is it
			}
			t.Address = addr
		}
	}
	t.Output = out.String()
	return t
}

// --- DNS ---

// Lookup asks the router's resolver. RouterOS has no lookup command in its API, so it runs the scripting
// :resolve through /execute (RouterOS 7); a router that cannot, resolves the name with a single ping.
func (s *session) Lookup(ctx context.Context, host string) (model.Lookup, error) {
	if err := checkHost(host); err != nil {
		return model.Lookup{}, err
	}
	l := model.Lookup{Answers: []model.DNSAnswer{}}
	if dns, err := s.one(ctx, "/ip/dns/print"); err == nil {
		l.Server = strings.ReplaceAll(firstNonEmpty(dns["servers"], dns["dynamic-servers"]), ",", ", ")
	}
	value, err := s.resolve(ctx, host)
	if p, ok := trapProblem(err); ok {
		l.Problem = p
		return l, nil
	}
	if err != nil {
		return model.Lookup{}, err
	}
	value = strings.TrimSpace(value)
	if strings.Contains(strings.ToLower(value), "failure:") { // RouterOS 7.24 prints the error instead of refusing
		l.Problem = resolveProblem(value)
		return l, nil
	}
	switch ip, perr := netip.ParseAddr(value); {
	case value == "":
		l.Problem = "No answer"
	case perr == nil && ip.Is4():
		l.Answers = append(l.Answers, model.DNSAnswer{Name: host, Type: "A", Value: value})
	case perr == nil:
		l.Answers = append(l.Answers, model.DNSAnswer{Name: host, Type: "AAAA", Value: value})
	default:
		l.Answers = append(l.Answers, model.DNSAnswer{Name: host, Type: "PTR", Value: value})
	}
	l.Output = host + " → " + value
	return l, nil
}

// resolveProblem: the reason alone. RouterOS 7: "failure: dns name does not exist (:resolve; line 1)";
// RouterOS 6, where a ping does the lookup, lists all an address could be and gives the reason last:
// "while resolving ip-address: name does not exist".
func resolveProblem(msg string) string {
	if _, reason, ok := strings.Cut(msg, "while resolving ip-address:"); ok {
		msg = reason
	}
	if i := strings.LastIndex(strings.ToLower(msg), "failure:"); i >= 0 {
		msg = msg[i+len("failure:"):]
	}
	msg, _, _ = strings.Cut(msg, "(:resolve")
	msg = strings.TrimSpace(msg)
	if rest, ok := strings.CutPrefix(msg, "dns "); ok {
		return "DNS " + rest
	}
	return capital(msg)
}

func (s *session) resolve(ctx context.Context, host string) (string, error) {
	c, err := s.connection(ctx)
	if err != nil {
		return "", err
	}
	_, done, err := c.Call(ctx, "/execute", `=script=:put [:resolve "`+host+`"]`, "=as-string=")
	if err == nil {
		return done["ret"], nil
	}
	var te *api.Error
	if !errors.As(err, &te) {
		return "", err // the network, not the router
	}
	if !missing(err) && !strings.Contains(te.Message, "as-string") && !strings.Contains(te.Message, "unknown parameter") {
		// The script ran and :resolve failed: that is the answer.
		return "", te
	}
	items, err := s.run(ctx, "/ping", "=address="+host, "=count=1")
	if err != nil {
		return "", err
	}
	for _, e := range items {
		if e["host"] != "" {
			return e["host"], nil
		}
	}
	return "", nil
}
