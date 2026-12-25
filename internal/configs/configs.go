// Package configs keeps versions of the configuration a device writes as text (a RouterOS export) and
// tells what changed between two of them. It works for every device whose driver is a
// driver.ConfigExporter; the settings pages of other devices have package snapshots instead.
package configs

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

var ErrNotFound = errors.New("no such version")

// Meta is what the list of versions shows.
type Meta struct {
	ID       string    `json:"id"`
	Taken    time.Time `json:"taken"`
	Note     string    `json:"note,omitempty"`
	Ext      string    `json:"ext"`                // ".rsc"
	Firmware string    `json:"firmware,omitempty"` // what the device ran then
	Lines    int       `json:"lines"`              // commands, with long ones joined
	Size     int       `json:"size"`
	Hash     string    `json:"hash"` // of the commands, so a new export of the same configuration is noticed
	// Against the version before it; First marks the oldest one kept.
	Added   int  `json:"added"`
	Removed int  `json:"removed"`
	First   bool `json:"first,omitempty"`
	Auto    bool `json:"auto,omitempty"` // kept by the schedule, which also removes old ones
}

// Store: files are <data>/configs/<device>/<id>.cfg. The first line is the Meta in clear, for the list;
// the second one is the text, compressed and encrypted: even without passwords a configuration tells a
// lot about a network.
type Store struct {
	dir string
	box *secrets.Box
	mu  sync.Mutex
}

func New(dataDir string, box *secrets.Box) *Store {
	return &Store{dir: filepath.Join(dataDir, "configs"), box: box}
}

const fileExt = ".cfg"

var idRe = regexp.MustCompile(`^[0-9A-Za-z]+(-[0-9A-Za-z]+)*$`)

func (s *Store) path(device, id string) (string, error) {
	if !idRe.MatchString(device) || !idRe.MatchString(id) {
		return "", ErrNotFound
	}
	return filepath.Join(s.dir, device, id+fileExt), nil
}

func bind(device, id string) string { return "config/" + device + "/" + id }

// List gives the versions of a device, newest first.
func (s *Store) List(device string) ([]Meta, error) {
	if !idRe.MatchString(device) {
		return nil, ErrNotFound
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, device))
	if errors.Is(err, os.ErrNotExist) {
		return []Meta{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Meta{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), fileExt)
		if !ok || e.IsDir() {
			continue
		}
		m, err := s.head(device, id)
		if err != nil {
			continue // a damaged file hides only itself
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Taken.After(out[j].Taken) })
	if n := len(out); n > 0 {
		out[n-1].First = true
	}
	return out, nil
}

func (s *Store) head(device, id string) (Meta, error) {
	p, err := s.path(device, id)
	if err != nil {
		return Meta{}, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return Meta{}, ErrNotFound
	}
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	line, err := readLine(f)
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := json.Unmarshal(line, &m); err != nil || m.ID != id {
		return Meta{}, errors.New("damaged version file")
	}
	return m, nil
}

func readLine(r io.Reader) ([]byte, error) {
	var out []byte
	buf := make([]byte, 512)
	for {
		n, err := r.Read(buf)
		if i := bytes.IndexByte(buf[:n], '\n'); i >= 0 {
			return append(out, buf[:i]...), nil
		}
		out = append(out, buf[:n]...)
		if err != nil || len(out) > 1<<16 {
			return nil, errors.New("damaged version file")
		}
	}
}

// Get gives a version and its text.
func (s *Store) Get(device, id string) (Meta, string, error) {
	p, err := s.path(device, id)
	if err != nil {
		return Meta{}, "", err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Meta{}, "", ErrNotFound
	}
	if err != nil {
		return Meta{}, "", err
	}
	head, body, ok := bytes.Cut(b, []byte{'\n'})
	var m Meta
	if !ok || json.Unmarshal(head, &m) != nil || m.ID != id {
		return Meta{}, "", errors.New("damaged version file")
	}
	plain, err := s.box.Unseal(strings.TrimSpace(string(body)), bind(device, id))
	if err != nil {
		return Meta{}, "", err
	}
	z, err := gzip.NewReader(strings.NewReader(plain))
	if err != nil {
		return Meta{}, "", err
	}
	text, err := io.ReadAll(io.LimitReader(z, 64<<20))
	if err != nil {
		return Meta{}, "", err
	}
	return m, string(text), nil
}

// Save keeps a new version, unless the configuration is the same as in the newest one: then that one
// is given back with unchanged set.
func (s *Store) Save(device, text, ext, firmware, note string, taken time.Time) (m Meta, unchanged bool, err error) {
	return s.save(device, text, Meta{Taken: taken.UTC(), Note: cleanNote(note), Ext: ext, Firmware: firmware})
}

// SaveScheduled is Save for the schedule: Prune may remove what it keeps.
func (s *Store) SaveScheduled(device, text, ext, firmware string, taken time.Time) (m Meta, unchanged bool, err error) {
	return s.save(device, text, Meta{Taken: taken.UTC(), Ext: ext, Firmware: firmware, Auto: true})
}

// Prune removes the oldest scheduled versions beyond the newest keep. What a person saved stays.
func (s *Store) Prune(device string, keep int) error {
	list, err := s.List(device)
	if err != nil {
		return err
	}
	n := 0
	for _, m := range list {
		if !m.Auto {
			continue
		}
		if n++; n > keep {
			if err := s.Remove(device, m.ID); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
	}
	return nil
}

func (s *Store) save(device, text string, m Meta) (_ Meta, unchanged bool, err error) {
	if !idRe.MatchString(device) {
		return Meta{}, false, ErrNotFound
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := Commands(text)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	m.Lines, m.Size, m.Hash = len(lines), len(text), hex.EncodeToString(sum[:])

	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.List(device)
	if err != nil {
		return Meta{}, false, err
	}
	if len(list) > 0 {
		last := list[0]
		if last.Hash == m.Hash {
			return last, true, nil
		}
		if _, before, err := s.Get(device, last.ID); err == nil {
			d := Diff(before, text)
			m.Added, m.Removed = d.Added, d.Removed
		}
	} else {
		m.Added = len(lines)
	}
	if m.ID, err = newID(m.Taken); err != nil {
		return Meta{}, false, err
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if _, err := z.Write([]byte(text)); err != nil {
		return Meta{}, false, err
	}
	if err := z.Close(); err != nil {
		return Meta{}, false, err
	}
	body, err := s.box.Seal(buf.String(), bind(device, m.ID))
	if err != nil {
		return Meta{}, false, err
	}
	if err := s.write(device, m, body); err != nil {
		return Meta{}, false, err
	}
	m.First = len(list) == 0
	return m, false, nil
}

func (s *Store) write(device string, m Meta, body string) error {
	p, err := s.path(device, m.ID)
	if err != nil {
		return err
	}
	head, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(append(head, '\n'), body...), 0o600); err != nil {
		return err
	}
	return safefile.Rename(tmp, p)
}

// Remove deletes a version. The counts of the one after it stay as they were: they tell what changed
// then.
func (s *Store) Remove(device, id string) error {
	p, err := s.path(device, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

// Forget drops every version of a removed device.
func (s *Store) Forget(device string) error {
	if !idRe.MatchString(device) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(filepath.Join(s.dir, device))
}

func newID(taken time.Time) (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return taken.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b), nil
}

func cleanNote(n string) string {
	n = strings.Join(strings.Fields(n), " ")
	if r := []rune(n); len(r) > 200 {
		n = string(r[:200])
	}
	return n
}
