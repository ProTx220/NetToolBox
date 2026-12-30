package trends

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A level is one coarseness. All of them are filled from the polls themselves, so a peak of a second is
// still there in the year.
type level struct {
	name string
	step time.Duration
	keep time.Duration
	file string // what one file spans, as a time format
}

const day = 24 * time.Hour

var levels = [...]level{
	{"minutes", time.Minute, 3 * day, "2006-01-02"},
	{"quarters", 15 * time.Minute, 40 * day, "2006-01"},
	{"hours", 2 * time.Hour, 400 * day, "2006"},
}

const (
	ext      = ".trend"
	maxNames = 4000 // different series in one file
	maxRows  = 3000 // kept in memory while the disk refuses them
)

// A file is a list of records: length, CRC-32, body. The body is a name, which gets the next number, or a
// row: the time in steps, how many seconds of it were measured, and the values by number. Files only grow; what a
// power cut left of a record at the end is cut off before the next one is added. Rows with the same time
// belong together: the program was stopped in between.
const (
	recName = 'n'
	recRow  = 'r'
)

// How a value is written: the low two bits after its number.
const (
	fullPair = iota // average and peak
	oneValue        // both are the same
	zero            // both are 0: a port on which nothing happens
)

type value struct {
	key       string
	avg, peak float64
}

type row struct {
	t      int64 // number of the step since 1970
	n      int   // seconds that were measured
	values []value
}

// cell gathers one value until its step is over. A value counts for the time since the poll before it:
// a device that somebody looks at is asked ten times as often, and that must not weigh more.
type cell struct {
	sum, peak float64
	n         int // seconds
}

func (c *cell) add(v float64, sec int, low bool) {
	if c.n == 0 || low && v < c.peak || !low && v > c.peak {
		c.peak = v
	}
	c.sum += v * float64(sec)
	c.n += sec
}

// lows are the values of which the smallest is the bad one.
var lows = []string{"up", "rsrp", "rsrq", "sinr", "signal"}

func isLow(key string) bool {
	kind, _, _ := strings.Cut(key, ":")
	return slices.Contains(lows, kind)
}

// book is one level of one device.
type book struct {
	level
	dir string

	t     int64 // the step that is going on
	n     int
	cells map[string]*cell
	rows  []row // over, but not written yet

	path  string         // of the file that was written last
	names map[string]int // its series
	next  int            // number of the next one
}

func (b *book) add(at time.Time, sec int, values []value) {
	t := at.Unix() / int64(b.step/time.Second)
	if t != b.t {
		b.close()
		b.t = t
	}
	if b.cells == nil {
		b.cells = map[string]*cell{}
	}
	b.n += sec
	for _, v := range values {
		c := b.cells[v.key]
		if c == nil {
			c = &cell{}
			b.cells[v.key] = c
		}
		c.add(v.avg, sec, isLow(v.key))
	}
}

// open is the row of the step that is going on.
func (b *book) open() (row, bool) {
	if len(b.cells) == 0 {
		return row{}, false
	}
	r := row{t: b.t, n: b.n}
	for k, c := range b.cells {
		r.values = append(r.values, value{k, c.sum / float64(c.n), c.peak})
	}
	slices.SortFunc(r.values, func(a, b value) int { return strings.Compare(a.key, b.key) })
	return r, true
}

func (b *book) close() {
	if r, ok := b.open(); ok {
		b.rows = append(b.rows, r)
		b.rows = b.rows[max(0, len(b.rows)-maxRows):]
	}
	b.cells, b.n = nil, 0
}

func (b *book) when(t int64) time.Time { return time.Unix(t*int64(b.step/time.Second), 0).UTC() }

func (b *book) fileOf(t int64) string {
	return filepath.Join(b.dir, b.name+"-"+b.when(t).Format(b.file)+ext)
}

// write appends the finished rows to their files.
func (b *book) write() error {
	for len(b.rows) > 0 {
		path, n := b.fileOf(b.rows[0].t), 1
		for n < len(b.rows) && b.fileOf(b.rows[n].t) == path {
			n++
		}
		if err := b.append(path, b.rows[:n]); err != nil {
			b.path = "" // look again what is in it
			return err
		}
		b.rows = b.rows[n:]
	}
	b.rows = nil
	return nil
}

func (b *book) append(path string, rows []row) error {
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if b.path != path {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		names, next := map[string]int{}, 0
		good := read(data, func(name string) { names[name] = next; next++ }, nil)
		if err := f.Truncate(int64(good)); err != nil {
			return err
		}
		b.path, b.names, b.next = path, names, next
	}
	var buf []byte
	for _, r := range rows {
		body := []byte{recRow}
		body = binary.AppendUvarint(body, uint64(r.t))
		body = binary.AppendUvarint(body, uint64(r.n))
		for _, v := range r.values {
			i, ok := b.names[v.key]
			if !ok {
				if b.next >= maxNames {
					continue
				}
				i = b.next
				b.names[v.key] = i
				b.next++
				buf = record(buf, append([]byte{recName}, v.key...))
			}
			avg, peak := pack(v.avg), pack(v.peak)
			how := uint64(fullPair)
			switch {
			case avg == 0 && peak == 0:
				how = zero
			case avg == peak:
				how = oneValue
			}
			body = binary.AppendUvarint(body, uint64(i)<<2|how)
			if how != zero {
				body = append(body, byte(avg>>16), byte(avg>>8), byte(avg))
			}
			if how == fullPair {
				body = append(body, byte(peak>>16), byte(peak>>8), byte(peak))
			}
		}
		buf = record(buf, body)
	}
	if _, err := f.Seek(0, 2); err != nil {
		return err
	}
	_, err = f.Write(buf)
	return err
}

// pack keeps the first three bytes of a float32: four digits are right.
func pack(v float64) uint32 {
	if v = float64(float32(v)); v == 0 {
		return 0
	}
	return (math.Float32bits(float32(v)) + 0x80) >> 8
}

func unpack(b []byte) float64 {
	return float64(math.Float32frombits(uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8))
}

func record(buf, body []byte) []byte {
	buf = binary.AppendUvarint(buf, uint64(len(body)))
	buf = binary.LittleEndian.AppendUint32(buf, crc32.ChecksumIEEE(body))
	return append(buf, body...)
}

// read goes through the records and says how many bytes of them are good.
func read(data []byte, name func(string), each func(t int64, n int, body []byte) bool) (good int) {
	for {
		size, k := binary.Uvarint(data[good:])
		if k <= 0 || size == 0 || size > uint64(len(data)) || good+k+4+int(size) > len(data) {
			return good
		}
		at := good + k + 4
		body := data[at : at+int(size)]
		if crc32.ChecksumIEEE(body) != binary.LittleEndian.Uint32(data[at-4:]) {
			return good
		}
		switch {
		case body[0] == recName:
			name(string(body[1:]))
		case body[0] == recRow && each != nil:
			t, a := binary.Uvarint(body[1:])
			if a <= 0 {
				return good
			}
			n, c := binary.Uvarint(body[1+a:])
			if c <= 0 {
				return good
			}
			if !each(int64(t), int(n), body[1+a+c:]) {
				return good
			}
		}
		good = at + int(size)
	}
}

// each goes through what there is between two steps, [from, to): files, what waits for the disk, and the
// step that is going on.
func (b *book) each(from, to int64, f func(t int64, n int, v value)) error {
	last := ""
	for t := from; ; t = min(t+int64(day/b.step), to-1) { // no file spans less than a day
		if path := b.fileOf(t); path != last {
			last = path
			data, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			var names []string
			read(data, func(n string) { names = append(names, n) }, func(t int64, n int, body []byte) bool {
				if t >= from && t < to {
					values(body, names, func(v value) { f(t, n, v) })
				}
				return true
			})
		}
		if t >= to-1 {
			break
		}
	}
	rows := b.rows
	if r, ok := b.open(); ok {
		rows = append(slices.Clip(rows), r)
	}
	for _, r := range rows {
		if r.t >= from && r.t < to {
			for _, v := range r.values {
				f(r.t, r.n, v)
			}
		}
	}
	return nil
}

func values(body []byte, names []string, f func(value)) {
	for len(body) > 0 {
		x, k := binary.Uvarint(body)
		if k <= 0 || x>>2 >= uint64(len(names)) {
			return
		}
		body = body[k:]
		v := value{key: names[x>>2]}
		need := [4]int{fullPair: 6, oneValue: 3}[x&3]
		if len(body) < need {
			return
		}
		switch x & 3 {
		case fullPair:
			v.avg, v.peak = unpack(body), unpack(body[3:])
		case oneValue:
			v.avg = unpack(body)
			v.peak = v.avg
		}
		body = body[need:]
		f(v)
	}
}

// files of this level, oldest first.
func (b *book) files() []string {
	list, _ := filepath.Glob(filepath.Join(b.dir, b.name+"-*"+ext))
	slices.Sort(list)
	return list
}

// begins tells when the oldest row is from.
func (b *book) begins() (time.Time, bool) {
	for _, path := range b.files() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		first := int64(-1)
		read(data, func(string) {}, func(t int64, _ int, _ []byte) bool { first = t; return false })
		if first >= 0 {
			return b.when(first), true
		}
	}
	if len(b.rows) > 0 {
		return b.when(b.rows[0].t), true
	}
	if len(b.cells) > 0 {
		return b.when(b.t), true
	}
	return time.Time{}, false
}

// tidy removes the files in which everything is too old.
func (b *book) tidy(now time.Time) {
	oldest := b.name + "-" + now.UTC().Add(-b.keep).Format(b.file) + ext
	for _, path := range b.files() {
		if filepath.Base(path) < oldest {
			os.Remove(path)
		}
	}
}
