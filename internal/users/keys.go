package users

import (
	"cmp"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
)

// Metrics is the role of an API key that reads the measured values (/metrics) and nothing else. No user has it,
// and it has no rank, so whatever asks for a role refuses it.
const Metrics Role = "metrics"

// KeyPrefix begins every API key: that is how one is told from other tokens, and found where it leaked to.
const KeyPrefix = "ntb_"

// Key lets a program use the API. It belongs to the server and not to whoever made it, and is never an
// administrator: a key cannot make users or other keys.
type Key struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Start   string    `json:"start"` // its first characters, to tell which one it is
	Role    Role      `json:"role"`
	Limited bool      `json:"limited"`
	Sites   []string  `json:"sites,omitempty"`
	By      string    `json:"by"` // who made it, by the name they had
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires,omitzero"` // zero: never
	Used    time.Time `json:"used,omitzero"`    // to some ten minutes
	IP      string    `json:"ip,omitempty"`     // where from, then
}

// User is what the key may do, in the terms of an account.
func (k Key) User() User {
	return User{ID: "key:" + k.ID, Name: k.Name + " (API key)", Role: k.Role, Limited: k.Limited, Sites: k.Sites}
}

type apiKey struct {
	Key
	Hash string `json:"hash"` // the file does not let anyone in

	done chan struct{} // closed when the key is removed or has expired
	stop func()        // no need to wait for the expiry any more
}

var ErrNoKey = errors.New("no such API key")

func (k *apiKey) public() Key {
	out := k.Key
	out.Sites = slices.Clone(k.Sites)
	return out
}

func (k *apiKey) expired(now time.Time) bool { return !k.Expires.IsZero() && !now.Before(k.Expires) }

// start gives the key what it has only while the program runs.
func (s *Service) start(k *apiKey) {
	done := make(chan struct{})
	k.done, k.stop = done, func() { close(done) }
	if k.Expires.IsZero() {
		return
	}
	// Whatever is still open then, a terminal for one, ends with the key.
	t := time.AfterFunc(k.Expires.Sub(s.now()), func() { close(done) })
	k.stop = func() {
		if t.Stop() {
			close(done)
		}
	}
}

func (s *Service) Keys() []Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Key{}
	for _, k := range s.keys {
		out = append(out, k.public())
	}
	slices.SortFunc(out, func(a, b Key) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// AddKey makes a key for so many days (0: for good). The key itself is given only here.
func (s *Service) AddKey(k Key, days int, by string) (string, Key, error) {
	name, err := cleanName(k.Name)
	if err != nil {
		return "", Key{}, err
	}
	if days < 0 || days > 3650 {
		return "", Key{}, errors.New("a key can be valid for up to 3650 days")
	}
	// The sites are held to the same rules as those of a user.
	u := User{Role: k.Role, Limited: k.Limited, Sites: k.Sites}
	switch k.Role {
	case Viewer, Operator:
	case Metrics:
		u.Role = Viewer
	case Admin:
		return "", Key{}, errors.New("a key cannot be an administrator")
	}
	if err := cleanSites(&u); err != nil {
		return "", Key{}, err
	}
	secret := KeyPrefix + newID(20)
	now := s.now().UTC()
	n := &apiKey{Hash: digest(secret), Key: Key{ID: newID(8), Name: name, Start: secret[:len(KeyPrefix)+4], Role: k.Role,
		Limited: u.Limited, Sites: u.Sites, By: by, Created: now}}
	if days > 0 {
		n.Expires = now.AddDate(0, 0, days)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.keys, func(x *apiKey) bool { return strings.EqualFold(x.Name, name) }) {
		return "", Key{}, errors.New("there is a key with this name already")
	}
	s.keys = append(s.keys, n)
	if err := s.save(); err != nil {
		s.keys = s.keys[:len(s.keys)-1]
		return "", Key{}, err
	}
	s.start(n)
	return secret, n.public(), nil
}

// RemoveKey ends a key and whatever is open with it.
func (s *Service) RemoveKey(id string) (Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.keys, func(k *apiKey) bool { return k.ID == id })
	if i < 0 {
		return Key{}, ErrNoKey
	}
	k := s.keys[i]
	s.keys = slices.Delete(s.keys, i, i+1)
	k.stop() // even if it cannot be written down: whoever removes a key wants it to stop now
	return k.public(), s.save()
}

// ByKey tells what the holder of a key may do. done is closed when the key is removed or expires.
func (s *Service) ByKey(secret, ip string) (u User, done <-chan struct{}, ok bool) {
	if !strings.HasPrefix(secret, KeyPrefix) {
		return User{}, nil, false
	}
	hash, now := digest(secret), s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.keys {
		if k.Hash != hash {
			continue
		}
		if k.expired(now) {
			return User{}, nil, false
		}
		if now.Sub(k.Used) > 10*time.Minute { // not written at every request
			k.Used, k.IP = now, ip
			if err := s.save(); err != nil {
				log.Printf("users: %v", err)
			}
		}
		return k.public().User(), k.done, true
	}
	return User{}, nil, false
}
