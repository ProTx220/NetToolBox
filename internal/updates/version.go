package updates

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	preRe    = regexp.MustCompile(`(?i)(alpha|beta|rc)\d*`)
	digitsRe = regexp.MustCompile(`\d+`)
)

// Older: version a comes before b, going by their numbers. Test versions of one release count as equal.
func Older(a, b string) bool {
	num := func(v string) (out []int) {
		// "RUTX_R_00.07.08.2": the numbers begin after the last underscore.
		v = v[strings.LastIndex(v, "_")+1:]
		for _, d := range digitsRe.FindAllString(preRe.ReplaceAllString(v, ""), -1) {
			n, _ := strconv.Atoi(d)
			out = append(out, n)
		}
		return out
	}
	x, y := num(a), num(b)
	for i := range max(len(x), len(y)) {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			return p < q
		}
	}
	return false
}
