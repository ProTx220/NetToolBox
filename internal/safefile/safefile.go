// Package safefile puts a finished file in the place of an old one.
package safefile

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"time"
)

// Rename is os.Rename that tries again for up to a second when Windows refuses: a virus scanner or the
// search indexer holds a new file open for a moment, and what was to be saved would be lost.
func Rename(from, to string) error {
	err := os.Rename(from, to)
	for wait := 5 * time.Millisecond; err != nil && busy(err) && wait < 700*time.Millisecond; wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}

func busy(err error) bool {
	return runtime.GOOS == "windows" && (errors.Is(err, fs.ErrPermission) || sharing(err))
}
