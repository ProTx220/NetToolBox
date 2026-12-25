// Package instance makes sure that only one NetToolBox uses a data folder: two of them would overwrite
// each other's device list. A second start of the desktop app brings the running one to the front.
//
// The lock belongs to the process, so it is gone after a crash too.
package instance

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"nettoolbox/internal/safefile"
)

// Info is what a running instance tells others (instance.json, readable by its user only).
type Info struct {
	PID  int    `json:"pid"`
	Mode string `json:"mode"` // desktop | server
	// Desktop: POST this URL with the token to bring the app to the front. The token can do nothing else.
	ShowURL   string `json:"showUrl,omitempty"`
	ShowToken string `json:"showToken,omitempty"`
}

// InUse: another instance has the folder.
type InUse struct {
	Dir  string
	Info Info // PID 0 when it did not say who it is
}

func (e *InUse) Error() string {
	who := "another NetToolBox"
	if e.Info.PID != 0 {
		who = fmt.Sprintf("another NetToolBox (%s, process %d)", e.Info.Mode, e.Info.PID)
	}
	return fmt.Sprintf("the data folder %s is used by %s", e.Dir, who)
}

var errHeld = errors.New("locked")

type Lock struct {
	file *os.File
	info string
}

func infoFile(dir string) string { return filepath.Join(dir, "instance.json") }

// Acquire takes the folder, or returns *InUse.
func Acquire(dir string) (*Lock, error) {
	f, err := os.OpenFile(filepath.Join(dir, "nettoolbox.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	switch err := lockFile(f); {
	case errors.Is(err, errHeld):
		f.Close()
		e := &InUse{Dir: dir}
		// It may be starting right now and not have written its file yet.
		for range 20 {
			if b, err := os.ReadFile(infoFile(dir)); err == nil && json.Unmarshal(b, &e.Info) == nil && e.Info.PID != 0 {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return nil, e
	case err != nil:
		// Some network file systems have no locks: better without one than not at all.
		log.Printf("cannot lock %s (%v): make sure that only one NetToolBox uses it", dir, err)
	}
	os.Remove(infoFile(dir)) // left by a crash
	return &Lock{file: f, info: infoFile(dir)}, nil
}

// Publish tells later starts how to reach this one.
func (l *Lock) Publish(i Info) error {
	i.PID = os.Getpid()
	b, err := json.Marshal(i)
	if err != nil {
		return err
	}
	tmp := l.info + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(tmp, l.info)
}

func (l *Lock) Release() {
	os.Remove(l.info)
	l.file.Close() // also unlocks
}

// Show brings the running desktop app to the front.
func (i Info) Show() error {
	if i.ShowURL == "" {
		return errors.New("it has no window")
	}
	allowForeground(i.PID)
	req, err := http.NewRequest(http.MethodPost, i.ShowURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Show-Token", i.ShowToken)
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("it answered %s", resp.Status)
	}
	return nil
}
