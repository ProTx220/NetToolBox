package snapshots

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

var (
	ErrNotFound = errors.New("no such snapshot")
	errDamaged  = errors.New("the snapshot file is damaged")
)

// Files are <data>/snapshots/<device>/<id>.snap: the first line is the Meta in clear, for the list; the
// second one is the configuration, compressed and encrypted, because it holds passwords and keys.
type fileStore struct {
	mu  sync.RWMutex // Windows cannot replace a file that is open
	dir string
	box *secrets.Box
}

const ext = ".snap"

var idRe = regexp.MustCompile(`^[0-9A-Za-z]+(-[0-9A-Za-z]+)*$`)

func newID(taken time.Time) (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return taken.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b), nil
}

func (f *fileStore) path(device, id string) (string, error) {
	if !idRe.MatchString(device) || !idRe.MatchString(id) {
		return "", ErrNotFound
	}
	return filepath.Join(f.dir, device, id+ext), nil
}

func bind(device, id string) string { return "snapshot/" + device + "/" + id }

// list: newest first.
func (f *fileStore) list(device string) ([]Meta, error) {
	out := []Meta{}
	if !idRe.MatchString(device) {
		return out, nil
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	files, err := os.ReadDir(filepath.Join(f.dir, device))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range files {
		id, ok := strings.CutSuffix(e.Name(), ext)
		if !ok {
			continue
		}
		m, err := f.head(device, id)
		if err != nil {
			continue // not ours, or damaged: the others are still good
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Taken.After(out[j].Taken) })
	return out, nil
}

// head reads only the first line.
func (f *fileStore) head(device, id string) (Meta, error) {
	var m Meta
	p, err := f.path(device, id)
	if err != nil {
		return m, err
	}
	r, err := os.Open(p)
	if err != nil {
		return m, err
	}
	defer r.Close()
	line, err := bufio.NewReader(r).ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &m) != nil || m.ID != id {
		return m, errDamaged
	}
	return m, nil
}

func (f *fileStore) read(device, id string) (Meta, string, error) {
	var m Meta
	p, err := f.path(device, id)
	if err != nil {
		return m, "", err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return m, "", ErrNotFound
	}
	if err != nil {
		return m, "", err
	}
	head, body, ok := bytes.Cut(b, []byte("\n"))
	if !ok || json.Unmarshal(head, &m) != nil || m.ID != id {
		return m, "", errDamaged
	}
	return m, strings.TrimSpace(string(body)), nil
}

func (f *fileStore) load(device, id string) (*Snapshot, error) {
	f.mu.RLock()
	m, body, err := f.read(device, id)
	f.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	zipped, err := f.box.Unseal(body, bind(device, id))
	if err != nil {
		return nil, fmt.Errorf("the snapshot cannot be opened: %w", err)
	}
	r, err := gzip.NewReader(strings.NewReader(zipped))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	s := &Snapshot{}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, err
	}
	s.Meta = m // the note may have changed since
	return s, nil
}

func (f *fileStore) save(device string, s *Snapshot) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if _, err := z.Write(b); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	body, err := f.box.Seal(buf.String(), bind(device, s.Meta.ID))
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.write(device, s.Meta, body)
}

func (f *fileStore) write(device string, m Meta, body string) error {
	p, err := f.path(device, m.ID)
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

func (f *fileStore) setNote(device, id, note string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, body, err := f.read(device, id)
	if err != nil {
		return err
	}
	m.Note = note
	return f.write(device, m, body)
}

func (f *fileStore) remove(device, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.path(device, id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

func (f *fileStore) removeAll(device string) error {
	if !idRe.MatchString(device) {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return os.RemoveAll(filepath.Join(f.dir, device))
}
