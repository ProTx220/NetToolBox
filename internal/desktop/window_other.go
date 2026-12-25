//go:build !windows && !(linux && desktop)

package desktop

// Linux: the window needs WebKitGTK (a system library) and glibc, so it is in the build with the tag "desktop".
// The plain static binary, for servers and Docker, uses the browser instead.
func RunWindow(o WindowOptions) error { return ErrNoWindow }

// Alert: the error is in the terminal or in the session's log.
func Alert(title, text string) {}
