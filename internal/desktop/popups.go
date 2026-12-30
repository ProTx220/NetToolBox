package desktop

import (
	"errors"
	"time"
)

// Popup is a notification of the system.
type Popup struct {
	Title, Text string
	Path        string // of the page that says more
}

type PopupOptions struct {
	Open func(path string) // one was clicked, or (with an empty path) the icon in the taskbar
	Quit func()            // chosen in the menu of the icon
}

// Popups shows notifications of the system: on Windows from an icon in the taskbar, which comes with the
// first one, on Linux through the notification service of the desktop.
type Popups struct {
	o PopupOptions
	popups
}

func NewPopups(o PopupOptions) *Popups { return &Popups{o: o} }

var errNoPopups = errors.New("this system shows no notifications")

const (
	onScreen = 15 * time.Second // a notification leaves the screen after some seconds
	overview = "/alerts"
)

// shown is what was shown and not clicked yet, the last one at the end.
type shown struct {
	path string
	at   time.Time
}

// aim says which page a click means. Windows does not say which notification was clicked: it is the one on
// the screen, and later, from the list of all of them, it may be any.
func aim(list []shown, now time.Time) string {
	if len(list) == 0 {
		return overview
	}
	last := list[len(list)-1]
	if now.Sub(last.at) < onScreen {
		return last.path
	}
	for _, s := range list {
		if s.path != last.path {
			return overview
		}
	}
	return last.path
}

// cut shortens a text to n units of UTF-16, which is how Windows counts, without halving a letter.
func cut(s string, n int) string {
	units, end := 0, 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > n {
			return s[:end] + "…"
		}
		if units += w; units <= n-1 {
			end = i + len(string(r))
		}
	}
	return s
}
