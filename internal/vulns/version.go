package vulns

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// version is one a device or a record tells: numbers, and what kind of a test version it is.
type version struct {
	n    []int
	pre  int // hotfix above release, above rc, beta and alpha
	preN int
}

const (
	release = 4
	hotfix  = 5
)

var (
	versionRe = regexp.MustCompile(`(?i)^v?\.?(\d+(?:\.\d+)*)(?:[-._]?(alpha|beta|rc|hotfix)[-._]?(\d*))?$`)
	preRank   = map[string]int{"alpha": 1, "beta": 2, "rc": 3, "": release, "hotfix": hotfix}
)

// parse reads a version: "7.16.1", "7.4beta4", "2.0.9-hotfix.4", "RUTX_R_00.07.06.1", "RUTOS 7.07.1", "v8.7.11". What is
// not one (a date, "All versions") is refused: a bound nobody can compare with says nothing.
func parse(s string) (version, bool) {
	s = strings.TrimSpace(s)
	s = s[strings.LastIndexAny(s, "_ ")+1:]
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}
	v := version{pre: preRank[strings.ToLower(m[2])]}
	for _, d := range strings.Split(m[1], ".") {
		x, err := strconv.Atoi(d)
		if err != nil {
			return version{}, false
		}
		v.n = append(v.n, x)
	}
	if len(v.n) > 2 && v.n[0] == 0 { // Teltonika: 00.07.06.1 is 7.6.1 elsewhere
		v.n = v.n[1:]
	}
	v.preN, _ = strconv.Atoi(m[3])
	return v, true
}

func (v version) compare(o version) int {
	for i := range max(len(v.n), len(o.n)) {
		if d := at(v.n, i) - at(o.n, i); d != 0 {
			return d
		}
	}
	if v.pre != o.pre {
		return v.pre - o.pre
	}
	return v.preN - o.preN
}

func at(n []int, i int) int {
	if i < len(n) {
		return n[i]
	}
	return 0
}

// cut leaves as many numbers as o has: "6.5.32.13541" is a build of 6.5.32.
func (v version) cut(o version) version {
	if len(v.n) > len(o.n) {
		v.n = v.n[:len(o.n)]
	}
	return v
}

// branch: both are 7.23.something.
func (v version) branch(o version) bool {
	return len(v.n) > 1 && len(o.n) > 1 && slices.Equal(v.n[:2], o.n[:2])
}
