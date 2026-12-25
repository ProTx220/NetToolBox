// Package desktop shows the web UI as a desktop app: a native window on the system WebView
// (Windows: WebView2, Linux: WebKitGTK), or the web browser where there is none.
package desktop

import (
	"errors"
	"os/exec"
	"runtime"
)

// ErrNoWindow: this build or system cannot open an app window; the caller falls back to the browser.
var ErrNoWindow = errors.New("no app window")

type WindowOptions struct {
	Title   string
	URL     string
	DataDir string // WebView profile (cookies, cache)
	Width   int
	Height  int
	Quit    <-chan struct{} // closes the window ("Quit" in the UI)
	Show    <-chan struct{} // brings the window to the front (the app was started again)
}

// OpenBrowser opens url in an app-style window of an installed Chromium browser when there is one
// (no tabs or address bar), else in the default browser.
func OpenBrowser(url string) error {
	for _, b := range appBrowsers() {
		if p, err := exec.LookPath(b); err == nil {
			if exec.Command(p, "--app="+url, "--new-window").Start() == nil {
				return nil
			}
		}
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}

func appBrowsers() []string {
	if runtime.GOOS == "windows" {
		return nil // WebView2 is the app window there; the browser is only a fallback
	}
	return []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge", "brave-browser"}
}
