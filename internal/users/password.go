package users

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// Argon2id with what OWASP asks for at least; the numbers are kept with each hash, so they can grow.
const (
	hashMemory = 32 << 10 // KiB
	hashTime   = 2
	hashLen    = 32
)

// Each takes 32 MB for a moment: many sign-ins at once must not use up the memory.
var hashing = make(chan struct{}, 3)

func derive(password string, salt []byte, memory, time uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, time, memory, 1, hashLen)
}

func hashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	b := base64.RawStdEncoding
	return fmt.Sprintf("argon2id$%d$%d$%s$%s", hashMemory, hashTime, b.EncodeToString(salt), b.EncodeToString(derive(password, salt, hashMemory, hashTime)))
}

// noHash fits no password.
var noHash = fmt.Sprintf("argon2id$%d$%d$%s$%s", hashMemory, hashTime, strings.Repeat("A", 22), strings.Repeat("A", 43))

func verifyPassword(hash, password string) bool {
	f := strings.Split(hash, "$")
	if len(f) != 5 || f[0] != "argon2id" || len(password) > maxPassword {
		return false
	}
	var memory, time uint32
	if _, err := fmt.Sscan(f[1], &memory); err != nil {
		return false
	}
	if _, err := fmt.Sscan(f[2], &time); err != nil || time == 0 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(f[3])
	want, err2 := base64.RawStdEncoding.DecodeString(f[4])
	return err1 == nil && err2 == nil && subtle.ConstantTimeCompare(derive(password, salt, memory, time), want) == 1
}

const (
	minPassword = 10
	maxPassword = 256
)

func checkPassword(name, password string) error {
	switch n := len([]rune(password)); {
	case n < minPassword:
		return fmt.Errorf("a password has at least %d characters", minPassword)
	case len(password) > maxPassword:
		return errors.New("the password is too long")
	case strings.EqualFold(strings.TrimSpace(password), name) || strings.Count(password, password[:1]) == len(password):
		return errors.New("this password is too easy to guess")
	}
	return nil
}

// Wait: too many wrong answers, ask again later.
type Wait struct{ For time.Duration }

func (w *Wait) Error() string {
	n := int(w.For.Seconds()) + 1
	if n > 90 {
		return fmt.Sprintf("too many wrong tries; try again in %d minutes", (n+59)/60)
	}
	return fmt.Sprintf("too many wrong tries; try again in %d seconds", n)
}

type try struct {
	wrong int
	last  time.Time
	until time.Time
}

const forgetAfter = time.Hour

// mayTry refuses while a pause is on; after so many wrong answers each next one doubles it, up to
// 5 minutes. A try counts as wrong from its beginning, or many at the same moment would get through.
// Called with s.mu held.
func (s *Service) mayTry(key string, free int) error {
	now := s.now()
	if len(s.tries) > 5000 {
		for k, t := range s.tries {
			if now.Sub(t.last) > forgetAfter {
				delete(s.tries, k)
			}
		}
	}
	t := s.tries[key]
	if t == nil || now.Sub(t.last) > forgetAfter {
		t = &try{}
		s.tries[key] = t
	}
	if now.Before(t.until) {
		return &Wait{t.until.Sub(now)}
	}
	t.wrong++
	t.last = now
	if over := t.wrong - free; over >= 0 {
		t.until = now.Add(min(time.Duration(5)*time.Second<<min(over, 10), 5*time.Minute))
	}
	return nil
}

func (s *Service) tried(key string, ok bool) {
	if ok {
		delete(s.tries, key)
	}
}
