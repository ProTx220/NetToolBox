// Package secrets encrypts device passwords and keys at rest (AES-256-GCM).
//
// The master key lives outside the device list:
//   - NTB_MASTER_KEY (base64, 32 bytes), e.g. a Docker secret, wins when set;
//   - else <data>/master.key: on Windows protected with DPAPI for the current user (desktop),
//     elsewhere a file only the owner can read.
//
// Each ciphertext is bound to its device and field (additional data), so a value copied to
// another device or field does not decrypt.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const prefix = "v1:"

type Box struct {
	aead cipher.AEAD
}

// Open loads or creates the master key. protect = true wraps a new key with the OS user's
// credentials where the OS offers that (DPAPI on Windows).
func Open(dataDir string, protect bool) (*Box, error) {
	key, err := masterKey(dataDir, protect)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func (b *Box) Seal(plain, bind string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plain), []byte(bind))
	return prefix + base64.StdEncoding.EncodeToString(ct), nil
}

func (b *Box) Unseal(sealed, bind string) (string, error) {
	if !strings.HasPrefix(sealed, prefix) {
		return "", errors.New("secret: unknown format")
	}
	raw, err := base64.StdEncoding.DecodeString(sealed[len(prefix):])
	if err != nil || len(raw) < b.aead.NonceSize() {
		return "", errors.New("secret: damaged value")
	}
	n := b.aead.NonceSize()
	pt, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(bind))
	if err != nil {
		return "", errors.New("secret: cannot decrypt (different master key?)")
	}
	return string(pt), nil
}

func masterKey(dataDir string, protect bool) ([]byte, error) {
	if env := os.Getenv("NTB_MASTER_KEY"); env != "" {
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env))
		if err != nil || len(k) != 32 {
			return nil, errors.New("NTB_MASTER_KEY must be 32 bytes in base64")
		}
		return k, nil
	}

	path := filepath.Join(dataDir, "master.key")
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		return decodeKeyFile(strings.TrimSpace(string(b)))
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	content := "plain:" + base64.StdEncoding.EncodeToString(key)
	if protect && canProtect {
		wrapped, err := protectKey(key)
		if err != nil {
			return nil, fmt.Errorf("protect master key: %w", err)
		}
		content = "dpapi:" + base64.StdEncoding.EncodeToString(wrapped)
	}
	if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func decodeKeyFile(s string) ([]byte, error) {
	kind, b64, ok := strings.Cut(s, ":")
	if !ok {
		return nil, errors.New("master.key: unknown format")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, errors.New("master.key: damaged")
	}
	switch kind {
	case "plain":
	case "dpapi":
		if raw, err = unprotectKey(raw); err != nil {
			return nil, fmt.Errorf("master.key: %w (was it made by another Windows user?)", err)
		}
	default:
		return nil, errors.New("master.key: unknown format")
	}
	if len(raw) != 32 {
		return nil, errors.New("master.key: wrong length")
	}
	return raw, nil
}
