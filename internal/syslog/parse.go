package syslog

import (
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// A message as it came. Devices write syslog as they like: with and without a priority, a time and a
// name, so everything that is not found is left empty, and nothing is refused.
type message struct {
	from  netip.Addr
	level int    // of syslog, 0 (the worst) to 7; info when it does not say
	host  string // the name it gives itself
	mac   string // UniFi puts it into the name
	app   string // the program, or the topics of RouterOS
	text  string

	header bool   // there was a time, so a name follows
	rest   string // what follows the time, for a name with spaces in it
	topics bool
}

const (
	maxText  = 4000 // characters kept of one message
	info     = 6
	maxLevel = 7
)

var (
	priority = regexp.MustCompile(`^<(\d{1,3})>`)
	// Nov 18 10:43:49, some with the year or parts of a second; or an ISO time.
	stamp = regexp.MustCompile(`^(?:[A-Z][a-z]{2} [ \d]\d (?:\d{4} )?\d\d:\d\d:\d\d(?:\.\d+)?|\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?):? +`)
	// U6-Pro,aabbccddeeff,U6-Pro-6.7.31+15618: hostapd ... and ("U7P,0418d6809ce2,v3.7.11.5131") hostapd ...
	unifi = regexp.MustCompile(`^(?:([^\s,()":]+) )?\(?"?(?:([^\s,()":]+),)?([0-9a-fA-F]{12}),[^\s,()":]+"?\)?:? *`)
	tag   = regexp.MustCompile(`^([\w./-]{1,64})(?:\[[\w.-]*\])?: +`)
	topic = regexp.MustCompile(`^([a-z][a-z0-9-]*(?:,[a-z][a-z0-9-]*)+):? +`)
	extra = regexp.MustCompile(`(?:^| )([A-Za-z][\w.]*)=`)
)

var severity = map[string]int{"critical": 2, "error": 3, "warning": 4, "info": 6, "debug": 7, "raw": 7, "packet": 7}

func parse(b string, from netip.Addr) message {
	m := message{from: from.Unmap(), level: info}
	s := clean(b)
	if p := priority.FindStringSubmatch(s); p != nil {
		if n, _ := strconv.Atoi(p[1]); n < 192 {
			m.level = n % 8
			s = s[len(p[0]):]
		}
	}
	if v, ok := strings.CutPrefix(s, "1 "); ok && m.modern(v) {
		return m
	}
	if t := stamp.FindString(s); t != "" {
		m.header = true
		s = strings.TrimLeft(s[len(t):], " ")
	}
	m.rest = s
	if u := unifi.FindStringSubmatch(s); u != nil {
		m.mac = strings.ToLower(u[3])
		if m.host = u[1]; m.host == "" && m.header {
			m.host = u[2]
		}
		s = s[len(u[0]):]
	} else if m.header {
		if w, after, ok := strings.Cut(s, " "); ok && !strings.HasSuffix(w, ":") && !strings.ContainsAny(w, "[,") {
			m.host, s = w, strings.TrimLeft(after, " ")
		}
	}
	m.body(s)
	return m
}

// named takes a name with spaces out of the front of the text, now that it is known whose message it is.
func (m *message) named(host string) {
	if !m.header || !strings.Contains(host, " ") {
		return
	}
	if after, ok := strings.CutPrefix(m.rest, host+" "); ok {
		m.host, m.app, m.text = host, "", ""
		m.body(strings.TrimLeft(after, " "))
	}
}

// body: what is left after the time and the name.
func (m *message) body(s string) {
	if i := strings.Index(s, "CEF:0|"); i >= 0 && i < 8 && m.cef(s[i:]) {
		return
	}
	if t := topic.FindStringSubmatch(s); t != nil && m.split(t[1]) {
		s = s[len(t[0]):]
	} else if t := tag.FindStringSubmatch(s); t != nil {
		m.app = path.Base(t[1])
		s = s[len(t[0]):]
	}
	m.text = short(s)
}

// split reads "system,error,critical": the topics of RouterOS. It says false if they are not.
func (m *message) split(list string) bool {
	level, names := -1, []string{}
	for t := range strings.SplitSeq(list, ",") {
		if n, ok := severity[t]; ok {
			if level < 0 || n < level {
				level = n
			}
		} else {
			names = append(names, t)
		}
	}
	if level < 0 {
		return false
	}
	m.level, m.app, m.topics = level, strings.Join(names, ","), true
	return true
}

// modern: <30>1 2026-12-23T10:43:49Z host app 123 - [data] text (RFC 5424).
func (m *message) modern(s string) bool {
	f := strings.SplitN(s, " ", 6)
	if len(f) < 6 || f[0] != "-" && (len(f[0]) < 19 || f[0][4] != '-') {
		return false
	}
	nil0 := func(s string) string {
		if s == "-" {
			return ""
		}
		return s
	}
	m.host, m.app = nil0(f[1]), nil0(f[2])
	text := f[5]
	if after, ok := strings.CutPrefix(text, "-"); ok {
		text = after
	} else {
		for strings.HasPrefix(text, "[") {
			end, quoted := -1, false
			for i := 1; i < len(text) && end < 0; i++ {
				switch text[i] {
				case '\\':
					i++
				case '"':
					quoted = !quoted
				case ']':
					if !quoted {
						end = i
					}
				}
			}
			if end < 0 {
				break
			}
			text = text[end+1:]
		}
	}
	m.text = short(strings.TrimPrefix(strings.TrimSpace(text), "\ufeff"))
	return true
}

// cef: CEF:0|vendor|product|version|id|name|severity|key=value ... of RouterOS 7.18 and UniFi.
func (m *message) cef(s string) bool {
	f := make([]string, 0, 8)
	from := 0
	for i := 0; i < len(s) && len(f) < 7; i++ {
		switch s[i] {
		case '\\':
			i++
		case '|':
			f = append(f, unescape(s[from:i]))
			from = i + 1
		}
	}
	if len(f) < 7 {
		return false
	}
	m.app, m.text = f[2], f[5]
	if f[1] == "MikroTik" && m.split(f[5]) {
		m.text = ""
	} else if n, err := strconv.Atoi(f[6]); err == nil {
		switch {
		case n >= 7:
			m.level = 3
		case n >= 4:
			m.level = 4
		default:
			m.level = info
		}
	} else if l, ok := map[string]int{"medium": 4, "high": 3, "very-high": 2}[strings.ToLower(f[6])]; ok {
		m.level = l
	}
	// A value goes on until the next key.
	ext := s[from:]
	at := extra.FindAllStringSubmatchIndex(ext, -1)
	for i, k := range at {
		if ext[k[2]:k[3]] != "msg" {
			continue
		}
		end := len(ext)
		if i+1 < len(at) && m.app != "" && f[1] != "MikroTik" { // of RouterOS it is the last one, and has = in it
			end = at[i+1][0]
		}
		if msg := strings.TrimSpace(unescape(ext[k[1]:end])); msg != "" {
			if m.text != "" && !strings.Contains(msg, m.text) {
				msg = m.text + ": " + msg
			}
			m.text = msg
		}
		break
	}
	m.text = short(m.text)
	return true
}

func unescape(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\|`, `|`, `\=`, `=`, `\n`, " ", `\r`, " ").Replace(s)
}

// clean leaves one line of text without control characters.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069':
			return -1 // also those that turn the direction of writing
		}
		return r
	}, s))
}

func short(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxText {
		return s
	}
	n := maxText
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}
