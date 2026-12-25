package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTripAndBinding(t *testing.T) {
	dir := t.TempDir()
	b, err := Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Seal("admin01", "dev1/password")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "admin01") {
		t.Fatal("plain text in sealed value")
	}
	if got, err := b.Unseal(s, "dev1/password"); err != nil || got != "admin01" {
		t.Fatalf("unseal = %q, %v", got, err)
	}
	if _, err := b.Unseal(s, "dev2/password"); err == nil {
		t.Fatal("value moved to another device must not decrypt")
	}

	// Same key after a restart.
	b2, err := Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b2.Unseal(s, "dev1/password"); err != nil || got != "admin01" {
		t.Fatalf("after reopen: %q, %v", got, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "master.key"))
	if canProtect && !strings.HasPrefix(string(raw), "dpapi:") {
		t.Fatalf("key file not protected: %.10s", raw)
	}
}

func TestEnvKey(t *testing.T) {
	t.Setenv("NTB_MASTER_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=") // 32 bytes
	dir := t.TempDir()
	if _, err := Open(dir, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "master.key")); err == nil {
		t.Fatal("no key file expected when NTB_MASTER_KEY is set")
	}
}
