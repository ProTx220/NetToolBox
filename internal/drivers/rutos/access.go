package rutos

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
	"nettoolbox/internal/model"
)

var _ driver.AccessReader = (*session)(nil)

const (
	epTelnet      = "/api/access_control/telnet/config"
	epSSH         = "/api/access_control/ssh/config"
	epWebUI       = "/api/access_control/webui/config"
	epCLI         = "/api/access_control/cli/config"
	epAgent       = "/api/snmp/agent/config"
	epCommunities = "/api/snmp/communities/config"
	epZones       = "/api/firewall/zones/config"
	epRules       = "/api/firewall/traffic_rules/config"
)

// Access reads the switches of System → Access control and what the firewall lets in besides.
func (s *session) Access(ctx context.Context) (model.Access, error) {
	ask := []string{epTelnet, epSSH, epWebUI, epCLI, epAgent, epCommunities, epZones, epRules, epInterfaces}
	got, errs := make([]any, len(ask)), make([]error, len(ask))
	var wg sync.WaitGroup
	for i, path := range ask {
		wg.Go(func() { errs[i] = unsupported(s.c.do(ctx, http.MethodGet, path, nil, &got[i])) })
	}
	wg.Wait()
	a, known := map[string]any{}, false
	for i, path := range ask {
		switch {
		case errors.Is(errs[i], driver.ErrUnsupported): // an older version, or the package is not installed
		case errs[i] != nil:
			return model.Access{}, errs[i]
		default:
			a[path] = got[i]
			known = known || strings.HasPrefix(path, "/api/access_control/")
		}
	}
	if !known {
		return model.Access{}, driver.ErrUnsupported
	}
	return parseAccess(a), nil
}

func rowsOf(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	if v != nil {
		return []any{v}
	}
	return nil
}

func parseAccess(a map[string]any) model.Access {
	// The first six are read below; RutOS has none of the others.
	out := model.Access{Services: []model.Service{}, Looked: []string{"telnet", "ssh", "http", "https", "cli", "snmp", "ftp", "winbox", "api", "api-tls", "btest"}}
	for _, i := range parseInterfaces(a[epInterfaces]) {
		for _, v := range i.Addrs {
			v, _, _ = strings.Cut(v, "/")
			if ip, err := netip.ParseAddr(v); err == nil && netx.Public(ip) {
				out.Public = append(out.Public, v)
			}
		}
	}
	open := model.ReachOutside
	if len(out.Public) > 0 {
		open = model.ReachInternet
	}
	all := slices.ContainsFunc(rowsOf(a[epZones]), func(z any) bool {
		return strings.EqualFold(text(at(z, "name")), "wan") && strings.EqualFold(text(at(z, "input")), "ACCEPT")
	})
	add := func(v model.Service, inside, outside bool, port, far any) {
		if !inside && !outside {
			return
		}
		if v.Proto == "" {
			v.Proto = "tcp"
		}
		if v.Page == nil {
			v.Page = []string{"System", "Administration", "Access Control", "General"}
		}
		v.Port, v.Reach = strings.Join(strList(port), ", "), model.ReachInside
		switch by := ruled(a[epRules], v.Proto, v.Port); {
		case outside:
			if p := strings.Join(strList(far), ", "); p != "" {
				v.Port = p
			}
			v.Reach = open
		case all || by == 2:
			v.Reach = open
		case by == 1 && open == model.ReachInternet:
			v.Reach = model.ReachSome
		}
		out.Services = append(out.Services, v)
	}
	for _, c := range rowsOf(a[epTelnet]) {
		on := flag(c, "enabled")
		add(model.Service{ID: "telnet", Name: "Telnet", Plain: true}, on, on && flag(c, "wan_access"), at(c, "port"), at(c, "wan_port"))
	}
	for _, c := range rowsOf(a[epSSH]) { // both have a switch of their own
		add(model.Service{ID: "ssh", Name: "SSH"}, flag(c, "enabled"), flag(c, "wan_access"), at(c, "port"), at(c, "wan_port"))
	}
	for _, c := range rowsOf(a[epWebUI]) {
		plain, tls := flag(c, "enable_http"), flag(c, "enable_https")
		// What only sends people on to HTTPS shows nobody a password.
		add(model.Service{ID: "http", Name: "WebUI (HTTP)", Plain: !(tls && flag(c, "redirect_https"))}, plain, plain && flag(c, "http_wan_access"), at(c, "listen_http"), at(c, "wan_listen_http"))
		add(model.Service{ID: "https", Name: "WebUI (HTTPS)"}, tls, tls && flag(c, "https_wan_access"), at(c, "listen_https"), at(c, "wan_listen_https"))
	}
	for _, c := range rowsOf(a[epCLI]) {
		add(model.Service{ID: "cli", Name: "CLI in the browser"}, flag(c, "enabled"), flag(c, "wan_access"), at(c, "port"), at(c, "wan_port"))
	}
	for _, c := range rowsOf(a[epAgent]) {
		v := model.Service{ID: "snmp", Name: "SNMP", Proto: "udp", Page: []string{"Services", "SNMP", "SNMP Settings"}}
		if flag(c, "v1mode", "v2cmode") {
			v.Plain = true
			for _, m := range rowsOf(a[epCommunities]) {
				name := text(at(m, "community"))
				v.Guessable = v.Guessable || name == "public" || name == "private"
				v.Write = v.Write || text(at(m, "secname")) == "rw"
			}
		}
		add(v, flag(c, "enabled"), flag(c, "enabled") && flag(c, "allow_ra"), at(c, "port"), nil)
	}
	return out
}

// ruled: whom the traffic rules let in from outside to a port of the router: 0 nobody, 1 some, 2 anybody.
func ruled(rules any, proto, port string) int {
	out := 0
	for _, r := range rowsOf(rules) {
		if v := text(at(r, "enabled")); v == "0" || !strings.EqualFold(text(at(r, "src")), "wan") || text(at(r, "dest")) != "" ||
			!strings.EqualFold(text(at(r, "target")), "ACCEPT") || text(at(r, "extra")) != "" {
			continue
		}
		if p := strList(at(r, "proto")); len(p) > 0 && !slices.ContainsFunc(p, func(v string) bool { return v == "all" || strings.Contains(strings.ToLower(v), proto) }) {
			continue
		}
		if p := strList(at(r, "dest_port")); len(p) > 0 && !slices.ContainsFunc(p, func(v string) bool { return hasPort(v, port) }) {
			continue
		}
		if len(strList(at(r, "src_ip"))) > 0 || len(strList(at(r, "src_mac"))) > 0 {
			out = max(out, 1)
		} else {
			out = 2
		}
	}
	return out
}

func hasPort(list, port string) bool {
	n, err := strconv.Atoi(port)
	for _, p := range strings.FieldsFunc(list, func(r rune) bool { return r == ' ' || r == ',' }) {
		lo, hi, ranged := strings.Cut(strings.ReplaceAll(p, ":", "-"), "-")
		if !ranged {
			hi = lo
		}
		a, err1 := strconv.Atoi(lo)
		b, err2 := strconv.Atoi(hi)
		if p == port || err == nil && err1 == nil && err2 == nil && a <= n && n <= b {
			return true
		}
	}
	return false
}
