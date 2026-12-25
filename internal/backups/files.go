package backups

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

var ErrNotFound = errors.New("no such backup")

// File is a kept backup file as the list shows it.
type File struct {
	ID        string    `json:"id"`
	Taken     time.Time `json:"taken"`
	Name      string    `json:"name"` // to download it under
	Firmware  string    `json:"firmware,omitempty"`
	Size      int       `json:"size"`
	SHA256    string    `json:"sha256"`
	Encrypted bool      `json:"encrypted,omitempty"` // by the device, with the password set then
	Copy      string    `json:"copy,omitempty"`      // the copy in the folder outside
}

// files are <data>/backups/<device>/<id>.bak: the first line is the File in clear, for the list; the
// second one is the backup and the third one its password, both sealed, because a backup holds every
// password of the device.
type files struct {
	dir string
	box *secrets.Box
	// left is told of a copy that could not be deleted, because the folder outside is away.
	left func(path string)

	mu     sync.Mutex
	loaded bool
	index  map[string][]File // newest first
}

const fileExt = ".bak"

var idRe = regexp.MustCompile(`^[0-9A-Za-z]+(-[0-9A-Za-z]+)*$`)

func bind(device, id, what string) string { return "backup/" + device + "/" + id + "/" + what }

func (f *files) path(device, id string) string { return filepath.Join(f.dir, device, id+fileExt) }

// load reads the heads of all files once; from then on the index is kept in memory.
func (f *files) load() {
	if f.loaded {
		return
	}
	f.loaded, f.index = true, map[string][]File{}
	devices, _ := os.ReadDir(f.dir)
	for _, d := range devices {
		if !d.IsDir() || !idRe.MatchString(d.Name()) {
			continue
		}
		entries, _ := os.ReadDir(filepath.Join(f.dir, d.Name()))
		var list []File
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name(), fileExt)
			if !ok {
				continue
			}
			if m, err := head(f.path(d.Name(), id)); err == nil && m.ID == id {
				list = append(list, m) // a damaged file hides only itself
			}
		}
		slices.SortFunc(list, func(a, b File) int { return b.Taken.Compare(a.Taken) })
		if len(list) > 0 {
			f.index[d.Name()] = list
		}
	}
}

func head(path string) (File, error) {
	var m File
	r, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer r.Close()
	line, err := bufio.NewReader(r).ReadBytes('\n')
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(line, &m)
}

func (f *files) list(device string) []File {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	return slices.Clone(f.index[device])
}

func (f *files) find(device, id string) int {
	f.load()
	return slices.IndexFunc(f.index[device], func(m File) bool { return m.ID == id })
}

func (f *files) get(device, id string) (m File, data []byte, password string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.find(device, id)
	if i < 0 {
		return m, nil, "", ErrNotFound
	}
	m = f.index[device][i]
	b, err := os.ReadFile(f.path(device, id))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil, "", ErrNotFound
	}
	if err != nil {
		return m, nil, "", err
	}
	parts := bytes.Split(b, []byte("\n"))
	if len(parts) < 3 {
		return m, nil, "", errors.New("the backup file is damaged")
	}
	plain, err := f.box.Unseal(string(parts[1]), bind(device, id, "file"))
	if err != nil {
		return m, nil, "", err
	}
	if len(parts[2]) > 0 {
		if password, err = f.box.Unseal(string(parts[2]), bind(device, id, "password")); err != nil {
			return m, nil, "", err
		}
	}
	return m, []byte(plain), password, nil
}

func (f *files) save(device string, m File, data []byte, password string) (File, error) {
	if !idRe.MatchString(device) {
		return m, ErrNotFound
	}
	r := make([]byte, 3)
	rand.Read(r)
	m.ID = m.Taken.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(r)
	sum := sha256.Sum256(data)
	m.Size, m.SHA256, m.Encrypted = len(data), hex.EncodeToString(sum[:]), password != ""
	body, err := f.box.Seal(string(data), bind(device, m.ID, "file"))
	if err != nil {
		return m, err
	}
	pass := ""
	if password != "" {
		if pass, err = f.box.Seal(password, bind(device, m.ID, "password")); err != nil {
			return m, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	if err := f.write(device, m, body+"\n"+pass+"\n"); err != nil {
		return m, err
	}
	f.index[device] = append([]File{m}, f.index[device]...)
	return m, nil
}

func (f *files) write(device string, m File, rest string) error {
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	p := f.path(device, m.ID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(p+".tmp", []byte(string(line)+"\n"+rest), 0o600); err != nil {
		return err
	}
	return safefile.Rename(p+".tmp", p)
}

// setCopy notes where the copy outside is.
func (f *files) setCopy(device, id, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.find(device, id)
	if i < 0 {
		return ErrNotFound
	}
	b, err := os.ReadFile(f.path(device, id))
	if err != nil {
		return err
	}
	_, rest, _ := strings.Cut(string(b), "\n")
	m := f.index[device][i]
	m.Copy = path
	if err := f.write(device, m, rest); err != nil {
		return err
	}
	f.index[device][i] = m
	return nil
}

// remove deletes a backup and its copy outside.
func (f *files) remove(device, id string) error {
	outside, err := f.removeHere(device, id)
	if err == nil && outside != "" && !dropCopy(outside) {
		f.left(outside) // with f.mu free: the service has a lock of its own
	}
	return err
}

func (f *files) removeHere(device, id string) (outside string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.find(device, id)
	if i < 0 {
		return "", ErrNotFound
	}
	if err := os.Remove(f.path(device, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	outside = f.index[device][i].Copy
	f.index[device] = slices.Delete(slices.Clone(f.index[device]), i, i+1)
	return outside, nil
}

// dropCopy deletes a copy outside; false: its folder cannot be reached now. One that is gone already is fine.
func dropCopy(path string) bool {
	err := os.Remove(path)
	if err == nil {
		return true
	}
	_, away := os.Stat(filepath.Dir(filepath.Dir(path)))
	return away == nil && errors.Is(err, os.ErrNotExist)
}

func (f *files) prune(device string, keep int) error {
	list := f.list(device)
	for _, m := range list[min(keep, len(list)):] {
		if err := f.remove(device, m.ID); err != nil {
			return err
		}
	}
	return nil
}

// forget drops the backups of a removed device; copies outside stay.
func (f *files) forget(device string) error {
	if !idRe.MatchString(device) {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	delete(f.index, device)
	return os.RemoveAll(filepath.Join(f.dir, device))
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N}_.-]+`)

func cleanName(s string) string {
	s = strings.Trim(unsafeName.ReplaceAllString(s, "-"), "-.")
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	return s
}

// FileName: "RUTX11_Office_2026-12-01_1430.tar.gz"
func FileName(model, name string, when time.Time, ext string) string {
	var parts []string
	m, n := cleanName(model), cleanName(name)
	if m != "" {
		parts = append(parts, m)
	}
	if n != "" && !strings.EqualFold(n, m) {
		parts = append(parts, n)
	}
	if len(parts) == 0 {
		parts = append(parts, "backup")
	}
	return strings.Join(append(parts, when.Format("2006-01-02_1504")), "_") + ext
}
