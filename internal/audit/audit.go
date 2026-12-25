// Package audit writes down who did what: one line of JSON for each change, in <data>/audit.jsonl.
// No passwords and no values get into it, only what was done and to which device.
package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/safefile"
)

type Entry struct {
	Time     time.Time `json:"time"`
	UserID   string    `json:"userId,omitempty"`
	User     string    `json:"user,omitempty"` // names as they were
	IP       string    `json:"ip,omitempty"`
	Act      string    `json:"act"`
	Detail   string    `json:"detail,omitempty"`
	DeviceID string    `json:"deviceId,omitempty"`
	Device   string    `json:"device,omitempty"`
	Failed   bool      `json:"failed,omitempty"`
}

// maxSize of the file; then it becomes audit.old.jsonl and a new one begins. Some 40 000 entries in each.
const maxSize = 8 << 20

type Log struct {
	path string
	max  int64
	mu   sync.Mutex
}

func Open(dataDir string) *Log {
	return &Log{path: filepath.Join(dataDir, "audit.jsonl"), max: maxSize}
}

func (l *Log) old() string { return strings.TrimSuffix(l.path, ".jsonl") + ".old.jsonl" }

func (l *Log) Add(e Entry) error {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	if r := []rune(e.Detail); len(r) > 300 {
		e.Detail = string(r[:300]) + "…"
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, err := os.Stat(l.path); err == nil && st.Size() > l.max {
		if err := safefile.Rename(l.path, l.old()); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// Begun on a new line even after a write that was cut short: only that one is lost.
	if st, err := f.Stat(); err == nil && st.Size() > 0 && !l.endsLine(st.Size()) {
		b = append([]byte("\n"), b...)
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

func (l *Log) endsLine(size int64) bool {
	f, err := os.Open(l.path)
	if err != nil {
		return true
	}
	defer f.Close()
	last := make([]byte, 1)
	_, err = f.ReadAt(last, size-1)
	return err != nil || last[0] == '\n'
}

type Filter struct {
	Text   string // in the user, the device, the act or the detail
	User   string // id
	Offset int
	Limit  int
}

// List gives the entries, newest first, and whether there are more.
func (l *Log) List(f Filter) (out []Entry, more bool, err error) {
	out = []Entry{}
	q := strings.ToLower(strings.TrimSpace(f.Text))
	l.mu.Lock()
	var parts [2][]byte
	for i, p := range []string{l.path, l.old()} {
		if parts[i], err = os.ReadFile(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			l.mu.Unlock()
			return nil, false, err
		}
	}
	l.mu.Unlock()
	skip := f.Offset
	for _, b := range parts {
		for len(b) > 0 {
			b = bytes.TrimRight(b, "\n")
			i := bytes.LastIndexByte(b, '\n') + 1
			var e Entry
			line := b[i:]
			b = b[:i]
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			if f.User != "" && e.UserID != f.User {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.User+"\n"+e.Device+"\n"+e.Act+"\n"+e.Detail+"\n"+e.IP), q) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			if len(out) == f.Limit {
				return out, true, nil
			}
			out = append(out, e)
		}
	}
	return out, false, nil
}
