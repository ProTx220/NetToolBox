package configs

import (
	"regexp"
	"strings"
)

// Line of a difference: Op is " " (in both), "-" (only in the older one) or "+" (only in the newer one).
// A and B are its line numbers among the commands of each; 0 where it is not.
type Line struct {
	Op   string `json:"op"`
	Text string `json:"text"`
	A    int    `json:"a,omitempty"`
	B    int    `json:"b,omitempty"`
}

// Hunk: changes close to each other with a few lines around them. Section is the menu they are in
// ("/ip firewall filter"), which the lines themselves do not repeat.
type Hunk struct {
	Section string `json:"section,omitempty"`
	Lines   []Line `json:"lines"`
}

type Result struct {
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Hunks   []Hunk `json:"hunks"`
	// TooLarge: the two are too different to show line by line.
	TooLarge bool `json:"tooLarge,omitempty"`
}

const (
	around   = 3    // unchanged lines shown before and after a change
	maxEdits = 2000 // more changes than this are not worked out line by line
)

// The line an export starts with, which differs every time: "# 2026-12-08 09:00:00 by RouterOS 7.16.1"
// or "# dec/08/2026 09:00:00 by RouterOS 6.49.15".
var stamp = regexp.MustCompile(`^#\s+\S+\s+\d{1,2}:\d{2}:\d{2}\s+by\s+RouterOS\b`)

// Commands splits an export into what is compared: one line per command, the long ones RouterOS breaks
// with a "\" joined again; empty lines and the time stamp left out.
func Commands(text string) []string {
	var out []string
	var cur strings.Builder
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if cur.Len() > 0 {
			l = strings.TrimLeft(l, " \t")
		}
		if body, ok := strings.CutSuffix(l, `\`); ok {
			cur.WriteString(body)
			continue
		}
		cur.WriteString(l)
		line := strings.TrimRight(cur.String(), " \t")
		cur.Reset()
		if line == "" || stamp.MatchString(line) {
			continue
		}
		out = append(out, line)
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimRight(cur.String(), " \t"))
	}
	return out
}

// Diff tells what changed from the older text a to the newer b.
func Diff(a, b string) Result {
	la, lb := Commands(a), Commands(b)
	ops, ok := edits(la, lb)
	if !ok {
		return Result{TooLarge: true, Added: len(lb), Removed: len(la)}
	}
	var lines []Line
	r := Result{Hunks: []Hunk{}}
	i, j := 0, 0
	for _, op := range ops {
		switch op {
		case ' ':
			lines = append(lines, Line{Op: " ", Text: la[i], A: i + 1, B: j + 1})
			i, j = i+1, j+1
		case '-':
			lines = append(lines, Line{Op: "-", Text: la[i], A: i + 1})
			i++
			r.Removed++
		case '+':
			lines = append(lines, Line{Op: "+", Text: lb[j], B: j + 1})
			j++
			r.Added++
		}
	}
	r.Hunks = hunks(lines, la, lb)
	return r
}

// hunks groups the changes with the lines around them; changes whose surroundings meet share one.
func hunks(lines []Line, la, lb []string) []Hunk {
	var spans [][2]int
	for k, l := range lines {
		if l.Op == " " {
			continue
		}
		from, to := max(0, k-around), min(len(lines), k+around+1)
		if n := len(spans); n > 0 && from <= spans[n-1][1] {
			spans[n-1][1] = max(spans[n-1][1], to)
		} else {
			spans = append(spans, [2]int{from, to})
		}
	}
	out := make([]Hunk, 0, len(spans))
	for _, sp := range spans {
		h := Hunk{Lines: append([]Line(nil), lines[sp[0]:sp[1]]...)}
		h.Section = section(h.Lines[0], la, lb)
		out = append(out, h)
	}
	return out
}

// section: the menu a line is in, from the newer text when the line is there.
func section(l Line, la, lb []string) string {
	look := func(list []string, at int) string {
		for i := at - 1; i >= 0; i-- {
			if strings.HasPrefix(list[i], "/") {
				return list[i]
			}
		}
		return ""
	}
	if l.B > 0 {
		return look(lb, l.B)
	}
	return look(la, l.A)
}

// edits is the shortest edit script from a to b (Myers), as ' ', '-' and '+'; false when it takes more
// than maxEdits changes.
func edits(a, b []string) ([]byte, bool) {
	// What both start and end with needs no search.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	mid, ok := myers(a[pre:len(a)-suf], b[pre:len(b)-suf])
	if !ok {
		return nil, false
	}
	out := make([]byte, 0, pre+len(mid)+suf)
	for range pre {
		out = append(out, ' ')
	}
	out = append(out, mid...)
	for range suf {
		out = append(out, ' ')
	}
	return out, true
}

func myers(a, b []string) ([]byte, bool) {
	n, m := len(a), len(b)
	// Lines as numbers: comparing them is then cheap.
	ids := map[string]int32{}
	num := func(list []string) []int32 {
		out := make([]int32, len(list))
		for i, s := range list {
			id, ok := ids[s]
			if !ok {
				id = int32(len(ids))
				ids[s] = id
			}
			out[i] = id
		}
		return out
	}
	x1, y1 := num(a), num(b)

	limit := min(n+m, maxEdits)
	off := limit + 1
	v := make([]int32, 2*limit+3)
	var trace [][]int32 // v for k in -d..d after round d
	for d := 0; d <= limit; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = int(v[off+k+1])
			} else {
				x = int(v[off+k-1]) + 1
			}
			y := x - k
			for x < n && y < m && x1[x] == y1[y] {
				x, y = x+1, y+1
			}
			v[off+k] = int32(x)
			if x >= n && y >= m {
				trace = append(trace, append([]int32(nil), v[off-d:off+d+1]...))
				return backtrack(trace, n, m), true
			}
		}
		trace = append(trace, append([]int32(nil), v[off-d:off+d+1]...))
	}
	return nil, false
}

func backtrack(trace [][]int32, n, m int) []byte {
	var rev []byte
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		prev := trace[d-1] // k from -(d-1)
		at := func(k int) int { return int(prev[k+d-1]) }
		k := x - y
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py {
			rev = append(rev, ' ')
			x, y = x-1, y-1
		}
		if x == px {
			rev = append(rev, '+')
			y--
		} else {
			rev = append(rev, '-')
			x--
		}
	}
	for x > 0 && y > 0 {
		rev = append(rev, ' ')
		x, y = x-1, y-1
	}
	out := make([]byte, len(rev))
	for i, c := range rev {
		out[len(rev)-1-i] = c
	}
	return out
}
