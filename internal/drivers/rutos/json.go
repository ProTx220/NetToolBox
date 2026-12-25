package rutos

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Small helpers for RutOS answers, whose field names differ a little between firmware versions
// (the same approach as TeltoBox's JsonUtil: try several paths, take the first that has a value).

func at(v any, path string) any {
	cur := v
	for _, part := range strings.Split(path, ".") {
		switch c := cur.(type) {
		case map[string]any:
			cur = c[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(c) {
				return nil
			}
			cur = c[i]
		default:
			return nil
		}
	}
	return cur
}

func firstOf(v any, paths ...string) any {
	for _, p := range paths {
		if r := at(v, p); r != nil {
			if s, ok := r.(string); ok && strings.TrimSpace(s) == "" {
				continue
			}
			return r
		}
	}
	return nil
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case bool:
		if x {
			return "yes"
		}
		return "no"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

var numRe = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

// num reads a number, also from strings like "-89 dBm".
func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		if m := numRe.FindString(x); m != "" {
			f, err := strconv.ParseFloat(m, 64)
			return f, err == nil
		}
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func numPtr(v any) *float64 {
	if f, ok := num(v); ok {
		return &f
	}
	return nil
}

// meaningful drops placeholder values routers report when they have nothing.
func meaningful(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "n/a", "na", "-", "--", "none", "null", "unknown", "no service":
		return ""
	}
	return strings.TrimSpace(s)
}

func strList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if s := text(v); s != "" {
			return []string{s}
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s := text(e); s != "" {
			out = append(out, s)
		}
	}
	return out
}
