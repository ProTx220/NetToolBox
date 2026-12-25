package safefile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRename(t *testing.T) {
	d := t.TempDir()
	from, to := filepath.Join(d, "a.tmp"), filepath.Join(d, "a")
	os.WriteFile(to, []byte("old"), 0o600)
	os.WriteFile(from, []byte("new"), 0o600)
	f, err := os.Open(to) // on Windows an open file cannot be replaced
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { f.Close() })
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != "new" {
		t.Errorf("%q", b)
	}
	begun := time.Now()
	if Rename(filepath.Join(d, "none"), to) == nil || time.Since(begun) > 50*time.Millisecond {
		t.Error("a missing file is not worth waiting for")
	}
}
