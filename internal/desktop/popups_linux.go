//go:build linux

package desktop

import (
	"errors"
	"os/exec"
	"strings"
)

type popups struct{ bus busPopups }

// Show asks the desktop to show a notification. A click on it is noticed while the app has its window; without
// one, notify-send shows it.
func (p *Popups) Show(x Popup) error {
	err := p.bus.show(p.o, x)
	if err == nil {
		return nil
	}
	tool, missing := exec.LookPath("notify-send")
	if missing != nil {
		if errors.Is(err, errNoPopups) {
			return errors.New("no notifications here: install notify-send (libnotify)")
		}
		return err
	}
	out, err := exec.Command(tool, "--app-name=NetToolBox", "--icon=nettoolbox", "--", cut(x.Title, 200), unmarked.Replace(cut(x.Text, 1000))).CombinedOutput()
	if err != nil {
		return errors.New("notify-send: " + strings.TrimSpace(cut(string(out), 200)+" "+err.Error()))
	}
	return nil
}

func (p *Popups) Close() {}

// unmarked keeps a text from being read as markup.
var unmarked = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
