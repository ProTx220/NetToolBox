package users

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The second factor: the 6 digits of an authenticator app (RFC 6238, SHA-1, 30 s, what all of them take).

const stepSec = 30

func codeAt(secret []byte, step int64) string {
	m := hmac.New(sha1.New, secret)
	binary.Write(m, binary.BigEndian, step)
	sum := m.Sum(nil)
	o := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[o:])&0x7fffffff%1_000_000)
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// matches gives the step a code is for; clocks may be half a minute apart. Steps up to after were used.
func matches(secret, code string, now time.Time, after int64) (int64, bool) {
	key, err := b32.DecodeString(secret)
	if err != nil || len(code) != 6 {
		return 0, false
	}
	at := now.Unix() / stepSec
	for step := at - 1; step <= at+1; step++ {
		if step > after && subtle.ConstantTimeCompare([]byte(codeAt(key, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func (s *Service) bind(id string) string { return "user/" + id + "/totp" }

func squeeze(code string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(code))
}

// useCode takes a code of the app or one of the recovery codes; neither works twice. Called with s.mu
// held; the caller saves.
func (s *Service) useCode(a *account, code string) bool {
	code = squeeze(code)
	secret, err := s.box.Unseal(a.Secret, s.bind(a.ID))
	if err == nil {
		if step, ok := matches(secret, code, s.now(), a.Step); ok {
			a.Step = step
			return true
		}
	}
	if i := slices.Index(a.Recovery, digest(code)); i >= 0 {
		a.Recovery = slices.Delete(a.Recovery, i, i+1)
		return true
	}
	return false
}

// BeginTOTP makes a secret for the authenticator app; it counts once Confirm has seen a code of it.
func (s *Service) BeginTOTP(id string) (secret, uri string, err error) {
	b := make([]byte, 20)
	rand.Read(b)
	secret = b32.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.byID(id)
	if a == nil {
		return "", "", ErrNotFound
	}
	if a.Secret != "" {
		return "", "", errors.New("the second factor is on already")
	}
	s.starting[id] = secret
	uri = "otpauth://totp/" + url.PathEscape("NetToolBox:"+a.Name) + "?secret=" + secret + "&issuer=NetToolBox"
	return secret, uri, nil
}

// ConfirmTOTP turns it on and gives the recovery codes, which are shown this once.
func (s *Service) ConfirmTOTP(id, code string) (recovery []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, secret := s.byID(id), s.starting[id]
	if a == nil {
		return nil, ErrNotFound
	}
	if secret == "" {
		return nil, errors.New("begin again: the server was restarted meanwhile")
	}
	step, ok := matches(secret, squeeze(code), s.now(), 0)
	if !ok {
		return nil, errors.New("this code does not fit; check the clock of the phone and take the next one")
	}
	sealed, err := s.box.Seal(secret, s.bind(id))
	if err != nil {
		return nil, err
	}
	a.Recovery = nil
	for range 8 {
		b := make([]byte, 10)
		rand.Read(b)
		c := strings.ToLower(b32.EncodeToString(b))
		recovery = append(recovery, c[:4]+"-"+c[4:8]+"-"+c[8:12]+"-"+c[12:])
		a.Recovery = append(a.Recovery, digest(c))
	}
	a.Secret, a.Step = sealed, step
	delete(s.starting, id)
	return recovery, s.save()
}

// EndTOTP turns the second factor off.
func (s *Service) EndTOTP(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.byID(id)
	if a == nil {
		return ErrNotFound
	}
	a.Secret, a.Recovery, a.Step = "", nil, 0
	return s.save()
}
