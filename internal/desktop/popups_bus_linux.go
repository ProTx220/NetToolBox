//go:build linux && desktop

package desktop

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
)

const (
	notices     = "org.freedesktop.Notifications"
	noticesPath = "/org/freedesktop/Notifications"
)

// windowRuns: GTK reads its events, so what the desktop says comes through.
var windowRuns atomic.Bool

// busPopups talks to the notification service of the desktop.
type busPopups struct {
	mu     sync.Mutex
	conn   ptr
	markup bool
	paths  map[uint64]string // of the ones shown
}

func (b *busPopups) show(o PopupOptions, x Popup) error {
	if !windowRuns.Load() {
		return errNoPopups
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == 0 {
		const session = 2
		if b.conn = gtk.bus(session, 0, 0); b.conn == 0 {
			return errors.New("the desktop has no session bus")
		}
		b.paths = map[uint64]string{}
		b.markup = strings.Contains(b.ask("GetCapabilities", ""), "'body-markup'")
		// It comes on the thread of the window.
		gtk.subscribe(b.conn, notices, notices, "ActionInvoked", noticesPath, "", 0,
			purego.NewCallback(func(_, _, _, _, _, values, _ ptr) ptr {
				p := gtk.variantPrint(values, true)
				defer gtk.free(p)
				id := number(text(p))
				b.mu.Lock()
				path, ours := b.paths[id]
				delete(b.paths, id)
				b.mu.Unlock()
				if ours {
					go o.Open(path)
				}
				return 0
			}), 0, 0)
	}
	body := cut(x.Text, 1000)
	if b.markup {
		body = unmarked.Replace(body)
	}
	id := number(b.ask("Notify", fmt.Sprintf("('NetToolBox', uint32 0, '%s', %s, %s, ['default', 'Open'], {'desktop-entry': <'%s'>}, int32 -1)",
		appID, quoted(cut(x.Title, 200)), quoted(body), appID)))
	if id == 0 {
		return errors.New("the desktop did not take the notification")
	}
	if len(b.paths) > 100 {
		clear(b.paths)
	}
	b.paths[id] = x.Path
	return nil
}

// ask calls the service and gives the answer as text; empty: there was none.
func (b *busPopups) ask(method, args string) string {
	in := ptr(0)
	if args != "" {
		if in = gtk.variantParse(0, args, 0, 0, 0); in == 0 {
			return ""
		}
	}
	r := gtk.call(b.conn, notices, noticesPath, notices, method, in, 0, 0, 5000, 0, 0)
	if r == 0 {
		return ""
	}
	defer gtk.variantUnref(r)
	p := gtk.variantPrint(r, true)
	defer gtk.free(p)
	return text(p)
}
