package syslog

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/safefile"
)

// Entry is one message of a device. Time is when it arrived: the clocks of devices are often wrong, and
// syslog leaves out the year and the time zone.
type Entry struct {
	ID     string    `json:"id"`
	Time   time.Time `json:"time"`
	Device string    `json:"device"`
	Level  string    `json:"level"` // info, warning, error
	App    string    `json:"app,omitempty"`
	Text   string    `json:"text"`
}

func levelName(n int) string {
	switch {
	case n <= 3:
		return "error"
	case n == 4:
		return "warning"
	}
	return "info"
}

// The messages are kept in parts: <data>/syslog/<time of the first, ms>.log, one line for each message
// (time, device, level, program, text, with tabs between), and .log.gz once the part is full.
const (
	partSize = 8 << 20
	partAge  = 24 * time.Hour
	budget   = 3 * time.Second // of one search; the next one goes on from there
)

type part struct {
	start int64
	gz    bool
	size  int64 // on the disk
}

type files struct {
	dir string
	max int64

	mu    sync.Mutex
	parts []part // oldest first; only the last one can be open
	open  *os.File
	buf   bytes.Buffer // not in the file yet
	last  int64
	// packing: a full part is squeezed while searches go on.
	packing sync.WaitGroup
}

func openFiles(dir string) (*files, error) {
	f := &files{dir: dir, max: partSize}
	list, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range list {
		name := e.Name()
		if strings.HasSuffix(name, ".tmp") {
			os.Remove(filepath.Join(dir, name)) // of a squeeze that was cut short; the part itself is there
			continue
		}
		n, gz := strings.CutSuffix(name, ".log.gz")
		if !gz {
			var ok bool
			if n, ok = strings.CutSuffix(name, ".log"); !ok {
				continue
			}
		}
		start, err := strconv.ParseInt(n, 10, 64)
		st, err2 := e.Info()
		if err != nil || err2 != nil {
			continue
		}
		p := part{start, gz, st.Size()}
		if i := slices.IndexFunc(f.parts, func(x part) bool { return x.start == start }); i >= 0 {
			if gz { // squeezed, but the original was not removed any more
				f.parts[i] = p
			}
			os.Remove(f.path(part{start: start}))
			continue
		}
		f.parts = append(f.parts, p)
	}
	slices.SortFunc(f.parts, func(a, b part) int { return int(max(-1, min(1, a.start-b.start))) })
	for _, p := range f.parts[:max(0, len(f.parts)-1)] {
		if !p.gz { // the program ended before it was squeezed
			f.squeeze(p)
		}
	}
	return f, nil
}

func (f *files) path(p part) string {
	name := fmt.Sprintf("%013d.log", p.start)
	if p.gz {
		name += ".gz"
	}
	return filepath.Join(f.dir, name)
}

// add takes a message; flush puts it into the file.
func (f *files) add(at time.Time, device string, level int, app, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = max(f.last, at.UnixMilli()) // a clock that is set back does not mix the order
	fmt.Fprintf(&f.buf, "%d\t%s\t%d\t%s\t%s\n", f.last, device, level, app, text)
}

func (f *files) flush() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.write()
}

func (f *files) write() error {
	if f.buf.Len() == 0 {
		return nil
	}
	first, _, _ := bytes.Cut(f.buf.Bytes(), []byte("\t"))
	now, _ := strconv.ParseInt(string(first), 10, 64)
	if n := len(f.parts); n > 0 {
		if p := f.parts[n-1]; !p.gz && (p.size >= f.max || now-p.start >= partAge.Milliseconds()) {
			f.finish()
		}
	}
	if f.open == nil {
		if err := os.MkdirAll(f.dir, 0o700); err != nil {
			return err
		}
		n := len(f.parts)
		if n == 0 || f.parts[n-1].gz || f.parts[n-1].size >= f.max || now-f.parts[n-1].start >= partAge.Milliseconds() {
			if n > 0 {
				now = max(now, f.parts[n-1].start+1)
			}
			f.parts = append(f.parts, part{start: now})
		}
		p := &f.parts[len(f.parts)-1]
		h, err := os.OpenFile(f.path(*p), os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		// Begun on a new line even after a write that was cut short: only that message is lost.
		if st, err := h.Stat(); err == nil && st.Size() > 0 {
			p.size = st.Size()
			end := make([]byte, 1)
			if _, err := h.ReadAt(end, st.Size()-1); err == nil && end[0] != '\n' {
				h.Write([]byte("\n"))
				p.size++
			}
		}
		f.open = h
	}
	p := &f.parts[len(f.parts)-1]
	n, err := f.open.Write(f.buf.Bytes())
	p.size += int64(n)
	f.buf.Reset() // a full disk loses messages, not the memory
	return err
}

// finish closes the open part and squeezes it. Called with the lock.
func (f *files) finish() {
	if f.open != nil {
		f.open.Close()
		f.open = nil
	}
	f.squeeze(f.parts[len(f.parts)-1])
}

func (f *files) squeeze(p part) {
	f.packing.Go(func() {
		if err := f.pack(p); err != nil {
			log.Printf("syslog: %v", err)
		}
	})
}

func (f *files) pack(p part) error {
	b, err := os.ReadFile(f.path(p))
	if err != nil {
		return err
	}
	done := p
	done.gz = true
	tmp := f.path(done) + ".tmp"
	h, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(h)
	_, err = z.Write(b)
	err = errors.Join(err, z.Close(), h.Close())
	if err == nil {
		err = safefile.Rename(tmp, f.path(done))
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	st, err := os.Stat(f.path(done))
	if err != nil {
		return err
	}
	done.size = st.Size()
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := slices.IndexFunc(f.parts, func(x part) bool { return x.start == p.start }); i >= 0 {
		f.parts[i] = done
	} else {
		os.Remove(f.path(done)) // too old by now
	}
	return os.Remove(f.path(p))
}

func (f *files) close() error {
	f.mu.Lock()
	err := f.write()
	if f.open != nil {
		err = errors.Join(err, f.open.Close())
		f.open = nil
	}
	f.mu.Unlock()
	f.packing.Wait()
	return err
}

// tidy removes the oldest parts: those with nothing newer than keep, and what is over the size.
func (f *files) tidy(now time.Time, keep time.Duration, size int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := int64(0)
	for _, p := range f.parts {
		total += p.size
	}
	for len(f.parts) > 1 && (f.parts[1].start < now.Add(-keep).UnixMilli() || total > size) {
		if err := os.Remove(f.path(f.parts[0])); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("syslog: %v", err)
			return
		}
		total -= f.parts[0].size
		f.parts = f.parts[1:]
	}
}

func (f *files) usage() (size int64, oldest time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.parts {
		size += p.size
	}
	if len(f.parts) > 0 {
		oldest = time.UnixMilli(f.parts[0].start).UTC()
	}
	return size + int64(f.buf.Len()), oldest
}

func (f *files) read(p part) ([]byte, error) {
	b, err := os.ReadFile(f.path(p))
	if errors.Is(err, os.ErrNotExist) && !p.gz { // squeezed a moment ago
		p.gz = true
		b, err = os.ReadFile(f.path(p))
	}
	if err != nil || !p.gz {
		return b, err
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}

// Query of the messages, newest first.
type Query struct {
	Sees   func(device string) bool // nil: all
	Text   string                   // in the program or the text
	Level  string                   // warning: also errors
	Since  time.Time
	Until  time.Time
	Cursor string // Next of the answer before
	Limit  int
	match  func(row) bool // nil: all
}

type Page struct {
	Entries []Entry `json:"entries"`
	Next    string  `json:"next,omitempty"` // there may be more: go on from here
	// Reached: the search took long and stopped at this time.
	Reached time.Time `json:"reached,omitzero"`
}

var errCursor = errors.New("no such place in the log")

func (f *files) search(q Query) (Page, error) {
	out := Page{Entries: []Entry{}}
	f.mu.Lock()
	if err := f.write(); err != nil { // a full disk: what is there can be read
		log.Printf("syslog: %v", err)
	}
	parts := slices.Clone(f.parts)
	f.mu.Unlock()
	from, end := int64(0), -1
	if q.Cursor != "" {
		a, b, ok := strings.Cut(q.Cursor, "-")
		var err1, err2 error
		from, err1 = strconv.ParseInt(a, 10, 64)
		end, err2 = strconv.Atoi(b)
		if !ok || err1 != nil || err2 != nil || end < 0 {
			return out, errCursor
		}
	}
	worst := maxLevel
	switch q.Level {
	case "error":
		worst = 3
	case "warning":
		worst = 4
	}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	since, until := int64(0), int64(1)<<62
	if !q.Since.IsZero() {
		since = q.Since.UnixMilli()
	}
	if !q.Until.IsZero() {
		until = q.Until.UnixMilli()
	}
	begun := time.Now()
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		if q.Cursor != "" && p.start > from || p.start > until {
			continue
		}
		if i+1 < len(parts) && parts[i+1].start < since {
			break
		}
		b, err := f.read(p)
		if errors.Is(err, os.ErrNotExist) {
			break // too old by now
		}
		if err != nil {
			return out, err
		}
		if q.Cursor != "" && p.start == from {
			b = b[:min(end, len(b))]
		}
		for n := 0; len(b) > 0; n++ {
			if len(out.Entries) == q.Limit || n%4096 == 0 && time.Since(begun) > budget {
				out.Next = fmt.Sprintf("%d-%d", p.start, len(b))
				if len(out.Entries) < q.Limit {
					out.Reached = time.UnixMilli(p.start).UTC()
					if l, ok := split(lastLine(b)); ok {
						out.Reached = time.UnixMilli(l.at).UTC()
					}
				}
				return out, nil
			}
			row := lastLine(b)
			b = b[:len(b)-len(row)]
			l, ok := split(row)
			if !ok || l.at > until || l.level > worst || q.Sees != nil && !q.Sees(l.device) {
				continue
			}
			if l.at < since {
				return out, nil
			}
			if text != "" && !strings.Contains(haystack(l.app, l.text), text) || q.match != nil && !q.match(l) {
				continue
			}
			out.Entries = append(out.Entries, Entry{ID: fmt.Sprintf("%d-%d", p.start, len(b)), Time: time.UnixMilli(l.at).UTC(),
				Device: l.device, Level: levelName(l.level), App: l.app, Text: l.text})
		}
	}
	return out, nil
}

func lastLine(b []byte) []byte {
	return b[bytes.LastIndexByte(b[:len(b)-1], '\n')+1:]
}

type row struct {
	at        int64
	device    string
	level     int
	app, text string
}

func split(b []byte) (row, bool) {
	f := strings.SplitN(strings.TrimSuffix(string(b), "\n"), "\t", 5)
	if len(f) != 5 {
		return row{}, false
	}
	at, err := strconv.ParseInt(f[0], 10, 64)
	level, err2 := strconv.Atoi(f[2])
	return row{at, f[1], level, f[3], f[4]}, err == nil && err2 == nil
}
