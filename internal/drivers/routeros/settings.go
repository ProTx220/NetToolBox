package routeros

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/api"
)

// Settings pages. The menu is a catalogue of the RouterOS menus people change most, laid out as WinBox
// lays them out; a menu the router does not have is left out. The fields of each come from the router
// itself, through /console/inspect: the arguments of add or set, their help text, and their type from
// the syntax tree ("yes | no", "0..65535 (integer number)", "accept | drop | ..."). Walking the whole
// command tree would take tens of thousands of requests, so only these menus are read.

var _ driver.Configurable = (*session)(nil)

type secSpec struct {
	ros    string // menu path: "ip/firewall/filter"
	title  string
	single bool // one settings object, not a list
}

type pageSpec struct {
	menu     []string
	sections []secSpec
}

var catalog = []pageSpec{
	{[]string{"Interfaces", "Ethernet"}, []secSpec{{"interface/ethernet", "Ethernet ports", false}}},
	{[]string{"Interfaces", "VLAN"}, []secSpec{{"interface/vlan", "VLAN interfaces", false}}},
	{[]string{"Interfaces", "WireGuard"}, []secSpec{{"interface/wireguard", "Interfaces", false}, {"interface/wireguard/peers", "Peers", false}}},
	{[]string{"Interfaces", "Interface lists"}, []secSpec{{"interface/list", "Lists", false}, {"interface/list/member", "Members", false}}},
	{[]string{"Interfaces", "Wi-Fi"}, []secSpec{{"interface/wifi", "Wi-Fi interfaces", false}}},
	{[]string{"Interfaces", "Wireless"}, []secSpec{{"interface/wireless", "Wireless interfaces", false},
		{"interface/wireless/security-profiles", "Security profiles", false}}},
	{[]string{"Bridge", "Bridges"}, []secSpec{{"interface/bridge", "Bridges", false}}},
	{[]string{"Bridge", "Ports"}, []secSpec{{"interface/bridge/port", "Ports", false}}},
	{[]string{"Bridge", "VLANs"}, []secSpec{{"interface/bridge/vlan", "VLANs", false}}},
	{[]string{"IP", "Addresses"}, []secSpec{{"ip/address", "Addresses", false}}},
	{[]string{"IP", "Routes"}, []secSpec{{"ip/route", "Routes", false}}},
	{[]string{"IP", "DNS"}, []secSpec{{"ip/dns", "Settings", true}, {"ip/dns/static", "Static entries", false}}},
	{[]string{"IP", "DHCP server"}, []secSpec{{"ip/dhcp-server", "Servers", false}, {"ip/dhcp-server/network", "Networks", false},
		{"ip/dhcp-server/lease", "Leases", false}}},
	{[]string{"IP", "DHCP client"}, []secSpec{{"ip/dhcp-client", "DHCP clients", false}}},
	{[]string{"IP", "Pools"}, []secSpec{{"ip/pool", "Address pools", false}}},
	{[]string{"IP", "Firewall", "Filter rules"}, []secSpec{{"ip/firewall/filter", "Filter rules", false}}},
	{[]string{"IP", "Firewall", "NAT"}, []secSpec{{"ip/firewall/nat", "NAT rules", false}}},
	{[]string{"IP", "Firewall", "Mangle"}, []secSpec{{"ip/firewall/mangle", "Mangle rules", false}}},
	{[]string{"IP", "Firewall", "Address lists"}, []secSpec{{"ip/firewall/address-list", "Address lists", false}}},
	{[]string{"IP", "Services"}, []secSpec{{"ip/service", "Services", false}}},
	{[]string{"IP", "Cloud"}, []secSpec{{"ip/cloud", "Cloud", true}}},
	{[]string{"IP", "Neighbor discovery"}, []secSpec{{"ip/neighbor/discovery-settings", "Discovery", true}}},
	{[]string{"IPv6", "Addresses"}, []secSpec{{"ipv6/address", "Addresses", false}}},
	{[]string{"IPv6", "Firewall filter"}, []secSpec{{"ipv6/firewall/filter", "Filter rules", false}}},
	{[]string{"System", "Identity"}, []secSpec{{"system/identity", "Identity", true}}},
	{[]string{"System", "Clock"}, []secSpec{{"system/clock", "Clock", true}}},
	{[]string{"System", "NTP client"}, []secSpec{{"system/ntp/client", "NTP client", true}}},
	{[]string{"System", "Users"}, []secSpec{{"user", "Users", false}, {"user/group", "Groups", false}}},
	{[]string{"System", "Scheduler"}, []secSpec{{"system/scheduler", "Scheduled scripts", false}}},
	{[]string{"System", "Logging"}, []secSpec{{"system/logging", "Rules", false}, {"system/logging/action", "Actions", false}}},
	{[]string{"System", "SNMP"}, []secSpec{{"snmp", "Settings", true}, {"snmp/community", "Communities", false}}},
}

// sectionOf finds the catalogue entry of a settings path ("/ip/address" or "/ip/address/*3").
// Only these menus can be read or changed through the settings pages.
func sectionOf(path string) (sec secSpec, id string, ok bool) {
	p := strings.Trim(path, "/")
	if i := strings.LastIndex(p, "/*"); i >= 0 {
		p, id = p[:i], p[i+1:]
	}
	for _, pg := range catalog {
		for _, s := range pg.sections {
			if s.ros == p && (id == "" || !s.single) {
				return s, id, true
			}
		}
	}
	return secSpec{}, "", false
}

// --- the cache of what /console/inspect said ---

type settingsCache struct {
	mu    sync.Mutex
	at    time.Time // when the router's menus were read; an update may bring others
	have  map[string]bool
	pages map[string]*config.Page
	types map[string]map[string]config.Field // by section path
	tree  *config.Tree
}

const settingsTTL = 10 * time.Minute

func (c *settingsCache) fresh() bool { return !c.at.IsZero() && time.Since(c.at) < settingsTTL }

// How long /console/inspect may keep silent: it answers in milliseconds.
var inspectPatience = 2 * time.Second

// inspect runs /console/inspect; nil, false when the router has none (old RouterOS 6).
//
// Now and then RouterOS 7 (seen on CHR 7.25.3) stops answering one API connection for up to half a minute
// amid the hundreds of questions a settings page takes, while a new connection works at once. So a silent
// connection is given up and the question asked again on another.
func (s *session) inspect(ctx context.Context, args ...string) ([]map[string]string, bool, error) {
	c, err := s.connection(ctx)
	if err != nil {
		return nil, false, err
	}
	qctx, cancel := context.WithTimeout(ctx, inspectPatience)
	items, err := s.run(qctx, "/console/inspect", args...)
	silent := err != nil && qctx.Err() != nil && ctx.Err() == nil // whatever the error: the others may have closed it first
	cancel()
	if silent {
		if c.Quiet() >= inspectPatience/2 { // not when a download or a monitor goes on over it
			c.Close()
		}
		items, err = s.run(ctx, "/console/inspect", args...)
	}
	if err != nil {
		if missing(err) {
			return nil, false, nil
		}
		var te *api.Error
		if errors.As(err, &te) { // a menu it cannot inspect
			return nil, true, nil
		}
		return nil, false, err
	}
	return items, true, nil
}

func commas(ros string) string { return strings.ReplaceAll(ros, "/", ",") }

// children: the names below a menu, by node type.
func (s *session) children(ctx context.Context, ros string) (map[string]string, bool, error) {
	args := []string{"=request=child"}
	if ros != "" {
		args = append(args, "=path="+commas(ros))
	}
	items, ok, err := s.inspect(ctx, args...)
	if err != nil || !ok {
		return nil, ok, err
	}
	out := map[string]string{}
	for _, it := range items {
		if it["type"] == "child" {
			out[it["name"]] = it["node-type"]
		}
	}
	return out, true, nil
}

// exists tells which catalogue menus this router has.
func (s *session) menus(ctx context.Context) (map[string]bool, error) {
	have := map[string]bool{}
	parents := map[string]map[string]string{}
	for _, pg := range catalog {
		for _, sec := range pg.sections {
			parent, name := "", sec.ros
			if i := strings.LastIndex(sec.ros, "/"); i >= 0 {
				parent, name = sec.ros[:i], sec.ros[i+1:]
			}
			kids, seen := parents[parent]
			if !seen {
				var ok bool
				var err error
				kids, ok, err = s.children(ctx, parent)
				if err != nil {
					return nil, err
				}
				if !ok { // no inspect: ask the menu itself
					// Only lists have .id. Asked for the .id of /system/identity, RouterOS 6.49 drops every
					// API connection and leaves an autosupout.rif.
					var short []string
					if !sec.single {
						short = []string{"=.proplist=.id"}
					}
					_, err := s.run(ctx, "/"+sec.ros+"/print", short...)
					if err != nil && !missing(err) {
						var te *api.Error
						if !errors.As(err, &te) {
							return nil, err
						}
					}
					have[sec.ros] = err == nil
					continue
				}
				parents[parent] = kids
			}
			t := kids[name]
			have[sec.ros] = t == "dir" || t == "path"
		}
	}
	return have, nil
}

func (s *session) ConfigTree(ctx context.Context) (*config.Tree, error) {
	s.cfg.mu.Lock()
	if s.cfg.fresh() && s.cfg.tree != nil {
		t := s.cfg.tree
		s.cfg.mu.Unlock()
		return t, nil
	}
	s.cfg.mu.Unlock()

	have, err := s.menus(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.one(ctx, "/system/resource/print")
	if err != nil {
		return nil, err
	}
	t := &config.Tree{Source: "RouterOS " + firstWord(res["version"]), Root: config.Node{Title: "Settings"}}
	for _, pg := range catalog {
		if !slices.ContainsFunc(pg.sections, func(s secSpec) bool { return have[s.ros] }) {
			continue
		}
		n := &t.Root
		for i := range pg.menu {
			var next *config.Node
			for _, c := range n.Children {
				if c.Title == pg.menu[i] {
					next = c
				}
			}
			if next == nil {
				next = &config.Node{Title: pg.menu[i], Path: append([]string(nil), pg.menu[:i+1]...)}
				n.Children = append(n.Children, next)
			}
			n = next
		}
		n.Page = true
		words := []string{}
		for _, sec := range pg.sections {
			if have[sec.ros] {
				words = append(words, sec.title, "/"+sec.ros)
			}
		}
		t.Search = append(t.Search, config.SearchEntry{Path: pg.menu, Fields: words})
	}
	s.cfg.mu.Lock()
	s.cfg.at, s.cfg.have, s.cfg.tree, s.cfg.pages, s.cfg.types = time.Now(), have, t, map[string]*config.Page{}, map[string]map[string]config.Field{}
	s.cfg.mu.Unlock()
	return t, nil
}

func (s *session) ConfigPage(ctx context.Context, menu []string) (*config.Page, error) {
	key := config.PathKey(menu)
	s.cfg.mu.Lock()
	if !s.cfg.fresh() {
		s.cfg.mu.Unlock()
		if _, err := s.ConfigTree(ctx); err != nil {
			return nil, err
		}
		s.cfg.mu.Lock()
	}
	if p := s.cfg.pages[key]; p != nil {
		s.cfg.mu.Unlock()
		return p, nil
	}
	have := s.cfg.have
	s.cfg.mu.Unlock()

	i := slices.IndexFunc(catalog, func(p pageSpec) bool { return config.PathKey(p.menu) == key })
	if i < 0 {
		return nil, &config.WriteError{Message: "No such settings page"}
	}
	pg := catalog[i]
	p := &config.Page{Path: pg.menu, Title: pg.menu[len(pg.menu)-1]}
	for _, sec := range pg.sections {
		if !have[sec.ros] {
			continue
		}
		cs, err := s.section(ctx, sec)
		if err != nil {
			return nil, err
		}
		p.Sections = append(p.Sections, cs)
	}
	s.cfg.mu.Lock()
	s.cfg.pages[key] = p
	for _, cs := range p.Sections {
		s.cfg.types[cs.Path] = typesOf(cs)
	}
	s.cfg.mu.Unlock()
	return p, nil
}

// args a settings form never shows: they say where, not what.
var notFields = map[string]bool{"numbers": true, "copy-from": true, "place-before": true, ".id": true, "value-name": true}

// section builds one section from what the router says about the menu.
func (s *session) section(ctx context.Context, sec secSpec) (config.Section, error) {
	out := config.Section{Path: "/" + sec.ros, Title: sec.title, Kind: config.Collection, Methods: []string{"GET"}}
	if sec.single {
		out.Kind = config.Single
	}
	cmds, ok, err := s.children(ctx, sec.ros)
	if err != nil {
		return out, err
	}
	if !ok { // no inspect: the fields are what print gives
		return s.sectionFromValues(ctx, sec, out)
	}
	has := func(c string) bool { return cmds[c] == "cmd" }
	cmd := "set"
	switch {
	case sec.single:
		if has("set") {
			out.Methods = append(out.Methods, "PUT")
		}
	default:
		out.ItemPath = out.Path + "/{id}"
		if has("add") {
			out.Methods = append(out.Methods, "POST")
			cmd = "add"
		}
		if has("set") {
			out.ItemMethods = append(out.ItemMethods, "PUT")
		}
		if has("remove") {
			out.ItemMethods = append(out.ItemMethods, "DELETE")
		}
		if has("move") { // the order of the entries means something
			out.ItemMethods = append(out.ItemMethods, "MOVE")
		}
	}
	// The arguments of add, and those only set has (set may change what add cannot, and the other way).
	var names []string
	seen := map[string]bool{}
	for _, c := range []string{cmd, "set"} {
		if !has(c) || (c == "set" && cmd == "set" && len(names) > 0) {
			continue
		}
		args, _, err := s.children(ctx, sec.ros+"/"+c)
		if err != nil {
			return out, err
		}
		for _, a := range sortedArgs(args) {
			if !seen[a] && !notFields[a] {
				seen[a] = true
				names = append(names, a)
			}
		}
	}
	help := map[string]string{}
	if rows, _, err := s.inspect(ctx, "=request=syntax", "=path="+commas(sec.ros+"/"+cmd)); err == nil {
		for _, r := range rows {
			if r["symbol-type"] == "explanation" && r["symbol"] != "" {
				help[r["symbol"]] = r["text"]
			}
		}
	}
	fields := make([]config.Field, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	var firstErr error
	var em sync.Mutex
	for i, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rows, _, err := s.inspect(ctx, "=request=syntax", "=input=/"+sec.ros+"/"+cmd+" "+name+"=")
			if err != nil {
				em.Lock()
				if firstErr == nil {
					firstErr = err
				}
				em.Unlock()
			}
			defs := defsOf(rows)
			c := choiceOf(defs)
			if c.cut { // completion knows all the words
				all, _, err := s.inspect(ctx, "=request=completion", "=input=/"+sec.ros+"/"+cmd+" "+name+"=")
				if err == nil {
					c.words = nil
					for _, r := range all {
						if r["show"] == "true" {
							c.words = append(c.words, r["completion"])
						}
					}
				}
			}
			fields[i] = fieldOf(name, help[name], defs, c)
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return out, firstErr
	}
	out.Fields = arrange(fields)
	return out, nil
}

func sortedArgs(m map[string]string) []string {
	var out []string
	for k, t := range m {
		if t == "arg" {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// arrange: on / off first (as "enabled"), the name next, the comment last.
func arrange(fields []config.Field) []config.Field {
	rank := func(f config.Field) int {
		switch f.Key {
		case "enabled":
			return 0
		case "name":
			return 1
		case "comment":
			return 3
		}
		return 2
	}
	slices.SortStableFunc(fields, func(a, b config.Field) int { return rank(a) - rank(b) })
	return fields
}

// sectionFromValues: without /console/inspect (RouterOS 6 before it had one), every property print
// gives is a text field, and only the values tell a switch.
func (s *session) sectionFromValues(ctx context.Context, sec secSpec, out config.Section) (config.Section, error) {
	items, err := s.run(ctx, "/"+sec.ros+"/print")
	if err != nil {
		return out, writeError(err)
	}
	out.Methods = append(out.Methods, "PUT")
	if !sec.single {
		out.Methods = []string{"GET", "POST"}
		out.ItemPath, out.ItemMethods = out.Path+"/{id}", []string{"PUT", "DELETE"}
	}
	seen := map[string]bool{}
	var fields []config.Field
	for _, it := range items {
		for k, v := range it {
			if seen[k] || strings.HasPrefix(k, ".") || notFields[k] || readOnlyProps[k] {
				continue
			}
			seen[k] = true
			def := []defRow(nil)
			if v == "true" || v == "false" || v == "yes" || v == "no" {
				def = []defRow{{symbol: k, text: "yes | no"}}
			}
			fields = append(fields, fieldOf(k, "", def, choiceOf(def)))
		}
	}
	slices.SortFunc(fields, func(a, b config.Field) int { return strings.Compare(a.Key, b.Key) })
	if known := oldFields[sec.ros]; known != "" { // these first, in their order
		var first []config.Field
		names := strings.Fields(known)
		if !oldNoSwitch[sec.ros] {
			names = append(names, "disabled")
		}
		if !oldNoComment[sec.ros] {
			names = append(names, "comment")
		}
		for _, n := range names {
			n, isSwitch := strings.CutSuffix(n, "!")
			var def []defRow
			if isSwitch {
				def = []defRow{{symbol: n, text: "yes | no"}}
			}
			f := fieldOf(n, "", def, choiceOf(def))
			first = append(first, f)
			fields = slices.DeleteFunc(fields, func(o config.Field) bool { return o.Key == f.Key })
		}
		fields = append(first, fields...)
	}
	out.Fields = arrange(fields)
	return out, nil
}

// oldFields: the main properties of the lists of RouterOS 6, which cannot tell them itself, and whose
// print leaves out what is not set: without this an empty list could not get its first entry. "!" marks a switch.
// Each name was tried on RouterOS 6.49.24.
var oldFields = map[string]string{
	"interface/vlan":        "name vlan-id interface mtu arp use-service-tag!",
	"interface/list":        "name include exclude",
	"interface/list/member": "interface list",
	"interface/wireless": "name ssid mode band channel-width frequency security-profile country wireless-protocol " +
		"tx-power-mode hide-ssid! default-authentication! default-forwarding! wps-mode master-interface",
	"interface/wireless/security-profiles": "name mode authentication-types unicast-ciphers group-ciphers " +
		"wpa-pre-shared-key wpa2-pre-shared-key",
	"interface/bridge":         "name protocol-mode vlan-filtering! pvid admin-mac auto-mac! mtu arp priority igmp-snooping! dhcp-snooping!",
	"interface/bridge/port":    "bridge interface pvid frame-types ingress-filtering! edge horizon hw! path-cost priority trusted!",
	"interface/bridge/vlan":    "bridge vlan-ids tagged untagged",
	"ip/address":               "address interface network",
	"ip/route":                 "dst-address gateway distance check-gateway pref-src routing-mark scope target-scope",
	"ip/dns/static":            "name address type cname regexp ttl forward-to",
	"ip/dhcp-server":           "name interface address-pool lease-time authoritative add-arp! relay lease-script",
	"ip/dhcp-server/network":   "address gateway netmask dns-server ntp-server domain next-server boot-file-name",
	"ip/dhcp-server/lease":     "address mac-address client-id server lease-time rate-limit block-access!",
	"ip/dhcp-client":           "interface add-default-route default-route-distance use-peer-dns! use-peer-ntp!",
	"ip/pool":                  "name ranges next-pool",
	"ip/firewall/filter":       "chain action protocol src-address dst-address src-port dst-port src-address-list dst-address-list in-interface out-interface in-interface-list out-interface-list connection-state connection-nat-state jump-target reject-with log! log-prefix",
	"ip/firewall/nat":          "chain action to-addresses to-ports protocol src-address dst-address src-port dst-port src-address-list dst-address-list in-interface out-interface in-interface-list out-interface-list jump-target log! log-prefix",
	"ip/firewall/mangle":       "chain action new-connection-mark new-packet-mark new-routing-mark new-mss passthrough! protocol src-address dst-address src-port dst-port in-interface out-interface connection-state connection-mark packet-mark tcp-flags tcp-mss log! log-prefix",
	"ip/firewall/address-list": "list address timeout",
	"user":                     "name group password address",
	"user/group":               "name policy",
	"system/scheduler":         "name on-event start-date start-time interval policy",
	"system/logging":           "topics action prefix",
	"system/logging/action":    "name target remote remote-port memory-lines disk-file-name disk-lines-per-file",
	"snmp/community":           "name addresses security read-access! write-access!",
}

// Lists without a comment or without on / off on RouterOS 6.
var (
	oldNoComment = map[string]bool{"ip/dhcp-server": true, "system/logging": true}
	oldNoSwitch  = map[string]bool{"interface/list": true, "interface/wireless/security-profiles": true, "ip/dhcp-server/network": true,
		"ip/pool": true, "user/group": true, "system/logging/action": true}
)

// Properties print gives that are never set.
var readOnlyProps = map[string]bool{"dynamic": true, "invalid": true, "running": true, "inactive": true, "actual-interface": true,
	"bytes": true, "packets": true, "slave": true, "builtin": true, "default": true}

// --- types from the syntax tree ---

type defRow struct {
	symbol string
	nested int
	text   string
	prose  bool // says in words what goes there ("time interval"), not a list to choose from
}

func defsOf(rows []map[string]string) []defRow {
	var out []defRow
	for _, r := range rows {
		if r["symbol-type"] != "definition" && r["symbol-type"] != "explanation" {
			continue
		}
		n, _ := strconv.Atoi(r["nested"])
		out = append(out, defRow{symbol: r["symbol"], nested: n, text: r["text"], prose: r["symbol-type"] == "explanation"})
	}
	return out
}

var (
	rangeRe   = regexp.MustCompile(`^(-?\d+)\.\.(-?\d+)\s*\(integer number\)`)
	literalRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+.:-]*$`)
	secretRe  = regexp.MustCompile(`(^|-)(password|secret|passphrase|private-key|preshared-key|auth-key)$`)
)

// defNode: the definitions as the tree their nesting makes.
type defNode struct {
	symbol, text string
	prose        bool
	kids         []*defNode
}

func defTree(defs []defRow) *defNode {
	if len(defs) == 0 {
		return nil
	}
	root := &defNode{symbol: defs[0].symbol, text: defs[0].text, prose: defs[0].prose}
	path := []*defNode{root} // path[n]: the latest node of depth n
	for _, d := range defs[1:] {
		depth := min(max(d.nested, 1), len(path))
		n := &defNode{symbol: d.symbol, text: d.text, prose: d.prose}
		path[depth-1].kids = append(path[depth-1].kids, n)
		path = append(path[:depth], n)
	}
	return root
}

// choice is what an argument takes: words to choose from, and other things described in text ("time interval").
type choice struct {
	words, free []string
	cut         bool // the router shortened the list of words with "..."
}

func typeName(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }

// choices walks the tree: "Enum | Time" goes on in the definitions of Enum and Time below it, an empty
// text in all of them. Definitions named in lower case explain a word, they are not types.
func (n *defNode) choices(c *choice) {
	if n.prose && len(n.kids) == 0 {
		c.free = append(c.free, n.text)
		return
	}
	if n.text == "" {
		if len(n.kids) == 0 {
			c.free = append(c.free, "")
		}
		for _, k := range n.kids {
			if k.symbol == "" || typeName(k.symbol) {
				k.choices(c)
			}
		}
		return
	}
	if strings.ContainsAny(n.text, "[]") { // a composed value: "Address[/Netmask]"
		c.free = append(c.free, n.text)
		if len(n.kids) > 0 { // its first part may name words ("[!]Protocol")
			var sub choice
			n.kids[0].choices(&sub)
			c.words, c.cut = append(c.words, sub.words...), c.cut || sub.cut
		}
		return
	}
	types, used := 0, map[*defNode]bool{}
	for _, k := range n.kids {
		if typeName(k.symbol) {
			types++
		}
	}
	for _, a := range strings.Split(n.text, "|") {
		a = strings.TrimSpace(a)
		var kid *defNode
		for _, k := range n.kids { // "Day | Day" are two definitions, in order
			if typeName(k.symbol) && k.symbol == a && (kid == nil || used[kid] && !used[k]) {
				kid = k
			}
		}
		switch {
		case kid != nil:
			used[kid] = true
			kid.choices(c)
		case a == "...":
			c.cut = true
		case a == "":
		case types > 0 || !literalRe.MatchString(a) || strings.Contains(a, "..") || a == "A.B.C.D":
			c.free = append(c.free, a)
		default:
			c.words = append(c.words, a)
		}
	}
}

func choiceOf(defs []defRow) choice {
	var c choice
	if t := defTree(defs); t != nil {
		t.choices(&c)
	}
	return c
}

// fieldOf makes a form field of an argument. Words alone make a select; words next to something else
// ("auto" or a time) are suggestions of a text field.
func fieldOf(name, help string, defs []defRow, c choice) config.Field {
	f := config.Field{Key: name, Label: label(name), Help: help, Type: "string", Input: "input"}
	if name == "disabled" {
		return config.Field{Key: "enabled", Label: "Enabled", Type: "boolean", Input: "switch", Default: true}
	}
	f.Secret = secretRe.MatchString(name)
	var options []config.Option
	for _, w := range c.words {
		if !slices.ContainsFunc(options, func(o config.Option) bool { return o.Value == w }) {
			options = append(options, config.Option{Value: w, Label: w})
		}
	}
	has := func(w string) bool { return slices.Contains(c.words, w) }
	isList := len(defs) > 0 && strings.Contains(defs[0].text, "[,") // several values in one: a suggestion would replace them all
	switch {
	case f.Secret:
	case len(c.free) == 0 && len(options) == 2 && (has("yes") && has("no") || has("true") && has("false")):
		f.Type, f.Input = "boolean", "switch"
	case len(c.words) == 0 && len(c.free) == 1 && rangeRe.MatchString(c.free[0]):
		m := rangeRe.FindStringSubmatch(c.free[0])
		f.Type, f.Format = "integer", m[1]+".."+m[2]
		if f.Help == "" {
			f.Help = "From " + m[1] + " to " + m[2]
		}
	case len(c.free) == 0 && len(options) > 1:
		f.Input, f.Options = "select", options
	default:
		if !isList {
			f.Options = options
		}
		if f.Help == "" {
			f.Help = strings.Join(slices.DeleteFunc(slices.Concat(c.words, c.free), func(s string) bool { return s == "" }), " or ")
		}
	}
	return f
}

var upperWords = map[string]string{"dns": "DNS", "ip": "IP", "ipv6": "IPv6", "mac": "MAC", "mtu": "MTU", "l2mtu": "L2MTU",
	"arp": "ARP", "dhcp": "DHCP", "ntp": "NTP", "snmp": "SNMP", "vlan": "VLAN", "id": "ID", "mss": "MSS", "ttl": "TTL",
	"tcp": "TCP", "udp": "UDP", "icmp": "ICMP", "nat": "NAT", "ssid": "SSID", "pvid": "PVID", "rx": "RX", "tx": "TX",
	"ppp": "PPP", "pppoe": "PPPoE", "utc": "UTC", "dst": "Dst", "src": "Src", "doh": "DoH", "cpu": "CPU",
	"igmp": "IGMP", "stp": "STP", "rstp": "RSTP", "mstp": "MSTP", "sfp": "SFP", "poe": "PoE", "ospf": "OSPF", "bgp": "BGP"}

// label: "dns-server" -> "DNS server".
func label(key string) string {
	parts := strings.Split(key, "-")
	for i, p := range parts {
		if u, ok := upperWords[p]; ok {
			parts[i] = u
		} else if i == 0 {
			parts[i] = capital(p)
		}
	}
	return strings.Join(parts, " ")
}

// --- reading and writing ---

func typesOf(cs config.Section) map[string]config.Field {
	out := map[string]config.Field{}
	for _, f := range cs.Fields {
		out[f.Key] = f
	}
	return out
}

func (s *session) fieldTypes(ctx context.Context, sec secSpec) map[string]config.Field {
	s.cfg.mu.Lock()
	known := s.cfg.types["/"+sec.ros]
	s.cfg.mu.Unlock()
	if known != nil {
		return known
	}
	// Not shown yet (a snapshot reads every page): read its fields now.
	cs, err := s.section(ctx, sec)
	if err != nil {
		return map[string]config.Field{}
	}
	return typesOf(cs)
}

// entry turns a RouterOS item into form values: ".id" -> "id", "disabled" -> "enabled", switches as
// booleans, numbers as numbers.
func entry(it map[string]string, types map[string]config.Field) map[string]any {
	out := map[string]any{}
	for k, v := range it {
		switch {
		case k == ".id":
			out["id"] = v
		case k == "disabled":
			out["enabled"] = !yes(v)
		case strings.HasPrefix(k, "."):
		default:
			f := types[k]
			switch {
			case f.Type == "boolean":
				out[k] = yes(v)
			case f.Type == "integer":
				if n, err := strconv.ParseInt(v, 10, 64); err == nil {
					out[k] = n
				} else {
					out[k] = v
				}
			default:
				out[k] = v
			}
		}
	}
	return out
}

func (s *session) ConfigRead(ctx context.Context, path string, _ bool) (any, error) {
	sec, id, ok := sectionOf(path)
	if !ok {
		return nil, &config.WriteError{Message: "No such settings section"}
	}
	items, err := s.run(ctx, "/"+sec.ros+"/print")
	if err != nil {
		if missing(err) {
			return nil, config.ErrNotInstalled
		}
		return nil, writeError(err)
	}
	types := s.fieldTypes(ctx, sec)
	if sec.single {
		if len(items) == 0 {
			return map[string]any{}, nil
		}
		return entry(items[0], types), nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if id != "" && it[".id"] != id {
			continue
		}
		if sec.ros == "ip/service" && yes(it["dynamic"]) { // open connections and the router's own ports, not settings
			continue
		}
		out = append(out, entry(it, types))
	}
	if id != "" {
		if len(out) == 0 {
			return nil, &config.WriteError{Message: "No such entry: it may have been removed"}
		}
		return out[0], nil
	}
	return out, nil
}

// words of a change: switches as yes / no, lists joined with commas, "enabled" as "disabled".
func writeArgs(body any, single bool) ([]string, error) {
	m, ok := body.(map[string]any)
	if !ok {
		if body == nil {
			return nil, nil
		}
		return nil, &config.WriteError{Message: "Bad request"}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		v := m[k]
		if k == "id" || strings.HasPrefix(k, ".") || strings.ContainsAny(k, "= \n") {
			continue
		}
		if k == "enabled" && !single { // single settings (NTP client, SNMP) have an "enabled" of their own
			k, v = "disabled", !truthy(v)
		}
		var s string
		switch x := v.(type) {
		case nil:
		case bool:
			s = map[bool]string{true: "yes", false: "no"}[x]
		case float64:
			s = strconv.FormatFloat(x, 'f', -1, 64)
		case []any:
			parts := make([]string, len(x))
			for i, p := range x {
				parts[i] = fmt.Sprint(p)
			}
			s = strings.Join(parts, ",")
		default:
			s = fmt.Sprint(x)
		}
		out = append(out, "="+k+"="+s)
	}
	return out, nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "yes" || x == "1"
	case float64:
		return x != 0
	}
	return false
}

func (s *session) ConfigWrite(ctx context.Context, method, path string, body any) (any, error) {
	sec, id, ok := sectionOf(path)
	if !ok {
		return nil, &config.WriteError{Message: "No such settings section"}
	}
	args, err := writeArgs(body, sec.single)
	if err != nil {
		return nil, err
	}
	menu := "/" + sec.ros
	// A field left empty: a new entry goes without it, an existing one has it unset.
	var empty []string
	if !sec.single {
		args = slices.DeleteFunc(args, func(a string) bool {
			if k, ok := strings.CutSuffix(a[1:], "="); ok {
				empty = append(empty, k)
				return true
			}
			return false
		})
	}
	switch {
	case method == "POST" && id == "" && !sec.single:
		c, err := s.connection(ctx)
		if err != nil {
			return nil, err
		}
		_, done, err := c.Call(ctx, menu+"/add", args...)
		if err != nil {
			return nil, settingsError(err)
		}
		s.optionsChanged()
		return map[string]any{"id": done["ret"]}, nil
	case method == "PUT" && (sec.single || id != ""):
		if len(args) > 0 {
			if id != "" {
				args = append([]string{"=.id=" + id}, args...)
			}
			_, err = s.run(ctx, menu+"/set", args...)
		}
		for _, k := range empty {
			if err != nil {
				break
			}
			err = s.clear(ctx, menu, id, k)
		}
	case method == "MOVE" && id != "": // to stand right before another entry
		m, _ := body.(map[string]any)
		before, _ := m["before"].(string)
		if !strings.HasPrefix(before, "*") {
			return nil, &config.WriteError{Message: "Say before which entry"}
		}
		_, err = s.run(ctx, menu+"/move", "=numbers="+id, "=destination="+before)
	case method == "DELETE" && id != "":
		_, err = s.run(ctx, menu+"/remove", "=.id="+id)
	default:
		return nil, &config.WriteError{Message: "This change is not possible here"}
	}
	if err != nil {
		return nil, settingsError(err)
	}
	s.optionsChanged()
	return nil, nil
}

// clear empties one property of an entry. Many take unset only: an empty protocol or address is a bad
// value to set. The others (a comment) do not know unset and are set to nothing.
func (s *session) clear(ctx context.Context, menu, id, key string) error {
	_, err := s.run(ctx, menu+"/unset", "=.id="+id, "=value-name="+key)
	var te *api.Error
	if errors.As(err, &te) {
		_, err = s.run(ctx, menu+"/set", "=.id="+id, "="+key+"=")
	}
	return err
}

// optionsChanged: forms offer what the router has (interfaces, lists, groups), and a change may add to it.
func (s *session) optionsChanged() {
	s.cfg.mu.Lock()
	clear(s.cfg.pages)
	s.cfg.mu.Unlock()
}

// The field a refusal names. RouterOS 7: "missing =address=", "value of vlan-id out of range (1..4094)",
// "input does not match any value of action", "invalid value x for vlan-id, an integer required",
// "invalid value for argument network"; RouterOS 6: "missing value(s) of argument(s) address".
var argInMessage = []*regexp.Regexp{
	regexp.MustCompile(`missing =([a-z0-9.-]+)=`),
	regexp.MustCompile(`(?:argument(?:\(s\))?|value (?:of|for)(?: argument)?)\s+([a-z0-9]+(?:[.-][a-z0-9]+)*)`),
	regexp.MustCompile(`invalid value .* ?for ([a-z0-9]+(?:[.-][a-z0-9]+)*)`),
}

// settingsError ties a refusal to the field it names.
func settingsError(err error) error {
	var te *api.Error
	if !errors.As(err, &te) {
		return err
	}
	we := &config.WriteError{Message: capital(te.Message)}
	for _, re := range argInMessage {
		m := re.FindStringSubmatch(te.Message)
		if m == nil {
			continue
		}
		key := m[1]
		if key == "disabled" {
			key = "enabled"
		}
		msg := capital(te.Message)
		if strings.HasPrefix(te.Message, "missing ") { // "missing =address="
			msg = "Required"
			we.Message = label(key) + " is required"
		}
		we.Fields = []config.FieldError{{Field: key, Message: msg}}
		break
	}
	return we
}
