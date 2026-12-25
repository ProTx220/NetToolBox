package vulns

import (
	"slices"
	"strings"
)

// record is what we keep of a CVE.
type record struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	Published string   `json:"published,omitempty"` // a day
	Score     float64  `json:"score,omitempty"`     // CVSS; 0: not rated
	Exploited string   `json:"exploited,omitempty"` // since when CISA lists it as used in attacks
	Claimed   bool     `json:"claimed,omitempty"`   // the versions are the vendor's words, NVD has not gone through it
	Links     []string `json:"links,omitempty"`
	In        []span   `json:"in,omitempty"`
}

// span is a stretch of versions of a product that has the weakness.
type span struct {
	Product string   `json:"p"`            // as plain makes it
	Exact   string   `json:"v,omitempty"`  // this one only
	Bare    bool     `json:"r,omitempty"`  // and none of its test versions and hotfixes
	From    string   `json:"f,omitempty"`  // and later
	After   string   `json:"a,omitempty"`  // later than
	Upto    string   `json:"u,omitempty"`  // and earlier
	Before  string   `json:"b,omitempty"`  // earlier than: this one is fixed
	Edition string   `json:"e,omitempty"`  // "ltr": of the long-term branch; "-": not of it
	Fixed   []string `json:"ok,omitempty"` // versions said to be free of it
}

func (s span) open() bool {
	return s.Exact == "" && s.From == "" && s.After == "" && s.Upto == "" && s.Before == ""
}

// target is the software of a device, as records may call it.
type target struct {
	Vendor   string
	Software string // for people: "RouterOS"
	Names    []string
	Version  string
	LongTerm bool
	Builds   bool // the last number is that of a build, which records leave out
	Below    int  // versions from this one on are of another line, which records call the same
}

func (t target) key() string {
	k := t.Vendor + "|" + t.Version + "|" + strings.Join(t.Names, ",")
	if t.LongTerm {
		k += "|ltr"
	}
	return k
}

type verdict int

const (
	no    verdict = iota
	vague         // about this software, but it does not say which versions
	yes
)

// Hit is a weakness a device has, by its version.
type Hit struct {
	ID    string `json:"id"`
	Fixed string `json:"fixed,omitempty"` // the first version without it
	After string `json:"after,omitempty"` // only known: some version later than this one
}

func (r *record) judge(t target) (Hit, verdict) {
	h, v := Hit{ID: r.ID}, no
	have, ok := parse(t.Version)
	if !ok {
		return h, no
	}
	var mine []span
	split := false // the record speaks of the long-term branch on its own
	for _, s := range r.In {
		if slices.Contains(t.Names, s.Product) {
			mine = append(mine, s)
			split = split || s.Edition == "ltr"
		}
	}
	best := func(to *string, x string) { // the lowest one
		n, ok := parse(x)
		if !ok {
			return
		}
		if old, ok := parse(*to); !ok || n.compare(old) < 0 {
			*to = x
		}
	}
	last := ""
	for _, s := range mine {
		if s.Edition == "-" && t.LongTerm && split {
			continue
		}
		if t.Below > 0 && s.From+s.After != "" {
			if end, ok := parse(s.Upto + s.Before); ok && end.n[0] >= t.Below {
				continue
			}
		}
		if s.open() {
			v = max(v, vague)
			continue
		}
		if n, ok := parse(s.Exact); ok && r.Claimed && len(n.n) == 1 { // "7 is affected, 7.20.1 is not"
			if n.n[0] != at(have.n, 0) || slices.ContainsFunc(s.Fixed, func(x string) bool {
				f, ok := parse(x)
				return ok && f.n[0] == n.n[0] && have.compare(f) >= 0
			}) {
				continue
			}
		} else if !s.has(have, t.Builds) {
			continue
		}
		v = yes
		if s.Exact != "" {
			last = s.Exact
		}
		best(&h.Fixed, s.Before) // above ours, or we would not be here
		best(&h.After, s.Upto)
		for _, x := range s.Fixed {
			if n, ok := parse(x); ok && n.compare(have) > 0 {
				best(&h.Fixed, x)
			}
		}
	}
	if v != yes {
		return h, v
	}
	// "Before 7.24.6 and, of 7.25, before 7.25.2", told as two stretches from the same version: ours may
	// be past the end of its own branch.
	if r.Claimed {
		for _, s := range mine {
			for _, x := range append([]string{s.Before}, s.Fixed...) {
				if end, ok := parse(x); ok && end.branch(have) && have.compare(end) >= 0 {
					return Hit{ID: r.ID}, no
				}
			}
		}
	}
	// "Before 2.0.9; also 2.0.9 and its hotfixes 2 to 6": the end of the first is no fix.
	if end, ok := parse(h.Fixed); ok && !r.Claimed {
		for _, s := range mine {
			if s.Exact != "" && s.has(end, t.Builds) {
				h.Fixed, last = "", s.Exact
			}
		}
	}
	if h.Fixed != "" {
		h.After = ""
	} else if len(mine) > 1 && last != "" && !r.Claimed { // one tested version alone says nothing of the later ones
		h.After = highest(mine)
	}
	return h, yes
}

// highest version that is named one by one.
func highest(list []span) string {
	top, out := version{}, ""
	for _, s := range list {
		if v, ok := parse(s.Exact); ok && (out == "" || v.compare(top) > 0) {
			top, out = v, s.Exact
		}
	}
	return out
}

func (s span) has(v version, builds bool) bool {
	same := func(o version) version {
		if builds {
			return v.cut(o)
		}
		return v
	}
	ok := true
	test := func(bound string, good func(o version) bool) {
		if bound == "" {
			return
		}
		o, read := parse(bound)
		ok = ok && read && good(o)
	}
	test(s.Exact, func(o version) bool {
		x := same(o)
		if o.pre == release && !s.Bare {
			x.pre, x.preN = release, 0
		}
		return x.compare(o) == 0
	})
	test(s.From, func(o version) bool { return v.compare(o) >= 0 })
	test(s.After, func(o version) bool { return same(o).compare(o) > 0 })
	test(s.Upto, func(o version) bool { return same(o).compare(o) <= 0 })
	test(s.Before, func(o version) bool { return v.compare(o) < 0 })
	return ok
}
