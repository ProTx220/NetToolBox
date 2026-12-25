package rutos

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	"nettoolbox/internal/config"
)

// Spec is a parsed RutOS OpenAPI document ("Vuci API") for one firmware version, ported from
// TeltoBox's ApiSpec: it turns paths into menu pages and sections, and schemas into fields.
type Spec struct {
	Source     string
	APIVersion string
	Firmware   string

	root      map[string]any
	paths     map[string]any
	propOrder map[string][]string // sorted keys -> keys in document order, per "properties" object
	endpoints []*endpoint
	byPath    map[string]int
	menu      *menuNode
}

type endpoint struct {
	path        string
	kind        config.Kind // "" = not shown
	methods     []string
	summary     string
	itemPath    string
	itemMethods []string
	bodyType    string
	pathParams  []string
	params      []config.Param
	menu        []string
	devices     []string
	hidden      bool
	allOptions  bool
}

type menuNode struct {
	title     string
	path      []string
	children  []*menuNode
	endpoints []int
}

var paramRe = regexp.MustCompile(`\{([^}]+)\}`)

func ParseSpec(raw []byte, source string) (*Spec, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	paths, ok := root["paths"].(map[string]any)
	if !ok {
		return nil, errors.New("not an OpenAPI document")
	}
	s := &Spec{Source: source, root: root, paths: paths, propOrder: scanPropertyOrder(raw), byPath: map[string]int{}}
	s.APIVersion, _ = at(root, "info.version").(string)
	s.Firmware, _ = at(root, "x-web.firmware_version").(string)
	s.build()
	return s, nil
}

// scanPropertyOrder records the original key order of every "properties" object
// (Go maps forget it, but forms should follow the order of the spec).
func scanPropertyOrder(s []byte) map[string][]string {
	type frame struct {
		isObject, isProps, expectKey bool
		lastKey                      string
		keys                         []string
	}
	out := map[string][]string{}
	var stack []frame
	n := len(s)
	for i := 0; i < n; i++ {
		c := s[i]
		switch c {
		case '"':
			start := i + 1
			i++
			for i < n && s[i] != '"' {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			if len(stack) > 0 && stack[len(stack)-1].isObject && stack[len(stack)-1].expectKey {
				f := &stack[len(stack)-1]
				f.lastKey = string(s[start:i])
				if f.isProps {
					f.keys = append(f.keys, f.lastKey)
				}
				f.expectKey = false
			}
		case '{', '[':
			props := c == '{' && len(stack) > 0 && stack[len(stack)-1].isObject && stack[len(stack)-1].lastKey == "properties"
			stack = append(stack, frame{isObject: c == '{', isProps: props, expectKey: c == '{'})
		case '}', ']':
			if len(stack) > 0 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.isProps && len(f.keys) > 1 {
					out[orderKey(f.keys)] = f.keys
				}
			}
		case ',':
			if len(stack) > 0 && stack[len(stack)-1].isObject {
				stack[len(stack)-1].expectKey = true
			}
		}
	}
	return out
}

func orderKey(keys []string) string {
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	return strings.Join(sorted, "\x1f")
}

func (s *Spec) orderedKeys(props map[string]any) []string {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if o, ok := s.propOrder[orderKey(keys)]; ok && len(o) == len(keys) {
		return o
	}
	return keys
}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func strs(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		out = append(out, text(e))
	}
	return out
}

func (s *Spec) ref(ref string) any {
	var cur any = s.root
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		cur = obj(cur)[part]
	}
	return cur
}

// resolve follows $ref and merges allOf / oneOf / anyOf into one object with an "x-order".
func (s *Spec) resolve(schema any, depth int) map[string]any {
	o := obj(schema)
	if depth > 16 || o == nil {
		return map[string]any{}
	}
	if r, ok := o["$ref"].(string); ok {
		res := cloneObj(s.resolve(s.ref(r), depth+1))
		for k, v := range o {
			if k != "$ref" {
				res[k] = v
			}
		}
		return res
	}
	combiner := ""
	for _, c := range []string{"allOf", "oneOf", "anyOf"} {
		if _, ok := o[c]; ok {
			combiner = c
			break
		}
	}
	if combiner != "" {
		merged := map[string]any{}
		props := map[string]any{}
		var order []any
		var required []any
		mergeProps := func(r map[string]any) {
			p := obj(r["properties"])
			keys := strs(r["x-order"])
			if len(keys) == 0 {
				keys = s.orderedKeys(p)
			}
			for _, k := range keys {
				if _, seen := props[k]; !seen {
					order = append(order, k)
				}
				props[k] = p[k]
			}
			if req, ok := r["required"].([]any); ok {
				required = append(required, req...)
			}
		}
		parts, _ := o[combiner].([]any)
		for _, part := range parts {
			r := s.resolve(part, depth+1)
			mergeProps(r)
			for k, v := range r {
				if _, has := merged[k]; !has && k != "properties" && k != "x-order" && k != "required" {
					merged[k] = v
				}
			}
		}
		if _, ok := o["properties"]; ok {
			mergeProps(o)
		}
		for k, v := range o {
			if k != combiner && k != "properties" {
				merged[k] = v
			}
		}
		if len(props) > 0 {
			merged["properties"] = props
			merged["x-order"] = order
			merged["required"] = required
			if _, ok := merged["type"]; !ok {
				merged["type"] = "object"
			}
		}
		return merged
	}
	if p, ok := o["properties"].(map[string]any); ok {
		if _, has := o["x-order"]; !has {
			o = cloneObj(o)
			keys := s.orderedKeys(p)
			order := make([]any, len(keys))
			for i, k := range keys {
				order[i] = k
			}
			o["x-order"] = order
		}
	}
	return o
}

func cloneObj(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+2)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// xschema picks the variant of a model-dependent option list ("#/x-schemas/modem_select").
func (s *Spec) xschema(v any, model string) map[string]any {
	t := v
	if r, ok := obj(v)["$ref"].(string); ok {
		t = s.ref(r)
	}
	variants, ok := t.([]any)
	if !ok {
		return obj(t)
	}
	for _, vr := range variants {
		for _, d := range strs(obj(vr)["devices"]) {
			if model != "" && strings.HasPrefix(strings.ToUpper(model), strings.ToUpper(d)) {
				return obj(vr)
			}
		}
	}
	if len(variants) > 0 {
		return obj(variants[0])
	}
	return nil
}

var secretRe = regexp.MustCompile(`(?i)pass(word|wd|phrase)?([_\d]|$)|secret|psk|private_key|token|_key$`)

var acronyms = map[string]bool{
	"api": true, "apn": true, "arp": true, "ddns": true, "dhcp": true, "dmz": true, "dns": true, "gps": true,
	"gre": true, "http": true, "https": true, "ip": true, "ipsec": true, "ipv4": true, "ipv6": true, "io": true,
	"l2tp": true, "lan": true, "mac": true, "mqtt": true, "mtu": true, "nat": true, "ntp": true, "pptp": true,
	"qos": true, "rms": true, "sim": true, "sms": true, "snmp": true, "ssh": true, "ssl": true, "tcp": true,
	"tls": true, "udp": true, "upnp": true, "usb": true, "vlan": true, "vpn": true, "vrrp": true, "wan": true,
	"wps": true, "id": true, "url": true, "lte": true, "sfp": true, "poe": true,
}

// humanize: "port_forwards" -> "Port forwards", "dns" -> "DNS", "dhcp_leases" -> "DHCP leases".
func humanize(key string) string {
	words := strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(key))
	for i, w := range words {
		if acronyms[strings.ToLower(w)] {
			words[i] = strings.ToUpper(w)
		} else if i == 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func supportsModel(devices []string, model string) bool {
	if len(devices) == 0 || model == "" {
		return true
	}
	m := strings.ToUpper(model)
	for _, d := range devices {
		if strings.HasPrefix(m, strings.ToUpper(d)) {
			return true
		}
	}
	return false
}

// Fields of an object schema, in spec order. model filters model-specific fields and option lists.
func (s *Spec) Fields(schemaIn any, model string) []config.Field {
	schema := s.resolve(schemaIn, 0)
	props := obj(schema["properties"])
	order := strs(schema["x-order"])
	if len(order) == 0 {
		order = s.orderedKeys(props)
	}
	required := map[string]bool{}
	for _, r := range strs(schema["required"]) {
		required[r] = true
	}
	var out []config.Field
	for _, key := range order {
		p := s.resolve(props[key], 0)
		xw := obj(p["x-web"])
		if b, _ := p["deprecated"].(bool); b {
			continue
		}
		if b, _ := xw["hidden"].(bool); b {
			continue
		}
		if !supportsModel(strs(xw["devices"]), model) {
			continue
		}
		f := config.Field{
			Key:      key,
			Label:    text(xw["pretty"]),
			Help:     text(p["description"]),
			Type:     text(p["type"]),
			Format:   text(p["format"]),
			Group:    text(xw["group"]),
			Default:  p["default"],
			Required: required[key],
		}
		if f.Label == "" {
			f.Label = humanize(key)
		}
		ro, _ := p["readOnly"].(bool)
		f.ReadOnly = ro || key == "id"

		enumSource := p
		if f.Type == "array" {
			f.Array = true
			enumSource = s.resolve(p["items"], 0)
		}
		values := strs(enumSource["enum"])
		pretty := map[string]string{}
		if dep, ok := xw["enum-depends"]; ok {
			variant := s.xschema(dep, model)
			if vs := strs(variant["values"]); len(vs) > 0 {
				values = vs
			}
			for k, v := range obj(variant["enum-pretty"]) {
				pretty[k] = text(v)
			}
		}
		prettyV := xw["enum-pretty"]
		if _, isRef := obj(prettyV)["$ref"]; isRef {
			x := s.xschema(prettyV, model)
			if ep, ok := x["enum-pretty"]; ok {
				prettyV = ep
			} else {
				prettyV = x
			}
		}
		for k, v := range obj(prettyV) {
			if sv, ok := v.(string); ok {
				pretty[k] = sv
			}
		}
		for _, v := range values {
			label := pretty[v]
			if label == "" {
				label = v
			}
			f.Options = append(f.Options, config.Option{Value: v, Label: label})
		}

		f.Input = text(xw["input-type"])
		if f.Format == "binary" {
			f.Input = "file"
		}
		if f.Input == "" {
			switch {
			case f.Type == "boolean" || f.Format == "is_bool":
				f.Input = "switch"
			case len(f.Options) > 0 && f.Array:
				f.Input = "multiselect"
			case len(f.Options) > 0:
				f.Input = "select"
			default:
				f.Input = "input"
			}
		}
		if f.Input == "multiselect" {
			f.Array = true
		}
		if f.Input == "switch" && f.Type != "boolean" {
			f.BoolAsString = true
		}
		for _, d := range anyList(xw["depends"]) {
			if m := obj(d); m != nil {
				f.Depends = append(f.Depends, m)
			}
		}
		for _, d := range anyList(xw["require-depends"]) {
			if m := obj(d); m != nil {
				f.RequireDepends = append(f.RequireDepends, m)
			}
		}
		f.Secret = f.Type == "string" && f.Input == "input" && secretRe.MatchString(key)
		out = append(out, f)
	}
	return out
}

func anyList(v any) []any {
	l, _ := v.([]any)
	return l
}

func (s *Spec) operation(path, method string) map[string]any {
	return obj(obj(s.paths[path])[strings.ToLower(method)])
}

func (s *Spec) requestSchemaRaw(path, method string) (map[string]any, string) {
	body := s.resolve(s.operation(path, method)["requestBody"], 0)
	content := obj(body["content"])
	if mp, ok := content["multipart/form-data"]; ok {
		return s.resolve(obj(mp)["schema"], 0), "multipart"
	}
	if js, ok := content["application/json"]; ok {
		return s.resolve(obj(js)["schema"], 0), "json"
	}
	return nil, ""
}

// bodySchema is the "data" object of a request body.
func (s *Spec) bodySchema(path, method string) map[string]any {
	schema, kind := s.requestSchemaRaw(path, method)
	if kind == "multipart" {
		return schema
	}
	data := s.resolve(obj(schema["properties"])["data"], 0)
	if text(data["type"]) == "array" {
		data = s.resolve(data["items"], 0)
	}
	return data
}

func (s *Spec) response(path, method string) map[string]any {
	responses := obj(s.operation(path, method)["responses"])
	r := responses["200"]
	if r == nil {
		r = responses["201"]
	}
	return s.resolve(r, 0)
}

func (s *Spec) responseDataSchema(path, method string) map[string]any {
	schema := s.resolve(obj(obj(obj(s.response(path, method)["content"])["application/json"]))["schema"], 0)
	return s.resolve(obj(schema["properties"])["data"], 0)
}

func (s *Spec) responseIsFile(path, method string) bool {
	content := obj(s.response(path, method)["content"])
	if len(content) == 0 {
		return false
	}
	_, js := content["application/json"]
	return !js
}

func (s *Spec) itemSchema(ep *endpoint) map[string]any {
	var candidates []map[string]any
	if ep.kind == config.Collection {
		if ep.itemPath != "" && has(ep.itemMethods, "PUT") {
			candidates = append(candidates, s.bodySchema(ep.itemPath, "PUT"))
		}
		if has(ep.methods, "POST") {
			candidates = append(candidates, s.bodySchema(ep.path, "POST"))
		}
		if has(ep.methods, "PUT") {
			candidates = append(candidates, s.bodySchema(ep.path, "PUT"))
		}
		data := s.responseDataSchema(ep.path, "GET")
		if text(data["type"]) == "array" {
			data = s.resolve(data["items"], 0)
		}
		candidates = append(candidates, data)
	} else {
		if has(ep.methods, "PUT") {
			candidates = append(candidates, s.bodySchema(ep.path, "PUT"))
		}
		candidates = append(candidates, s.responseDataSchema(ep.path, "GET"))
	}
	for _, c := range candidates {
		if len(obj(c["properties"])) > 0 {
			return c
		}
	}
	return nil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

var paramFieldRe = regexp.MustCompile(`\[\*\]\.([A-Za-z0-9_\-]+)`)

func (s *Spec) paramsOf(item map[string]any, names []string) []config.Param {
	defs := map[string]map[string]any{}
	collect := func(list any) {
		for _, p := range anyList(list) {
			o := s.resolve(p, 0)
			if text(o["in"]) == "path" {
				defs[text(o["name"])] = o
			}
		}
	}
	collect(item["parameters"])
	for _, m := range []string{"get", "post", "put", "delete"} {
		collect(obj(item[m])["parameters"])
	}
	out := make([]config.Param, 0, len(names))
	for _, n := range names {
		d := defs[n]
		xw := obj(d["x-web"])
		p := config.Param{Name: n, Label: text(xw["pretty"]), Source: text(xw["parameter_endpoint"]), Field: "id"}
		if p.Label == "" {
			p.Label = text(d["description"])
		}
		if p.Label == "" {
			p.Label = humanize(n)
		}
		if m := paramFieldRe.FindStringSubmatch(text(xw["parameter_filter"])); m != nil {
			p.Field = m[1]
		}
		out = append(out, p)
	}
	return out
}

func (s *Spec) build() {
	type itemInfo struct {
		path    string
		methods []string
	}
	items := map[string]itemInfo{}

	keys := make([]string, 0, len(s.paths))
	for k := range s.paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, path := range keys {
		item := obj(s.paths[path])
		norm := path
		if len(norm) > 1 {
			norm = strings.TrimSuffix(norm, "/")
		}
		ep := &endpoint{path: path}
		for _, m := range []string{"get", "put", "post", "delete"} {
			if op, ok := item[m]; ok {
				ep.methods = append(ep.methods, strings.ToUpper(m))
				if ep.summary == "" {
					ep.summary = text(obj(op)["summary"])
				}
			}
		}
		xw := obj(item["x-web"])
		ep.menu = strs(xw["menu"])
		ep.devices = strs(xw["devices"])
		ep.hidden, _ = xw["hidden"].(bool)
		for _, p := range anyList(obj(item["get"])["parameters"]) {
			if strings.HasSuffix(text(obj(p)["$ref"]), "/all_options") {
				ep.allOptions = true
			}
		}
		for _, m := range paramRe.FindAllStringSubmatch(norm, -1) {
			ep.pathParams = append(ep.pathParams, m[1])
		}

		// ".../config/{x}" next to ".../config" is the item endpoint of a collection.
		if n := len(ep.pathParams); n > 0 && strings.HasSuffix(norm, "/{"+ep.pathParams[n-1]+"}") {
			parent := norm[:strings.LastIndex(norm, "/")]
			if strings.HasSuffix(parent, "/config") {
				items[parent] = itemInfo{path, ep.methods}
				continue
			}
		}

		ep.params = s.paramsOf(item, ep.pathParams)
		// Some lists do not say whose entries they belong to: "/wireguard/{id}/peers/config" are the
		// peers of the entries of "/wireguard/config".
		if len(ep.params) == 1 && ep.params[0].Source == "" {
			src := norm[:strings.Index(norm, "/{")] + "/config"
			if _, ok := s.paths[src]; ok {
				ep.params[0].Source = src
				ep.params[0].Label = humanize(src[strings.LastIndex(strings.TrimSuffix(src, "/config"), "/")+1 : len(src)-len("/config")])
			}
		}
		resolvable := true
		for _, p := range ep.params {
			resolvable = resolvable && p.Source != ""
		}
		get := has(ep.methods, "GET")
		switch {
		case len(ep.pathParams) > 0 && !resolvable:
		case strings.Contains(norm, "/actions/") && has(ep.methods, "POST"):
			ep.kind = config.Action
		case get && (strings.HasSuffix(norm, "/config") || strings.Contains(norm, "/config/") || strings.HasSuffix(norm, "/global")):
			if text(s.responseDataSchema(path, "GET")["type"]) == "array" {
				ep.kind = config.Collection
			} else {
				ep.kind = config.Single
			}
		case get && !strings.HasSuffix(norm, "/options"):
			ep.kind = config.Status
		}
		// A per-entry status ("/x/status/{name}") duplicates the list status next to it.
		if ep.kind == config.Status && len(ep.params) > 0 && strings.HasSuffix(norm, "}") {
			ep.kind = ""
		}
		if has(ep.methods, "POST") {
			_, ep.bodyType = s.requestSchemaRaw(path, "POST")
		} else if has(ep.methods, "PUT") {
			_, ep.bodyType = s.requestSchemaRaw(path, "PUT")
		}
		s.byPath[norm] = len(s.endpoints)
		s.endpoints = append(s.endpoints, ep)
	}

	for parent, it := range items {
		idx, ok := s.byPath[parent]
		if !ok {
			continue
		}
		ep := s.endpoints[idx]
		ep.itemPath, ep.itemMethods = it.path, it.methods
		if ep.kind == "" && len(ep.params) > 0 {
			ok := true
			for _, p := range ep.params {
				ok = ok && p.Source != ""
			}
			if ok {
				ep.kind = config.Collection
			}
		}
		if ep.kind == config.Single {
			ep.kind = config.Collection
		}
	}

	s.menu = &menuNode{title: "Router"}
	for i, ep := range s.endpoints {
		menu := ep.menu
		if len(menu) == 0 {
			first := strings.SplitN(strings.TrimPrefix(ep.path, "/"), "/", 2)[0]
			menu = []string{"Other", humanize(first)}
		}
		node := s.menu
		var sofar []string
		for _, title := range menu {
			sofar = append(sofar, title)
			var child *menuNode
			for _, c := range node.children {
				if c.title == title {
					child = c
					break
				}
			}
			if child == nil {
				child = &menuNode{title: title, path: append([]string(nil), sofar...)}
				node.children = append(node.children, child)
			}
			node = child
		}
		node.endpoints = append(node.endpoints, i)
	}
}

func (s *Spec) usable(ep *endpoint, model string) bool {
	return ep.kind != "" && !ep.hidden && supportsModel(ep.devices, model)
}

func (s *Spec) nodeUsable(n *menuNode, model string) bool {
	for _, i := range n.endpoints {
		if s.usable(s.endpoints[i], model) {
			return true
		}
	}
	for _, c := range n.children {
		if s.nodeUsable(c, model) {
			return true
		}
	}
	return false
}

// Tree is the settings menu for a model, with a search index of field names.
func (s *Spec) Tree(model string) *config.Tree {
	t := &config.Tree{Source: "RutOS API " + s.APIVersion}
	if s.Firmware != "" {
		t.Source += " (firmware " + s.Firmware + ")"
	}
	var conv func(n *menuNode) *config.Node
	conv = func(n *menuNode) *config.Node {
		out := &config.Node{Title: n.title, Path: n.path}
		for _, i := range n.endpoints {
			if s.usable(s.endpoints[i], model) {
				out.Page = true
				break
			}
		}
		for _, c := range n.children {
			if s.nodeUsable(c, model) {
				out.Children = append(out.Children, conv(c))
			}
		}
		// Below the top level, pages in alphabetical order (as TeltoBox showed them).
		sort.SliceStable(out.Children, func(a, b int) bool {
			return strings.ToLower(out.Children[a].Title) < strings.ToLower(out.Children[b].Title)
		})
		if out.Page {
			words := []string{}
			seen := map[string]bool{}
			for _, i := range n.endpoints {
				ep := s.endpoints[i]
				if !s.usable(ep, model) || ep.kind == config.Action {
					continue
				}
				for _, f := range s.Fields(s.itemSchema(ep), model) {
					if !seen[f.Label] {
						seen[f.Label] = true
						words = append(words, f.Label)
					}
				}
			}
			t.Search = append(t.Search, config.SearchEntry{Path: n.path, Fields: words})
		}
		return out
	}
	t.Root = *conv(s.menu)
	// Top level in the WebUI's order; anything else after it, "Other" last.
	rank := map[string]int{"Status": 0, "Network": 1, "Services": 2, "System": 3, "Other": 9}
	sort.SliceStable(t.Root.Children, func(a, b int) bool {
		ra, oka := rank[t.Root.Children[a].Title]
		rb, okb := rank[t.Root.Children[b].Title]
		if !oka {
			ra = 5
		}
		if !okb {
			rb = 5
		}
		return ra < rb
	})
	return t
}

func (s *Spec) find(menu []string) *menuNode {
	n := s.menu
	for _, title := range menu {
		var next *menuNode
		for _, c := range n.children {
			if c.title == title {
				next = c
				break
			}
		}
		if next == nil {
			return nil
		}
		n = next
	}
	return n
}

// Page lists the sections of one menu page: plain ones first, nested ones (with params) after.
func (s *Spec) Page(menu []string, model string) (*config.Page, bool) {
	n := s.find(menu)
	if n == nil {
		return nil, false
	}
	p := &config.Page{Path: n.path, Title: n.title}
	var nested []config.Section
	for _, i := range n.endpoints {
		ep := s.endpoints[i]
		if !s.usable(ep, model) {
			continue
		}
		sec := config.Section{
			Path: ep.path, Title: sectionTitle(ep), Kind: ep.kind, Methods: ep.methods,
			ItemPath: ep.itemPath, ItemMethods: ep.itemMethods, Params: ep.params,
			AllOptions: ep.allOptions, BodyType: ep.bodyType,
		}
		switch ep.kind {
		case config.Action:
			sec.Fields = s.Fields(s.bodySchema(ep.path, "POST"), model)
			sec.Download = s.responseIsFile(ep.path, "POST")
		case config.Status:
			sec.Fields = s.Fields(statusItem(s, ep), model)
		default:
			sec.Fields = s.Fields(s.itemSchema(ep), model)
		}
		if sec.Fields == nil {
			sec.Fields = []config.Field{}
		}
		s.markUploads(&sec)
		if len(ep.params) > 0 {
			nested = append(nested, sec)
		} else {
			p.Sections = append(p.Sections, sec)
		}
	}
	order := map[config.Kind]int{config.Single: 0, config.Collection: 1, config.Status: 2, config.Action: 3}
	sort.SliceStable(p.Sections, func(a, b int) bool { return order[p.Sections[a].Kind] < order[p.Sections[b].Kind] })
	p.Sections = append(p.Sections, nested...)
	return p, true
}

// markUploads finds out which file fields can be sent. Files of an entry (certificates, keys) go to the
// entry itself: POST .../config/{id} with option = the field and the file. Actions and lists whose
// entries are files take them in their own multipart body.
func (s *Spec) markUploads(sec *config.Section) {
	target, options := "", map[string]bool{}
	switch sec.Kind {
	case config.Collection:
		if sec.ItemPath != "" {
			target, options = "item", s.uploadOptions(sec.ItemPath)
		}
	case config.Single:
		target, options = "self", s.uploadOptions(sec.Path)
	}
	for i := range sec.Fields {
		f := &sec.Fields[i]
		if options[f.Key] {
			f.Input, f.Upload = "file", true
			sec.FileUpload = target
		} else if f.Input == "file" && sec.BodyType == "multipart" && sec.Kind != config.Single {
			f.Upload = true
		}
	}
}

// uploadOptions: the fields a "POST option + file" endpoint takes files for.
func (s *Spec) uploadOptions(path string) map[string]bool {
	out := map[string]bool{}
	schema, kind := s.requestSchemaRaw(path, "POST")
	props := obj(schema["properties"])
	if kind != "multipart" || props["file"] == nil {
		return out
	}
	for _, o := range strs(s.resolve(props["option"], 0)["enum"]) {
		out[o] = true
	}
	return out
}

func statusItem(s *Spec, ep *endpoint) map[string]any {
	data := s.responseDataSchema(ep.path, "GET")
	if text(data["type"]) == "array" {
		return s.resolve(data["items"], 0)
	}
	return data
}

// sectionTitle names a section by its path without the service prefix and the kind suffixes:
// "/firewall/port_forwards/config" -> "Port forwards", "/network_usage/metrics/day/status" -> "Metrics day",
// "/system/actions/reboot" -> "Reboot", "/dns/config" -> "DNS".
func sectionTitle(ep *endpoint) string {
	skip := map[string]bool{"config": true, "global": true, "status": true, "actions": true}
	var words []string
	for _, p := range strings.Split(strings.Trim(ep.path, "/"), "/") {
		if !skip[p] && !strings.HasPrefix(p, "{") && p != "" {
			words = append(words, p)
		}
	}
	if len(words) > 1 {
		words = words[1:] // the service the page is about already names the page
	}
	if len(words) == 0 {
		if ep.summary != "" {
			return ep.summary
		}
		return ep.path
	}
	return humanize(strings.Join(words, " "))
}
