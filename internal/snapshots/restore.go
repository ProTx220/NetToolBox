package snapshots

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
)

// Step is one request to the device.
type Step struct {
	Title  string `json:"title"`
	Action string `json:"action"` // add | change | delete | move
	Note   string `json:"note,omitempty"`
	method string
	path   string
	body   any
}

// blocked: why a change found on the device now (the newer side) cannot be put back, or "".
func blocked(c *Change) string {
	sec := c.toSec
	switch {
	case sec == nil:
		return "the device does not have this section now"
	case c.Kind == Reordered:
		return "the order can only be changed on the device"
	case c.Item == "" && c.Field == "":
		return "this section is new on the device"
	}
	if c.Field == "" {
		switch {
		case c.Kind == Removed && !has(sec.Methods, "POST"):
			return "entries cannot be added here"
		case c.Kind == Added && !has(sec.Methods, "DELETE") && !has(sec.ItemMethods, "DELETE"):
			return "entries cannot be deleted here"
		case c.Kind == Added && c.itemID == "":
			return "the entry has no id"
		}
		return ""
	}
	_, list := sec.Data.([]any)
	switch {
	case sec.readOnly(c.topKey):
		return "the device sets it itself"
	case c.partial || c.Secret && c.Kind != Added && allMask(c.before):
		return "the snapshot does not have the password or key"
	case list && c.itemID == "":
		return "the entry has no id"
	case !has(sec.Methods, "PUT") && !has(sec.ItemMethods, "PUT"):
		return "this section cannot be changed from here"
	}
	return ""
}

// allMask: some devices answer with stars instead of the password.
func allMask(v any) bool {
	s, ok := v.(string)
	return ok && strings.Trim(s, "*•●") == ""
}

// Plan turns chosen changes into requests. Entries are added first, then changed, then deleted: what
// refers to an entry that was gone finds it again, and nothing is deleted while something still uses it.
func Plan(d Diff, chosen []int) []Step {
	var add, change, del, delOne []Step
	type target struct{ path, id string }
	changes := map[target]int{}
	deletes := map[string]int{}

	order := append([]int(nil), chosen...)
	sort.Ints(order)
	for n, i := range order {
		if i < 0 || i >= len(d.Changes) || n > 0 && order[n-1] == i {
			continue
		}
		c := &d.Changes[i]
		if blocked(c) != "" {
			continue
		}
		sec := c.toSec
		where := strings.Join(c.Menu, " / ")
		if n := len(c.Menu); c.Section != "" && (n == 0 || !strings.EqualFold(c.Section, c.Menu[n-1])) {
			where += " / " + c.Section
		}
		if c.Item != "" {
			where += ": " + c.Item
		}
		switch {
		case c.Field == "" && c.Kind == Removed:
			data, left := map[string]any{}, false
			for k, v := range c.entry {
				if sec.readOnly(k) || strings.HasPrefix(k, ".") || isEmpty(v) {
					continue
				}
				if hasHidden(v) || sec.secret(k) && allMask(v) {
					left = true
					continue
				}
				data[k] = v
			}
			s := Step{Title: where, Action: "add", method: http.MethodPost, path: sec.Path, body: data}
			if left {
				s.Note = "without its passwords and keys: the snapshot does not have them"
			}
			add = append(add, s)
		case c.Field == "":
			if !has(sec.Methods, "DELETE") {
				// From the end of the list: deleting an entry may rename the ones after it.
				delOne = append([]Step{{Title: where, Action: "delete", method: http.MethodDelete, path: itemPath(sec, c.itemID)}}, delOne...)
				continue
			}
			if at, ok := deletes[sec.Path]; ok {
				del[at].body = append(del[at].body.([]any), c.itemID)
				del[at].Title += ", " + c.Item
				continue
			}
			del = append(del, Step{Title: where, Action: "delete", method: http.MethodDelete, path: sec.Path, body: []any{c.itemID}})
			deletes[sec.Path] = len(del) - 1
		default:
			k := target{sec.Path, c.itemID}
			at, ok := changes[k]
			if !ok {
				s := Step{Title: where, Action: "change", method: http.MethodPut, body: map[string]any{}}
				switch {
				case c.itemID == "":
					s.path = sec.Path
				case has(sec.ItemMethods, "PUT"):
					s.path = itemPath(sec, c.itemID)
				default: // all entries in one request
					s.path = sec.Path
					s.body = []any{map[string]any{"id": c.itemID}}
				}
				change = append(change, s)
				at = len(change) - 1
				changes[k] = at
			}
			data, single := change[at].body.(map[string]any)
			if !single {
				data = change[at].body.([]any)[0].(map[string]any)
			}
			setPath(data, strings.Split(c.Field, "."), c.before)
			if change[at].Note != "" {
				change[at].Note += ", "
			}
			change[at].Note += c.Label
		}
	}
	return append(append(append(add, change...), del...), delOne...)
}

func itemPath(sec *Section, id string) string {
	id = strings.ReplaceAll(url.PathEscape(id), "%2A", "*") // the ids of RouterOS: "*1F"
	if i := strings.LastIndex(sec.ItemPath, "{"); i >= 0 {
		if j := strings.Index(sec.ItemPath[i:], "}"); j > 0 {
			return sec.ItemPath[:i] + id + sec.ItemPath[i+j+1:]
		}
	}
	return sec.Path + "/" + id
}

func setPath(m map[string]any, parts []string, v any) {
	if len(parts) == 1 {
		m[parts[0]] = v
		return
	}
	child, _ := m[parts[0]].(map[string]any)
	if child == nil {
		child = map[string]any{}
		m[parts[0]] = child
	}
	setPath(child, parts[1:], v)
}

type Failure struct {
	Title string `json:"title"`
	Error string `json:"error"`
}

type Restored struct {
	Done     int       `json:"done"`
	Failures []Failure `json:"failures"`
	NotDone  int       `json:"notDone,omitempty"` // the device stopped answering before these
	Undone   string    `json:"undone,omitempty"`  // it takes all of it back by itself: why and when
}

// Apply runs the steps one after another. A refused one does not stop the others. guard is the undo the
// device has been given for them, if any; to keep the changes is up to the caller.
func Apply(ctx context.Context, dev driver.Configurable, steps []Step, guard driver.Undo, progress func(done, total int)) Restored {
	res := Restored{Failures: []Failure{}}
	for i, s := range steps {
		progress(i, len(steps))
		if guard != nil {
			if err := guard.Extend(ctx); err != nil {
				res.Failures = append(res.Failures, Failure{"Automatic undo", driver.Describe(err)})
				res.NotDone = len(steps) - i
				break
			}
		}
		limit := time.Minute
		if guard != nil {
			limit = driver.StepLimit
		}
		sctx, cancel := context.WithTimeout(ctx, limit)
		_, err := dev.ConfigWrite(sctx, s.method, s.path, s.body)
		cancel()
		if err == nil {
			res.Done++
			continue
		}
		var we *config.WriteError
		msg := driver.Describe(err)
		if errors.As(err, &we) {
			msg = we.Error()
		}
		res.Failures = append(res.Failures, Failure{s.Title, msg})
		if errors.Is(err, driver.ErrUnreachable) || errors.Is(err, driver.ErrAuth) || ctx.Err() != nil {
			res.NotDone = len(steps) - i - 1
			break
		}
	}
	progress(len(steps), len(steps))
	return res
}
