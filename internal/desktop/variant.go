package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// The values of D-Bus, in the way GLib writes them as text.

// quoted is a string in it.
func quoted(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch {
		case r == '\'' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == 0: // cannot be in one
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r) // what is no UTF-8 has become U+FFFD
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// number is the first one of "(uint32 7, 'default')"; 0: there is none.
func number(s string) uint64 {
	_, after, ok := strings.Cut(s, "uint32 ")
	if !ok {
		return 0
	}
	if i := strings.IndexFunc(after, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		after = after[:i]
	}
	n, _ := strconv.ParseUint(after, 10, 32)
	return n
}
