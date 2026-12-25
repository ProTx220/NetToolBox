package reports

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"math"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/policy"
)

//go:embed report.html
var page string

//go:embed policy.html
var policyPage string

var tmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"percent": percent, "span": span, "bytes": size, "site": siteName, "day": dayName,
	"clock": func(t time.Time) string { return t.Local().Format("2 Jan 15:04") },
	"made":  func(t time.Time) string { return t.Local().Format("2 January 2006, 15:04 MST") },
	"dur": func(o Outage) string {
		if o.End.IsZero() {
			return "still away"
		}
		return span(int64(o.End.Sub(o.Start).Seconds()))
	},
	"join": strings.Join, "sites": sitesText, "about": aboutRule,
}).Parse(page + policyPage))

// aboutRule says for which devices a rule is, when not for all.
func aboutRule(r policy.Rule) string {
	var parts []string
	if len(r.Drivers) > 0 {
		names := []string{}
		for _, id := range r.Drivers {
			if d, ok := driver.Get(id); ok {
				id = d.Info().Name
			}
			names = append(names, id)
		}
		parts = append(parts, strings.Join(names, ", "))
	}
	if len(r.Sites) > 0 {
		parts = append(parts, strings.Join(r.Sites, ", "))
	}
	return strings.Join(parts, "; ")
}

// PolicyHTML is a policy report as one file, in the looks of the other reports.
func PolicyHTML(p *policy.Report) ([]byte, error) {
	var b bytes.Buffer
	err := tmpl.ExecuteTemplate(&b, "policypage", p)
	return b.Bytes(), err
}

func percent(v *float64) string {
	switch {
	case v == nil:
		return "—"
	case *v >= 100:
		return "100%"
	}
	return fmt.Sprintf("%.2f%%", math.Floor(*v*100+1e-6)/100)
}

// span writes seconds the way people say them.
func span(sec int64) string {
	switch {
	case sec <= 0:
		return "0"
	case sec < 60:
		return fmt.Sprintf("%d s", sec)
	case sec < 3600:
		return fmt.Sprintf("%d min", sec/60)
	case sec < 48*3600:
		return fmt.Sprintf("%d h %d min", sec/3600, sec%3600/60)
	}
	return fmt.Sprintf("%d d %d h", sec/86400, sec%86400/3600)
}

func size(n *uint64) string {
	if n == nil {
		return "—"
	}
	v, i, units := float64(*n), 0, []string{"B", "KB", "MB", "GB", "TB", "PB"}
	for v >= 1024 && i < len(units)-1 {
		v, i = v/1024, i+1
	}
	if v >= 100 || i == 0 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func siteName(s string) string {
	if s == "" {
		return "No site"
	}
	return s
}

func dayName(s string) string {
	t, err := time.Parse(dayForm, s)
	if err != nil {
		return s
	}
	return t.Format("2 Jan")
}

// About says which devices it is about.
func (r *Report) About() string { return sitesText(r.Sites) }

func sitesText(sites []string) string {
	if len(sites) == 0 {
		return "All sites"
	}
	names := []string{}
	for _, s := range sites {
		names = append(names, siteName(s))
	}
	return strings.Join(names, ", ")
}

type bar struct {
	X, Y, W, H float64
	Label      string // under every few bars
	Mid        float64
	Title      string
}

type chart struct {
	Bars []bar
	Top  string
}

// Chart: how long devices were away on each day, all of them together. There is none for a few days.
func (r *Report) Chart() *chart {
	var top int64
	for _, d := range r.Days {
		top = max(top, d.Down)
	}
	if len(r.Days) < 5 || top == 0 {
		return nil
	}
	const width, height = 700.0, 90.0
	c, slot, every := &chart{Top: span(top)}, width/float64(len(r.Days)), (len(r.Days)+9)/10
	for i, d := range r.Days {
		h := float64(d.Down) / float64(top) * height
		if d.Down > 0 {
			h = max(h, 1)
		}
		w := min(slot-2, 24)
		w = max(w, slot*0.6)
		b := bar{X: float64(i)*slot + (slot-w)/2, Y: 10 + height - h, W: w, H: h, Mid: (float64(i) + 0.5) * slot,
			Title: dayName(d.Name) + ": " + span(d.Down)}
		if i%every == 0 {
			b.Label = dayName(d.Name)
		}
		c.Bars = append(c.Bars, b)
	}
	return c
}

// HTML is the report as one file that needs nothing else.
func (r *Report) HTML() ([]byte, error) {
	var b bytes.Buffer
	err := tmpl.Execute(&b, r)
	return b.Bytes(), err
}

// Text is the short form, for the message the file comes with.
func (r *Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, %s.\n", r.About(), number(r.Total.Devices, "device", "devices"))
	if r.Total.Availability == nil {
		b.WriteString("Nothing was watched in these days.\n")
	} else {
		fmt.Fprintf(&b, "Available %s of the time, %s, %s away in all.\n", percent(r.Total.Availability), number(r.Total.Outages, "outage", "outages"), span(r.Total.Down))
		if r.Watched < 99 {
			fmt.Fprintf(&b, "Watched only %.0f%% of the time.\n", math.Floor(r.Watched))
		}
		worst := []string{}
		for _, d := range r.Devices {
			if d.Down > 0 && d.Availability != nil && len(worst) < 5 {
				worst = append(worst, d.Name+" "+percent(d.Availability))
			}
		}
		if len(worst) > 0 {
			b.WriteString("Least available: " + strings.Join(worst, ", ") + ".\n")
		}
	}
	if n := len(r.Work); n > 0 {
		fmt.Fprintf(&b, "Something to do on %s.\n", number(n, "device", "devices"))
	}
	if r.Policy != nil && r.Policy.Count.Broken > 0 {
		fmt.Fprintf(&b, "The policy is broken on %s.\n", number(r.Policy.Count.Broken, "device", "devices"))
	}
	b.WriteString("The whole report is in the file.")
	return b.String()
}
