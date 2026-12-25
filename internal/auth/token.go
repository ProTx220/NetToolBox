// Package auth holds the access token that guards the API until real user accounts arrive (stage 3).
//
// Desktop: a new random token per run; the app window is opened with it and gets a session cookie.
// Server: NTB_TOKEN, or a token generated once and kept in <data>/access-token.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func TokenFile(dataDir string) string { return filepath.Join(dataDir, "access-token") }

// ServerToken returns the token from env, else the saved one, else a new saved one (created = true).
func ServerToken(dataDir, env string) (token string, created bool, err error) {
	if env != "" {
		return env, false, nil
	}
	path := TokenFile(dataDir)
	b, err := os.ReadFile(path)
	if err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, false, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	t, err := NewToken()
	if err != nil {
		return "", false, err
	}
	if err := os.WriteFile(path, []byte(t+"\n"), 0o600); err != nil {
		return "", false, err
	}
	return t, true, nil
}

// Equal compares tokens in constant time.
func Equal(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
