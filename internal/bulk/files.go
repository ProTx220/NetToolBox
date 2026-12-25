package bulk

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

// files are <data>/bulk/<job>/job and <data>/bulk/<job>/<device>.out, and the saved commands in
// <data>/bulk/commands. All of it is sealed: commands and what they print may hold passwords.
type files struct {
	dir string
	box *secrets.Box
	mu  *sync.Mutex // the saved commands
}

func newFiles(dataDir string, box *secrets.Box) files {
	return files{dir: filepath.Join(dataDir, "bulk"), box: box, mu: &sync.Mutex{}}
}

var idRe = regexp.MustCompile(`^[0-9A-Za-z]+(-[0-9A-Za-z]+)*$`)

func (f files) write(path, bind, plain string) error {
	sealed, err := f.box.Seal(plain, "bulk/"+bind)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", []byte(sealed), 0o600); err != nil {
		return err
	}
	return safefile.Rename(path+".tmp", path)
}

func (f files) read(path, bind string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return f.box.Unseal(string(b), "bulk/"+bind)
}

func (f files) save(j *Job) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return f.write(filepath.Join(f.dir, j.ID, "job"), j.ID, string(b))
}

// load gives the jobs, newest first; a damaged one hides only itself.
func (f files) load() []*Job {
	var jobs []*Job
	dirs, _ := os.ReadDir(f.dir)
	for _, d := range dirs {
		if !d.IsDir() || !idRe.MatchString(d.Name()) {
			continue
		}
		text, err := f.read(filepath.Join(f.dir, d.Name(), "job"), d.Name())
		j := &Job{}
		if err == nil {
			err = json.Unmarshal([]byte(text), j)
		}
		if err != nil || j.ID != d.Name() || len(j.Waves) == 0 || j.Wave >= len(j.Waves) {
			log.Printf("bulk job %s cannot be read: %v", d.Name(), err)
			continue
		}
		jobs = append(jobs, j)
	}
	slices.SortFunc(jobs, func(a, b *Job) int { return b.Created.Compare(a.Created) })
	return jobs
}

func (f files) saveOutput(job, device, text string) error {
	if !idRe.MatchString(device) {
		return ErrNotFound
	}
	return f.write(filepath.Join(f.dir, job, device+".out"), job+"/"+device, text)
}

func (f files) output(job, device string) (string, error) {
	if !idRe.MatchString(job) || !idRe.MatchString(device) {
		return "", ErrNotFound
	}
	text, err := f.read(filepath.Join(f.dir, job, device+".out"), job+"/"+device)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	}
	return text, err
}

func (f files) remove(job string) error {
	if !idRe.MatchString(job) {
		return ErrNotFound
	}
	return os.RemoveAll(filepath.Join(f.dir, job))
}

func (f files) readCommands() ([]Saved, error) {
	list := []Saved{}
	text, err := f.read(filepath.Join(f.dir, "commands"), "commands")
	if errors.Is(err, os.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	return list, json.Unmarshal([]byte(text), &list)
}

func (f files) commands() ([]Saved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readCommands()
}

func (f files) changeCommands(change func([]Saved) []Saved) ([]Saved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list, err := f.readCommands()
	if err != nil {
		return nil, err
	}
	list = change(list)
	slices.SortFunc(list, func(a, b Saved) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	b, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	return list, f.write(filepath.Join(f.dir, "commands"), "commands", string(b))
}
