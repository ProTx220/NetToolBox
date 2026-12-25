package snapshots

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
)

const parallel = 4 // small routers answer slowly: a few requests at a time

// Collect reads every settings section of a device. progress is told how far it is; the total grows
// when lists turn out to have entries with sections of their own.
func Collect(ctx context.Context, dev driver.Configurable, progress func(done, total int)) (*Snapshot, error) {
	tree, err := dev.ConfigTree(ctx)
	if err != nil {
		return nil, err
	}
	var plain, nested []task
	seen := map[string]bool{}
	var walk func(n *config.Node) error
	walk = func(n *config.Node) error {
		if n.Page {
			p, err := dev.ConfigPage(ctx, n.Path)
			if err != nil {
				return err
			}
			for _, sec := range p.Sections {
				if !keeps(sec) || seen[sec.Path] {
					continue
				}
				seen[sec.Path] = true
				t := task{sec: newSection(sec, p.Path), params: sec.Params}
				if len(sec.Params) == 0 {
					plain = append(plain, t)
				} else if len(sec.Params) == 1 && !strings.Contains(sec.Params[0].Source, "{") {
					nested = append(nested, t)
				}
			}
		}
		for _, c := range n.Children {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(&tree.Root); err != nil {
		return nil, err
	}
	if len(plain) == 0 {
		return nil, errors.New("this device has no settings to read")
	}

	c := &collector{dev: dev, snap: &Snapshot{Errors: map[string]string{}}, progress: progress, total: len(plain)}
	c.snap.Meta.Taken = time.Now().UTC()
	if err := c.run(ctx, plain); err != nil {
		return nil, err
	}
	var more []task
	for _, t := range nested {
		more = append(more, c.expand(t)...)
	}
	c.total += len(more)
	if err := c.run(ctx, more); err != nil {
		return nil, err
	}
	if len(c.snap.Sections) == 0 {
		return nil, errors.New("the device did not give any of its settings")
	}
	c.snap.sort()
	c.snap.count()
	return c.snap, nil
}

// keeps: settings that someone can change. Lists the device fills itself (blocked logins and the like)
// would show up as changes every time.
func keeps(sec config.Section) bool {
	if sec.Kind != config.Collection && sec.Kind != config.Single {
		return false
	}
	return has(sec.Methods, "GET") &&
		(has(sec.Methods, "PUT") || has(sec.Methods, "POST") || has(sec.ItemMethods, "PUT"))
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func newSection(sec config.Section, menu []string) Section {
	out := Section{
		Path: sec.Path, Menu: menu, Title: sec.Title, Kind: sec.Kind, Methods: sec.Methods,
		ItemPath: sec.ItemPath, ItemMethods: sec.ItemMethods, Labels: map[string]string{},
	}
	for _, f := range sec.Fields {
		if f.Label != "" && f.Label != f.Key {
			out.Labels[f.Key] = f.Label
		}
		if f.ReadOnly && f.Key != "id" {
			out.ReadOnly = append(out.ReadOnly, f.Key)
		}
		if f.Secret && !notSecretKey.MatchString(f.Key) {
			out.Secret = append(out.Secret, f.Key)
		}
	}
	return out
}

type task struct {
	sec    Section
	params []config.Param
}

type collector struct {
	dev      driver.Configurable
	progress func(done, total int)

	mu    sync.Mutex
	snap  *Snapshot
	done  int
	total int
}

func (c *collector) run(ctx context.Context, tasks []task) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	jobs := make(chan task)
	var wg sync.WaitGroup
	for range parallel {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range jobs {
				if err := c.read(ctx, t.sec); err != nil {
					cancel(err)
				}
			}
		}()
	}
	c.report()
feed:
	for _, t := range tasks {
		select {
		case jobs <- t:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	return context.Cause(ctx)
}

func (c *collector) report() {
	if c.progress != nil {
		c.mu.Lock()
		done, total := c.done, c.total
		c.mu.Unlock()
		c.progress(done, total)
	}
}

// read returns an error only when going on makes no sense: half of a configuration is not a snapshot.
func (c *collector) read(ctx context.Context, sec Section) error {
	var v any
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		v, err = c.dev.ConfigRead(rctx, sec.Path, false)
		cancel()
		if err == nil || !errors.Is(err, driver.ErrUnreachable) || ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, driver.ErrUnreachable) || errors.Is(err, driver.ErrAuth) {
		return err
	}
	c.mu.Lock()
	switch {
	case errors.Is(err, config.ErrNotInstalled):
		c.snap.Missing = append(c.snap.Missing, sec.Path)
	case err != nil:
		c.snap.Errors[sec.Path] = driver.Describe(err)
	default:
		sec.Data = plain(v)
		c.snap.Sections = append(c.snap.Sections, sec)
	}
	c.done++
	c.mu.Unlock()
	c.report()
	return nil
}

var paramRe = regexp.MustCompile(`\{[^}]+\}`)

// expand makes one task for each entry the nested section exists for ("peers of wg0").
func (c *collector) expand(t task) []task {
	p := t.params[0]
	src := c.snap.section(p.Source)
	if src == nil {
		return nil
	}
	var out []task
	for _, e := range entriesOf(src) {
		id := text(e.data[p.Field])
		if id == "" || strings.ContainsAny(id, "/?#%") || strings.Contains(id, "..") {
			continue
		}
		n := t
		fill := func(path string) string {
			return strings.Replace(path, "{"+p.Name+"}", url.PathEscape(id), 1)
		}
		n.sec.Path, n.sec.ItemPath = fill(t.sec.Path), fill(t.sec.ItemPath)
		n.sec.Nested = &Nested{Template: t.sec.Path, Source: p.Source, Entry: e.id, Label: e.label}
		if paramRe.MatchString(n.sec.Path) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// --- entries ---

type entry struct {
	id    string // "" for single settings
	label string
	data  map[string]any
}

var nameKeys = []string{"name", "ssid", "description", "ifname", "interface", "title", "comment"}

// entriesOf: the entries of a list, or the settings object itself as the only one.
func entriesOf(s *Section) []entry {
	if s == nil {
		return nil
	}
	if m, ok := s.Data.(map[string]any); ok {
		return []entry{{data: m}}
	}
	list, _ := s.Data.([]any)
	out := make([]entry, 0, len(list))
	for i, v := range list {
		m, ok := v.(map[string]any)
		if !ok {
			m = map[string]any{"value": v}
		}
		e := entry{id: text(m["id"]), data: m}
		for _, k := range nameKeys {
			if n, ok := m[k].(string); ok && n != "" {
				e.label = n
				break
			}
		}
		if e.label == "" {
			e.label = e.id
		}
		if e.label == "" {
			e.label = fmt.Sprintf("entry %d", i+1)
		}
		out = append(out, e)
	}
	return out
}
