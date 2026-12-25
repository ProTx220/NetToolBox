package vulns

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NVD, the vulnerability database of NIST. It learns from us only the names of vendors: which devices
// there are, and what they run, is compared here.
//
// Records come in two kinds. Those NVD has gone through name products and versions its own way (CPE).
// The rest, by now most of the new ones, have only what the vendor said ("affected"); they are found by
// a word in the text.

const (
	nvdURL   = "https://services.nvd.nist.gov/rest/json/cves/2.0"
	pause    = 6 * time.Second // between requests, as NVD asks for
	pageSize = 2000
	maxPage  = 64 << 20
)

type nvd struct {
	url   string
	http  *http.Client
	pause time.Duration
	last  time.Time
}

func newNVD() *nvd {
	n := &nvd{url: nvdURL, pause: pause, http: &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}}
	if u := os.Getenv("NTB_NVD_URL"); u != "" { // a mirror, where the internet is out of reach
		n.url = u
	}
	return n
}

type metric struct {
	Type string `json:"type"`
	CVSS struct {
		Score float64 `json:"baseScore"`
	} `json:"cvssData"`
}

type cve struct {
	ID           string `json:"id"`
	Published    string `json:"published"`
	Status       string `json:"vulnStatus"`
	Exploited    string `json:"cisaExploitAdd"`
	Descriptions []struct{ Lang, Value string }
	Metrics      map[string]json.RawMessage
	Affected     []struct {
		Data []struct {
			Vendor   string `json:"vendor"`
			Product  string `json:"product"`
			Default  string `json:"defaultStatus"`
			Versions []struct {
				Version string `json:"version"`
				Before  string `json:"lessThan"`
				Upto    string `json:"lessThanOrEqual"`
				Status  string `json:"status"`
			} `json:"versions"`
		} `json:"affectedData"`
	}
	Configurations []struct {
		Nodes []struct {
			Negate bool
			Match  []struct {
				Vulnerable bool   `json:"vulnerable"`
				Criteria   string `json:"criteria"`
				From       string `json:"versionStartIncluding"`
				After      string `json:"versionStartExcluding"`
				Upto       string `json:"versionEndIncluding"`
				Before     string `json:"versionEndExcluding"`
			} `json:"cpeMatch"`
		}
	}
	References []struct {
		URL  string
		Tags []string
	}
}

type page struct {
	Total int `json:"totalResults"`
	List  []struct {
		CVE cve `json:"cve"`
	} `json:"vulnerabilities"`
}

func (n *nvd) get(ctx context.Context, q url.Values) (page, error) {
	var p page
	if d := n.pause - time.Since(n.last); d > 0 {
		select {
		case <-ctx.Done():
			return p, ctx.Err()
		case <-time.After(d):
		}
	}
	defer func() { n.last = time.Now() }()
	req, err := http.NewRequestWithContext(ctx, "GET", n.url+"?"+q.Encode(), nil)
	if err != nil {
		return p, err
	}
	res, err := n.http.Do(req)
	if err != nil {
		if ue, ok := err.(*url.Error); ok {
			err = ue.Err // without the address, which says nothing to people
		}
		return p, fmt.Errorf("NVD cannot be reached: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests:
		return p, fmt.Errorf("NVD refuses for now, it was asked too often from this network (%d)", res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return p, fmt.Errorf("NVD answers with an error: %d %s", res.StatusCode, res.Header.Get("message"))
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxPage)).Decode(&p); err != nil {
		return p, fmt.Errorf("NVD sent something else than expected: %w", err)
	}
	return p, nil
}

// fetch reads what there is about a vendor; since: only what changed after that moment.
func (n *nvd) fetch(ctx context.Context, src source, since, now time.Time) ([]*record, error) {
	found := map[string]*record{}
	ask := func(key, value string) error {
		for from := 0; ; {
			q := url.Values{key: {value}, "resultsPerPage": {strconv.Itoa(pageSize)}, "startIndex": {strconv.Itoa(from)}}
			if !since.IsZero() {
				q.Set("lastModStartDate", since.UTC().Format("2006-01-02T15:04:05.000Z"))
				q.Set("lastModEndDate", now.UTC().Format("2006-01-02T15:04:05.000Z"))
			}
			p, err := n.get(ctx, q)
			if err != nil {
				return err
			}
			for i := range p.List {
				c := &p.List[i].CVE
				found[c.ID] = src.reduce(c)
			}
			if from += len(p.List); from >= p.Total || len(p.List) == 0 {
				return nil
			}
		}
	}
	for _, c := range src.cpe {
		if err := ask("virtualMatchString", c); err != nil {
			return nil, err
		}
	}
	for _, w := range src.words {
		if err := ask("keywordSearch", w); err != nil {
			return nil, err
		}
	}
	out := make([]*record, 0, len(found))
	for _, r := range found {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *record) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// reduce keeps what matters of a record. One that is not about this vendor keeps no versions and no
// text: it only says to forget what was known under that number.
func (src source) reduce(c *cve) *record {
	r := &record{ID: c.ID}
	if c.Status == "Rejected" {
		return r
	}
	named := false
	for _, conf := range c.Configurations {
		for _, node := range conf.Nodes {
			if node.Negate {
				continue
			}
			for _, m := range node.Match {
				// cpe:2.3:o:mikrotik:routeros:6.44.6:*:*:*:ltr:*:*:*
				f := strings.Split(strings.ReplaceAll(m.Criteria, `\:`, " "), ":")
				if len(f) < 10 || !m.Vulnerable || !src.maker.MatchString(f[3]) {
					continue
				}
				s := span{Product: plain(f[4]), From: m.From, After: m.After, Upto: m.Upto, Before: m.Before}
				if f[5] != "*" && f[5] != "-" {
					s.Exact = strings.ReplaceAll(f[5], `\`, "")
					if _, ok := parse(s.Exact + "-" + f[6]); ok && f[6] != "*" && f[6] != "-" {
						s.Exact += "-" + f[6]
					}
					s.Bare = f[6] == "-"
				}
				if f[9] == "ltr" || f[9] == "-" {
					s.Edition = f[9]
				}
				r.In = append(r.In, s)
			}
		}
	}
	if len(c.Configurations) == 0 {
		r.Claimed = true
		for _, a := range c.Affected {
			for _, d := range a.Data {
				if v := strings.ToLower(d.Vendor); v != "" && v != "n/a" {
					named = true
				}
				if !src.maker.MatchString(d.Vendor) && !src.maker.MatchString(d.Product) {
					continue
				}
				var fixed []string
				for _, v := range d.Versions {
					if _, ok := parse(v.Version); ok && v.Status == "unaffected" && v.Before == "" && v.Upto == "" {
						fixed = append(fixed, v.Version)
					}
				}
				p := plain(d.Product)
				for _, v := range d.Versions {
					if v.Status != "affected" {
						continue
					}
					s := span{Product: p, Upto: v.Upto, Before: v.Before, Fixed: fixed}
					for _, end := range []*string{&s.Upto, &s.Before} {
						if *end == "*" {
							*end = ""
						}
					}
					if from, ok := parse(v.Version); ok {
						end, ends := parse(s.Upto + s.Before)
						switch {
						case v.Upto == "" && v.Before == "":
							s.Exact = v.Version
						case len(from.n) == 1 && from.n[0] == 0 || ends && from.compare(end) >= 0: // "6.6.55 and before 6.6.55"
						default:
							s.From = v.Version
						}
					}
					r.In = append(r.In, s)
				}
				if len(d.Versions) == 0 && d.Default == "affected" {
					r.In = append(r.In, span{Product: p})
				}
			}
		}
	}
	text := ""
	for _, d := range c.Descriptions {
		if d.Lang == "en" && text == "" {
			text = strings.Join(strings.Fields(d.Value), " ")
		}
	}
	if len(r.In) == 0 {
		if named || len(c.Configurations) > 0 || !src.about.MatchString(text) {
			return &record{ID: c.ID}
		}
		// It names no product anywhere but in the text: people have to read it.
	}
	r.Text, r.Exploited, r.Score = text, c.Exploited, score(c.Metrics)
	if len(c.Published) >= 10 {
		r.Published = c.Published[:10]
	}
	r.Links = links(c)
	return r
}

// score is that of NVD, else of the one who reported it; version 3 first, as the most used one.
func score(all map[string]json.RawMessage) float64 {
	for _, kind := range []string{"cvssMetricV31", "cvssMetricV30", "cvssMetricV40", "cvssMetricV2"} {
		var list []metric
		if json.Unmarshal(all[kind], &list) != nil || len(list) == 0 {
			continue
		}
		i := max(0, slices.IndexFunc(list, func(m metric) bool { return m.Type == "Primary" }))
		return list[i].CVSS.Score
	}
	return 0
}

// links to read more: what the vendor says before anything else.
func links(c *cve) []string {
	rank := func(tags []string) int {
		for i, t := range []string{"Vendor Advisory", "Release Notes", "Patch", "Mitigation", "Third Party Advisory"} {
			if slices.Contains(tags, t) {
				return i
			}
		}
		return 9
	}
	refs := slices.Clone(c.References)
	slices.SortStableFunc(refs, func(a, b struct {
		URL  string
		Tags []string
	}) int {
		return rank(a.Tags) - rank(b.Tags)
	})
	var out []string
	for _, r := range refs {
		if (strings.HasPrefix(r.URL, "https://") || strings.HasPrefix(r.URL, "http://")) && !slices.Contains(out, r.URL) && len(out) < 3 {
			out = append(out, r.URL)
		}
	}
	return out
}
