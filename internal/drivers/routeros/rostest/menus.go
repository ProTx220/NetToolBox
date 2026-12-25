package rostest

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nettoolbox/internal/drivers/routeros/api"
)

// Settings menus of the pretend router: what /console/inspect tells about them, and their entries,
// which print, add, set and remove change. With V6 there is no /console/inspect, as on old RouterOS 6.

type marg struct {
	name, help, def string
	more            [][2]string // further definitions it refers to: symbol, text
}

type mmenu struct {
	path     string // "ip/address"
	single   bool
	cmds     []string
	args     []marg
	required []string
}

var (
	argDisabled = marg{"disabled", "Defines whether item is ignored or used", "yes | no", nil}
	argComment  = marg{"comment", "Short description of the item", "string value", nil}
	argCopy     = marg{"copy-from", "Item number", "string value", nil}
	listCmds    = []string{"add", "disable", "edit", "enable", "export", "find", "print", "remove", "set"}
)

func wordList(list string) [][2]string { return [][2]string{{"", list}} }

// choice: the words an argument takes; closed when it takes nothing else.
func (a marg) choice() (list []string, closed bool) {
	switch {
	case a.def == "" && len(a.more) > 0:
		return strings.Split(a.more[0][1], " | "), len(a.more) == 1
	case a.name == "protocol":
		return strings.Split(a.more[0][1], " | "), true
	}
	return nil, false
}

var mockMenus = []mmenu{
	{path: "ip/address", cmds: listCmds, required: []string{"address", "interface"}, args: []marg{
		{"address", "Local IP address", "Address[/Netmask]", [][2]string{{"Address", "A.B.C.D (IP address)"}, {"Netmask", "IpNetmask | Num"},
			{"IpNetmask", "A.B.C.D"}, {"Num", "0..32 (integer number)"}}},
		{"interface", "Interface name", "string value", nil},
		{"network", "Network prefix", "A.B.C.D (IP address)", nil},
		argComment, argCopy, argDisabled,
	}},
	{path: "ip/dns", single: true, cmds: []string{"cache", "export", "print", "set"}, args: []marg{
		{"servers", "List of DNS server IPv4/IPv6 addresses", "IP address[,IP address]", nil},
		{"allow-remote-requests", "Specifies whether to allow network requests", "yes | no", nil},
		{"cache-size", "Specifies the size of DNS cache in KiB", "Num", [][2]string{{"Num", "64..4294967295 (integer number)"}}},
		{"max-udp-packet-size", "Maximum size of allowed UDP packet", "50..65507 (integer number)", nil},
	}},
	{path: "ip/dns/static", cmds: listCmds, required: []string{"name"}, args: []marg{
		{"name", "DNS name to be resolved", "string value", nil},
		{"address", "Resolved IP address", "A.B.C.D (IP address)", nil},
		{"type", "Type of the DNS record", "", wordList("A | AAAA | CNAME | FWD | MX | NS | NXDOMAIN | SRV | TXT")},
		{"ttl", "Time-to-live of the record", "time interval", nil},
		argComment, argDisabled,
	}},
	{path: "ip/firewall/filter", cmds: append(slices.Clone(listCmds), "move", "reset-counters", "unset"), required: []string{"chain"}, args: []marg{
		{"chain", "Chain the rule belongs to", "", append(wordList("input | forward | output"), [2]string{"", "string value"})},
		{"action", "Action to take if packet is matched by the rule", "", wordList("accept | add-dst-to-address-list | add-src-to-address-list | drop | fasttrack-connection | jump | log | passthrough | reject | return")},
		{"address-list-timeout", "Time after which the address leaves the list", "AddressListTimeout | AddressListTimeout", [][2]string{
			{"AddressListTimeout", "none-dynamic | none-static"}, {"AddressListTimeout", "0s..35w3d13h13m56s    (time interval)"}}},
		{"protocol", "Matches particular IP protocol", "[!]Protocol", [][2]string{{"Protocol", "icmp | igmp | ipencap | tcp | udp | vrrp"}, {"tcp", "transmission control protocol"}}},
		{"src-address", "Matches packets whose source is equal to specified IP", "string value", nil},
		{"dst-address", "Matches packets whose destination is equal to specified IP", "string value", nil},
		{"dst-port", "List of destination port numbers or port number ranges", "string value", nil},
		{"in-interface", "Interface the packet has entered the router", "string value", nil},
		{"connection-state", "Interprets the connection tracking analysis data", "string value", nil},
		{"log", "Add a message to the log", "yes | no", nil},
		{"place-before", "Item number", "string value", nil},
		argComment, argCopy, argDisabled,
	}},
	{path: "ip/service", cmds: []string{"disable", "enable", "export", "print", "set"}, args: []marg{
		{"port", "Port the service listens on", "1..65535 (integer number)", nil},
		{"address", "List of IP/IPv6 prefixes from which the service is accessible", "string value", nil},
		{"numbers", "List of item numbers", "string value", nil},
		argDisabled,
	}},
	{path: "system/identity", single: true, cmds: []string{"export", "print", "set"}, args: []marg{
		{"name", "Name of the router", "string value", nil},
	}},
	{path: "system/clock", single: true, cmds: []string{"export", "print", "set"}, args: []marg{
		{"time-zone-name", "Time zone", "string value", nil},
		{"time-zone-autodetect", "Detect the time zone from the public IP address", "yes | no", nil},
	}},
	{path: "interface/vlan", cmds: listCmds, required: []string{"name", "vlan-id", "interface"}, args: []marg{
		{"name", "Interface name", "string value", nil},
		{"vlan-id", "Virtual LAN identifier or tag", "1..4094 (integer number)", nil},
		{"interface", "Name of physical interface on top of which VLAN will work", "string value", nil},
		{"mtu", "Layer3 Maximum transmission unit", "Num", [][2]string{{"Num", "0..65535 (integer number)"}}},
		{"arp", "Address Resolution Protocol mode", "", wordList("disabled | enabled | local-proxy-arp | proxy-arp | reply-only")},
		argComment, argCopy, argDisabled,
	}},
	{path: "system/ntp/client", single: true, cmds: []string{"export", "print", "set"}, args: []marg{
		{"enabled", "Defines whether the client is on", "yes | no", nil},
		{"mode", "Mode the client works in", "", wordList("broadcast | manycast | multicast | unicast")},
		{"servers", "Addresses of the servers", "string value", nil},
	}},
	{path: "tool/bandwidth-server", single: true, cmds: []string{"export", "print", "set"}, args: []marg{
		{"enabled", "Defines whether the server is on", "yes | no", nil},
		{"authenticate", "Only for users of the router", "yes | no", nil},
	}},
	{path: "snmp", single: true, cmds: []string{"export", "print", "set"}, args: []marg{
		{"enabled", "Used to disable/enable SNMP service", "yes | no", nil},
		{"contact", "Contact information", "string value", nil},
		{"location", "Location information", "string value", nil},
		{"trap-version", "Version of the SNMP protocol for traps", "1..3 (integer number)", nil},
	}},
	{path: "snmp/community", cmds: listCmds, required: []string{"name"}, args: []marg{
		{"name", "Name of the community", "string value", nil},
		{"addresses", "Addresses from which it may be used", "string value", nil},
		{"read-access", "Whether read access is enabled", "yes | no", nil},
		{"write-access", "Whether write access is enabled", "yes | no", nil},
		{"authentication-password", "Password for the connection", "string value", nil},
		argComment, argDisabled,
	}},
	{path: "user", cmds: listCmds, required: []string{"name", "group"}, args: []marg{
		{"name", "User name", "string value", nil},
		{"group", "Name of the group the user belongs to", "string value", nil},
		{"password", "User password", "string value", nil},
		{"address", "Host or network address from which the user may log in", "string value", nil},
		argComment, argCopy, argDisabled,
	}},
}

func menuOf(path string) *mmenu {
	for i := range mockMenus {
		if mockMenus[i].path == path {
			return &mockMenus[i]
		}
	}
	return nil
}

// store: entries of the list menus and the values of the single ones, made on first use.
type store struct {
	lists  map[string][]map[string]string
	single map[string]map[string]string
	next   int
}

func (s *Server) initStore() {
	if s.st.lists != nil {
		return
	}
	b := s.bool
	s.st.next = 100
	s.st.lists = map[string][]map[string]string{
		"ip/address": {
			{".id": "*1", "address": "192.168.88.1/24", "network": "192.168.88.0", "interface": "bridge", "comment": "defconf",
				"dynamic": b(false), "invalid": b(false), "disabled": b(false)},
			{".id": "*2", "address": "203.0.113.10/24", "network": "203.0.113.0", "interface": "ether1",
				"dynamic": b(true), "invalid": b(false), "disabled": b(false)},
			{".id": "*3", "address": "10.20.0.1/24", "network": "10.20.0.0", "interface": "vlan20",
				"dynamic": b(false), "invalid": b(false), "disabled": b(false)},
			{".id": "*4", "address": "10.99.0.1/24", "network": "10.99.0.0", "interface": "wg0",
				"dynamic": b(false), "invalid": b(false), "disabled": b(true)},
		},
		"ip/dns/static": {
			{".id": "*1", "name": "router.lan", "address": "192.168.88.1", "type": "A", "ttl": "1d", "disabled": b(false), "dynamic": b(false)},
		},
		"ip/firewall/filter": {
			{".id": "*1", "chain": "input", "action": "accept", "connection-state": "established,related,untracked",
				"comment": "defconf: accept established,related,untracked", "log": b(false), "disabled": b(false), "dynamic": b(false)},
			{".id": "*2", "chain": "input", "action": "drop", "connection-state": "invalid", "comment": "defconf: drop invalid",
				"log": b(false), "disabled": b(false), "dynamic": b(false)},
			{".id": "*3", "chain": "input", "action": "accept", "protocol": "icmp", "comment": "defconf: accept ICMP",
				"log": b(false), "disabled": b(false), "dynamic": b(false)},
			{".id": "*4", "chain": "input", "action": "drop", "in-interface": "ether1", "comment": "drop all from WAN",
				"log": b(false), "disabled": b(false), "dynamic": b(false)},
		},
		"ip/service": {},
		"interface/vlan": {
			{".id": "*1", "name": "vlan20", "vlan-id": "20", "interface": "bridge", "mtu": "1500", "arp": "enabled", "comment": "cameras",
				"running": b(true), "disabled": b(false)},
		},
		"snmp/community": {
			{".id": "*0", "name": "public", "addresses": "::/0", "read-access": b(true), "write-access": b(false), "disabled": b(false), "default": b(true)},
		},
		"user": {
			{".id": "*1", "name": "admin", "group": "full", "address": "", "comment": "system default user", "disabled": b(false)},
		},
	}
	if s.net != nil { // everybody has an address of the common network
		a := s.st.lists["ip/address"][0]
		a["address"], a["network"] = fmt.Sprintf("10.0.0.%d/24", s.nth), "10.0.0.0"
		if s.nth > 1 { // only the first one has the internet
			s.st.lists["ip/address"] = slices.Delete(s.st.lists["ip/address"], 1, 2)
		}
	}
	for i, sv := range []struct {
		name string
		port int
		off  bool
	}{{"telnet", 23, true}, {"ftp", 21, true}, {"www", 80, false}, {"ssh", 22, false}, {"www-ssl", 443, true},
		{"api", 8728, false}, {"winbox", 8291, false}, {"api-ssl", 8729, true}} {
		s.st.lists["ip/service"] = append(s.st.lists["ip/service"], map[string]string{".id": fmt.Sprintf("*%d", i+1),
			"name": sv.name, "port": strconv.Itoa(sv.port), "address": "", "disabled": b(sv.off), "invalid": b(false)})
	}
	s.st.single = map[string]map[string]string{
		"ip/dns": {"servers": "1.1.1.1,9.9.9.9", "dynamic-servers": "203.0.113.53", "allow-remote-requests": b(true),
			"cache-size": "2048", "max-udp-packet-size": "4096", "cache-used": "112"},
		"system/clock": {"time": "09:00:00", "date": "2026-12-08", "time-zone-name": "Europe/Kyiv", "time-zone-autodetect": b(true),
			"gmt-offset": "+02:00"},
		"system/ntp/client":     {"enabled": b(false), "mode": "unicast", "servers": "", "status": "stopped"},
		"tool/bandwidth-server": {"enabled": b(true), "authenticate": b(true)},
		"snmp":                  {"enabled": b(false), "contact": "", "location": "", "trap-version": "1", "engine-id": "80003a8c04"},
	}
}

var rangeDef = regexp.MustCompile(`^(\d+)\.\.(\d+) \(integer number\)$`)

// menuCommand answers print, add, set and remove of a settings menu. ok is false for other commands.
func (s *Server) menuCommand(cmd string, args map[string]string) (items []map[string]string, done map[string]string, trap *api.Error, ok bool) {
	i := strings.LastIndex(cmd, "/")
	if i <= 0 {
		return nil, nil, nil, false
	}
	path, verb := cmd[1:i], cmd[i+1:]
	m := menuOf(path)
	if m == nil || path == "system/identity" { // the identity has its own answers
		return nil, nil, nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initStore()
	if m.single {
		cur := s.st.single[path]
		switch verb {
		case "print":
			return []map[string]string{cloneMap(cur)}, nil, nil, true
		case "set":
			if t := s.check(m, args); t != nil {
				return nil, nil, t, true
			}
			for k, v := range args {
				cur[k] = v
			}
			return nil, nil, nil, true
		}
		return nil, nil, &api.Error{Message: "no such command"}, true
	}
	list := s.st.lists[path]
	find := func(id string) int {
		return slices.IndexFunc(list, func(it map[string]string) bool { return it[".id"] == id })
	}
	switch verb {
	case "print":
		out := make([]map[string]string, len(list))
		for j, it := range list {
			out[j] = cloneMap(it)
		}
		return out, nil, nil, true
	case "add":
		if !slices.Contains(m.cmds, "add") {
			return nil, nil, &api.Error{Message: "no such command"}, true
		}
		var miss []string
		for _, r := range m.required {
			if args[r] == "" {
				miss = append(miss, r)
			}
		}
		if len(miss) > 0 && !s.V6 {
			return nil, nil, &api.Error{Message: "missing =" + miss[0] + "="}, true
		}
		if len(miss) > 0 {
			return nil, nil, &api.Error{Category: 1, Message: "missing value(s) of argument(s) " + strings.Join(miss, ", ")}, true
		}
		if t := s.check(m, args); t != nil {
			return nil, nil, t, true
		}
		s.st.next++
		it := map[string]string{".id": fmt.Sprintf("*%X", s.st.next), "disabled": s.bool(false)}
		for k, v := range args {
			it[k] = v
		}
		s.st.lists[path] = append(list, it)
		return nil, map[string]string{"ret": it[".id"]}, nil, true
	case "set":
		j := find(args[".id"])
		if j < 0 {
			return nil, nil, &api.Error{Category: 1, Message: "no such item"}, true
		}
		if yes(list[j]["dynamic"]) {
			return nil, nil, &api.Error{Category: 1, Message: "failure: can not change dynamic"}, true
		}
		if t := s.check(m, args); t != nil {
			return nil, nil, t, true
		}
		for k, v := range args {
			if k != ".id" {
				list[j][k] = v
			}
		}
		return nil, nil, nil, true
	case "unset":
		j, k := find(args[".id"]), args["value-name"]
		if !slices.Contains(m.cmds, "unset") {
			return nil, nil, &api.Error{Message: "no such command"}, true
		}
		if j < 0 {
			return nil, nil, &api.Error{Category: 1, Message: "no such item"}, true
		}
		if k == "comment" || slices.Contains(m.required, k) {
			return nil, nil, &api.Error{Message: "input does not match any value of value-name"}, true
		}
		delete(list[j], k)
		return nil, nil, nil, true
	case "move":
		from, to := find(args["numbers"]), find(args["destination"])
		if !slices.Contains(m.cmds, "move") {
			return nil, nil, &api.Error{Message: "no such command"}, true
		}
		if from < 0 || to < 0 {
			return nil, nil, &api.Error{Category: 1, Message: "no such item"}, true
		}
		it := list[from]
		list = slices.Delete(slices.Clone(list), from, from+1)
		if from < to {
			to--
		}
		s.st.lists[path] = slices.Insert(list, to, it)
		return nil, nil, nil, true
	case "remove":
		j := find(args[".id"])
		if j < 0 {
			return nil, nil, &api.Error{Category: 1, Message: "no such item"}, true
		}
		if !slices.Contains(m.cmds, "remove") {
			return nil, nil, &api.Error{Message: "no such command"}, true
		}
		s.st.lists[path] = slices.Delete(list, j, j+1)
		return nil, nil, nil, true
	}
	return nil, nil, nil, false
}

// check: switches take yes / no, numbers their range, choices one of theirs.
func (s *Server) check(m *mmenu, args map[string]string) *api.Error {
	for k, v := range args {
		if k == ".id" {
			continue
		}
		j := slices.IndexFunc(m.args, func(a marg) bool { return a.name == k })
		if j < 0 {
			return &api.Error{Category: 1, Message: "unknown parameter " + k}
		}
		def := m.args[j].def
		for _, d := range m.args[j].more {
			if d[0] == def {
				def = d[1]
			}
		}
		switch {
		case def == "yes | no":
			if v != "yes" && v != "no" && v != "true" && v != "false" {
				return &api.Error{Category: 1, Message: "invalid value for argument " + k}
			}
			args[k] = s.bool(v == "yes" || v == "true")
		case rangeDef.MatchString(def) && v != "":
			r := rangeDef.FindStringSubmatch(def)
			n, err := strconv.ParseInt(v, 10, 64)
			lo, _ := strconv.ParseInt(r[1], 10, 64)
			hi, _ := strconv.ParseInt(r[2], 10, 64)
			if err != nil || n < lo || n > hi {
				return &api.Error{Category: 1, Message: fmt.Sprintf("value of %s out of range (%s..%s)", k, r[1], r[2])}
			}
		default:
			list, closed := m.args[j].choice()
			switch {
			case !closed || slices.Contains(list, v):
			case v == "":
				return &api.Error{Category: 1, Message: "ambiguous value of " + k + ", more than one possible value matches input"}
			default:
				return &api.Error{Category: 1, Message: "input does not match any value of " + k}
			}
		}
	}
	return nil
}

func yes(v string) bool { return v == "true" || v == "yes" }

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// inspect answers /console/inspect: request=child and request=syntax, by path or by input.
func (s *Server) inspect(args map[string]string) ([]map[string]string, *api.Error) {
	if s.V6 {
		return nil, &api.Error{Message: "no such command prefix"}
	}
	path := strings.ReplaceAll(args["path"], ",", "/")
	switch args["request"] {
	case "child":
		return inspectChild(path)
	case "completion":
		return inspectCompletion(args["input"]), nil
	case "syntax":
		if in := args["input"]; in != "" {
			return inspectDefinition(in)
		}
		i := strings.LastIndex(path, "/")
		if i < 0 {
			return nil, nil
		}
		m := menuOf(path[:i])
		if m == nil {
			return nil, &api.Error{Category: 1, Message: "no such command"}
		}
		out := []map[string]string{{"type": "syntax", "symbol": "", "symbol-type": "collection", "nested": "0", "nonorm": "true"}}
		for _, a := range m.args {
			out = append(out, map[string]string{"type": "syntax", "symbol": a.name, "symbol-type": "explanation", "nested": "1",
				"nonorm": "false", "text": a.help})
		}
		return out, nil
	}
	return nil, &api.Error{Category: 1, Message: "invalid value for argument request"}
}

func inspectChild(path string) ([]map[string]string, *api.Error) {
	row := func(typ, name, node string) map[string]string {
		return map[string]string{"type": typ, "name": name, "node-type": node}
	}
	seen := map[string]bool{}
	var kids []map[string]string
	self := ""
	// A command of a menu: its arguments.
	if i := strings.LastIndex(path, "/"); i > 0 {
		if m := menuOf(path[:i]); m != nil && slices.Contains(m.cmds, path[i+1:]) {
			out := []map[string]string{row("self", path[i+1:], "cmd")}
			for _, a := range m.args {
				if path[i+1:] == "add" && a.name == "numbers" {
					continue
				}
				out = append(out, row("child", a.name, "arg"))
			}
			return out, nil
		}
	}
	if m := menuOf(path); m != nil {
		self = "dir"
		for _, c := range m.cmds {
			kids = append(kids, row("child", c, "cmd"))
		}
	}
	prefix := path + "/"
	if path == "" {
		prefix = ""
		self = "path"
	}
	for _, m := range mockMenus {
		if !strings.HasPrefix(m.path, prefix) {
			continue
		}
		name, _, _ := strings.Cut(m.path[len(prefix):], "/")
		if !seen[name] {
			seen[name] = true
			node := "dir"
			if path == "" {
				node = "path"
			}
			kids = append(kids, row("child", name, node))
		}
		if self == "" {
			self = "dir"
		}
	}
	if self == "" {
		return nil, &api.Error{Category: 1, Message: "no such command or directory (" + path + ")"}
	}
	name := path[strings.LastIndex(path, "/")+1:]
	return append([]map[string]string{row("self", name, self)}, kids...), nil
}

// argOf finds the argument "/ip/address/add address=" ends with.
func argOf(input string) (*marg, *api.Error) {
	cmdPath, arg, _ := strings.Cut(strings.TrimSpace(input), " ")
	arg = strings.TrimSuffix(arg, "=")
	i := strings.LastIndex(cmdPath, "/")
	m := menuOf(strings.TrimPrefix(cmdPath[:max(i, 0)], "/"))
	if m == nil {
		return nil, &api.Error{Category: 1, Message: "no such command"}
	}
	j := slices.IndexFunc(m.args, func(a marg) bool { return a.name == arg })
	if j < 0 {
		return nil, nil
	}
	return &m.args[j], nil
}

// inspectCompletion: all the words, among the signs that may start a value.
func inspectCompletion(input string) []map[string]string {
	row := func(text, show, note string) map[string]string {
		return map[string]string{"type": "completion", "completion": text, "show": show, "text": note, "style": "none",
			"offset": strconv.Itoa(len(input)), "preference": "96"}
	}
	out := []map[string]string{row("[", "false", "start of command substitution"), row("$", "false", "substitution")}
	if a, _ := argOf(input); a != nil {
		list, _ := a.choice()
		for _, w := range list {
			out = append(out, row(w, "true", ""))
		}
	}
	return out
}

// shorten: the syntax tree names five words at most, then "...".
func shorten(text string) string {
	if w := strings.Split(text, " | "); len(w) > 5 {
		return strings.Join(w[:5], " | ") + " | ..."
	}
	return text
}

// inspectDefinition: the type tree of "/ip/address/add address=".
func inspectDefinition(input string) ([]map[string]string, *api.Error) {
	a, trap := argOf(input)
	if a == nil {
		return nil, trap
	}
	def := func(sym string, nested int, text string) map[string]string {
		kind := "definition"
		if strings.HasSuffix(text, " value") || strings.HasSuffix(text, "interval)") || strings.HasSuffix(text, " protocol") {
			kind = "explanation"
		}
		return map[string]string{"type": "syntax", "symbol": sym, "symbol-type": kind, "nested": strconv.Itoa(nested),
			"nonorm": "false", "text": text}
	}
	out := []map[string]string{def(strings.ToUpper(a.name[:1])+a.name[1:], 0, a.def)}
	for k, d := range a.more {
		nested := 1
		if k > 1 || a.name == "protocol" && k > 0 { // the ones named by the ones before
			nested = 2
		}
		out = append(out, def(d[0], nested, shorten(d[1])))
	}
	return out, nil
}
