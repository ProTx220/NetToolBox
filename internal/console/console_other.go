//go:build !windows

package console

import "os"

// Attach tells whether what is printed can be seen: a program started from the menu has no terminal.
func Attach() bool {
	st, err := os.Stderr.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(st, null)
}
