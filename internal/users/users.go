// Package users holds who may sign in to the server, what each of them may do, and their sessions.
// The desktop app has no accounts: whoever sits at the computer is its administrator.
package users

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

type Role string

const (
	Viewer   Role = "viewer"   // looks: state, traffic, clients, log, alerts
	Operator Role = "operator" // works on devices: settings, terminal, backups, firmware, jobs
	Admin    Role = "admin"    // and decides what is watched, by which rules, and who may sign in
)

// Rank orders the roles; an unknown one may do nothing.
func (r Role) Rank() int { return slices.Index([]Role{"", Viewer, Operator, Admin}, r) }

// User is what others may know of an account.
type User struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Role    Role      `json:"role"`
	Limited bool      `json:"limited"` // only the devices of Sites; never an administrator
	Sites   []string  `json:"sites,omitempty"`
	Off     bool      `json:"off"`
	Renew   bool      `json:"renew"` // has to choose a password before anything else
	TOTP    bool      `json:"totp"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen,omitzero"`
}

// Sees: whether the devices of a site are this user's business.
func (u User) Sees(site string) bool { return !u.Limited || slices.Contains(u.Sites, site) }

type account struct {
	User
	Hash     string   `json:"hash"`
	Secret   string   `json:"secret,omitempty"` // of the second factor, sealed
	Step     int64    `json:"step,omitempty"`   // the last one used: a code works once
	Recovery []string `json:"recovery,omitempty"`
}

type session struct {
	Key     string    `json:"key"` // hash of the cookie: the file does not let anyone in
	ID      string    `json:"id"`
	User    string    `json:"user"`
	Created time.Time `json:"created"`
	Used    time.Time `json:"used"`
	IP      string    `json:"ip"`
	Agent   string    `json:"agent"`

	done chan struct{} // closed when what the session may do has changed or it is over
}

const (
	idle   = 14 * 24 * time.Hour
	oldest = 90 * 24 * time.Hour
)

type Service struct {
	path string
	box  *secrets.Box
	now  func() time.Time

	mu       sync.Mutex
	accounts []*account
	sessions []*session
	keys     []*apiKey
	starting map[string]string // user -> secret of a second factor not confirmed yet
	tries    map[string]*try
}

type file struct {
	Users    []*account `json:"users"`
	Sessions []*session `json:"sessions"`
	Keys     []*apiKey  `json:"keys,omitempty"`
}

func Open(dataDir string, box *secrets.Box) (*Service, error) {
	s := &Service{path: filepath.Join(dataDir, "users.json"), box: box, now: time.Now, starting: map[string]string{}, tries: map[string]*try{}}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	var f file
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil { // starting without accounts would let anyone with the access token become administrator
		return nil, fmt.Errorf("users.json: %w", err)
	}
	s.accounts, s.sessions, s.keys = f.Users, f.Sessions, f.Keys
	for _, x := range s.sessions {
		x.done = make(chan struct{})
	}
	for _, k := range s.keys {
		s.start(k)
	}
	return s, nil
}

func (s *Service) save() error {
	b, err := json.MarshalIndent(file{s.accounts, s.sessions, s.keys}, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".tmp", b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(s.path+".tmp", s.path)
}

var (
	ErrNotFound = errors.New("no such user")
	ErrLogin    = errors.New("wrong name or password")
	ErrCode     = errors.New("wrong code")
	ErrNeedCode = errors.New("a code is needed")
	ErrLast     = errors.New("someone has to stay an administrator")
	ErrPassword = errors.New("wrong password")
)

func newID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (s *Service) byID(id string) *account {
	for _, a := range s.accounts {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (s *Service) byName(name string) *account {
	for _, a := range s.accounts {
		if strings.EqualFold(a.Name, strings.TrimSpace(name)) {
			return a
		}
	}
	return nil
}

func (a *account) public() User {
	u := a.User
	u.TOTP = a.Secret != ""
	u.Sites = slices.Clone(a.Sites)
	return u
}

// Empty: nobody can sign in yet, the first administrator has to be made.
func (s *Service) Empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.accounts) == 0
}

func (s *Service) List() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []User{}
	for _, a := range s.accounts {
		out = append(out, a.public())
	}
	slices.SortFunc(out, func(a, b User) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// Known gives the name of an account as it is written there, "" when there is none: what someone typed
// into the name field may be a password and must not get into a log.
func (s *Service) Known(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.byName(name); a != nil {
		return a.Name
	}
	return ""
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("write a name")
	}
	if len([]rune(name)) > 64 || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", errors.New("the name is too long or has characters that cannot be seen")
	}
	return name, nil
}

func cleanSites(u *User) error {
	if u.Role.Rank() < 1 {
		return errors.New("choose a role")
	}
	if u.Role == Admin {
		u.Limited = false
	}
	if !u.Limited {
		u.Sites = nil
		return nil
	}
	var out []string
	for _, x := range u.Sites {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return errors.New("choose at least one site")
	}
	u.Sites = out
	return nil
}

// Setup makes the first administrator; it works once.
func (s *Service) Setup(name, password string) (User, error) {
	return s.add(User{Name: name, Role: Admin}, password, true)
}

// Create adds an account. Its password is known to whoever made it, so it is changed at the first sign-in.
func (s *Service) Create(u User, password string) (User, error) {
	u.Renew = true
	return s.add(u, password, false)
}

func (s *Service) add(u User, password string, first bool) (User, error) {
	name, err := cleanName(u.Name)
	if err != nil {
		return User{}, err
	}
	if err := cleanSites(&u); err != nil {
		return User{}, err
	}
	if err := checkPassword(name, password); err != nil {
		return User{}, err
	}
	hash := hashPassword(password)
	s.mu.Lock()
	defer s.mu.Unlock()
	if first && len(s.accounts) > 0 {
		return User{}, errors.New("this server has an administrator already")
	}
	if s.byName(name) != nil {
		return User{}, errors.New("there is a user with this name already")
	}
	a := &account{User: User{ID: newID(8), Name: name, Role: u.Role, Limited: u.Limited, Sites: u.Sites, Renew: u.Renew, Created: s.now().UTC()}, Hash: hash}
	s.accounts = append(s.accounts, a)
	if err := s.save(); err != nil {
		s.accounts = s.accounts[:len(s.accounts)-1]
		return User{}, err
	}
	return a.public(), nil
}

func (s *Service) otherAdmin(id string) bool {
	return slices.ContainsFunc(s.accounts, func(a *account) bool { return a.ID != id && a.Role == Admin && !a.Off })
}

// Update changes the name, the role, the sites and whether the account works.
func (s *Service) Update(id string, u User) (User, error) {
	name, err := cleanName(u.Name)
	if err != nil {
		return User{}, err
	}
	if err := cleanSites(&u); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.byID(id)
	if a == nil {
		return User{}, ErrNotFound
	}
	if b := s.byName(name); b != nil && b != a {
		return User{}, errors.New("there is a user with this name already")
	}
	if (u.Role != Admin || u.Off) && !s.otherAdmin(id) {
		return User{}, ErrLast
	}
	a.Name, a.Role, a.Limited, a.Sites, a.Off = name, u.Role, u.Limited, u.Sites, u.Off
	if a.Off {
		s.end(func(x *session) bool { return x.User == id })
	} else {
		s.renew(id)
	}
	return a.public(), s.save()
}

func (s *Service) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID(id) == nil {
		return ErrNotFound
	}
	if !s.otherAdmin(id) {
		return ErrLast
	}
	s.accounts = slices.DeleteFunc(s.accounts, func(a *account) bool { return a.ID == id })
	s.end(func(x *session) bool { return x.User == id })
	return s.save()
}

// Reset gives an account a new password, which its owner has to change, and ends its sessions.
func (s *Service) Reset(id, password string) error {
	return s.setPassword(id, password, true, "")
}

// ChangePassword is done by the user; the session it is done in stays.
func (s *Service) ChangePassword(id, old, password, keep string) error {
	if err := s.Check(id, old); err != nil {
		return err
	}
	if old == password {
		return errors.New("choose another password than the one you have")
	}
	return s.setPassword(id, password, false, keep)
}

func (s *Service) setPassword(id, password string, renew bool, keep string) error {
	s.mu.Lock()
	a := s.byID(id)
	if a == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	name := a.Name
	s.mu.Unlock()
	if err := checkPassword(name, password); err != nil {
		return err
	}
	hash := hashPassword(password)
	s.mu.Lock()
	defer s.mu.Unlock()
	if a = s.byID(id); a == nil {
		return ErrNotFound
	}
	a.Hash, a.Renew = hash, renew
	s.end(func(x *session) bool { return x.User == id && x.ID != keep })
	return s.save()
}

// Check asks a signed-in user for the password again.
func (s *Service) Check(id, password string) error {
	s.mu.Lock()
	a := s.byID(id)
	if a == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	hash, key := a.Hash, "check|"+id
	err := s.mayTry(key, 5)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	ok := verifyPassword(hash, password)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tried(key, ok)
	if !ok {
		return ErrPassword
	}
	return nil
}

// Rescue lets the owner of the server in again: the account gets this password and is an administrator
// that can sign in without a code. Made when it does not exist.
func (s *Service) Rescue(name, password string) (User, error) {
	s.mu.Lock()
	a := s.byName(name)
	s.mu.Unlock()
	if a == nil {
		return s.add(User{Name: name, Role: Admin, Renew: true}, password, false)
	}
	if err := s.setPassword(a.ID, password, true, ""); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a.Role, a.Limited, a.Sites, a.Off = Admin, false, nil, false
	a.Secret, a.Recovery, a.Step = "", nil, 0
	return a.public(), s.save()
}

// Login gives the cookie of a new session. ErrNeedCode: name and password are right, ask for the code.
func (s *Service) Login(name, password, code, ip, agent string) (token string, u User, err error) {
	byAddress, byName := "in|"+ip+"|"+strings.ToLower(strings.TrimSpace(name)), "in|"+strings.ToLower(strings.TrimSpace(name))
	s.mu.Lock()
	if err = s.mayTry(byAddress, 5); err == nil {
		err = s.mayTry(byName, 50) // from many addresses
	}
	hash, id := noHash, ""
	if a := s.byName(name); a != nil && !a.Off {
		hash, id = a.Hash, a.ID
	}
	s.mu.Unlock()
	if err != nil {
		return "", User{}, err
	}
	ok := verifyPassword(hash, password) // as slow for a name that does not exist

	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.byID(id)
	if !ok || a == nil || a.Off || a.Hash != hash {
		s.tried(byAddress, false)
		s.tried(byName, false)
		return "", User{}, ErrLogin
	}
	if a.Secret != "" {
		if strings.TrimSpace(code) == "" {
			return "", User{}, ErrNeedCode
		}
		if !s.useCode(a, code) {
			s.tried(byAddress, false)
			s.tried(byName, false)
			return "", User{}, ErrCode
		}
	}
	s.tried(byAddress, true)
	s.tried(byName, true)
	now := s.now().UTC()
	s.end(func(x *session) bool { return s.stale(x, now) })
	token = newID(32)
	if r := []rune(agent); len(r) > 200 {
		agent = string(r[:200])
	}
	s.sessions = append(s.sessions, &session{Key: digest(token), ID: newID(8), User: id, Created: now, Used: now, IP: ip, Agent: agent, done: make(chan struct{})})
	a.Seen = now
	return token, a.public(), s.save()
}

func (s *Service) stale(x *session, now time.Time) bool {
	return now.Sub(x.Used) > idle || now.Sub(x.Created) > oldest
}

// Session tells whose cookie it is. done is closed when the rights change or the session ends.
func (s *Service) Session(token string) (id string, u User, done <-chan struct{}, ok bool) {
	if token == "" {
		return "", User{}, nil, false
	}
	key, now := digest(token), s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.sessions {
		if x.Key != key {
			continue
		}
		a := s.byID(x.User)
		if a == nil || a.Off || s.stale(x, now) {
			return "", User{}, nil, false
		}
		if now.Sub(x.Used) > 10*time.Minute { // not written at every request
			x.Used, a.Seen = now, now
			if err := s.save(); err != nil {
				log.Printf("users: %v", err)
			}
		}
		return x.ID, a.public(), x.done, true
	}
	return "", User{}, nil, false
}

// end drops sessions; renew breaks off what is open in them, so that it is opened anew with the new rights.
// Both are called with s.mu held.
func (s *Service) end(which func(*session) bool) {
	s.sessions = slices.DeleteFunc(s.sessions, func(x *session) bool {
		if !which(x) {
			return false
		}
		close(x.done)
		return true
	})
}

func (s *Service) renew(user string) {
	for _, x := range s.sessions {
		if x.User == user {
			close(x.done)
			x.done = make(chan struct{})
		}
	}
}

func (s *Service) Logout(token string) {
	key := digest(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.end(func(x *session) bool { return x.Key == key })
	if err := s.save(); err != nil {
		log.Printf("users: %v", err)
	}
}

type SessionView struct {
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Used    time.Time `json:"used"`
	IP      string    `json:"ip"`
	Agent   string    `json:"agent"`
	This    bool      `json:"this"`
}

func (s *Service) Sessions(user, this string) []SessionView {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []SessionView{}
	for _, x := range s.sessions {
		if x.User == user && !s.stale(x, now) {
			out = append(out, SessionView{x.ID, x.Created, x.Used, x.IP, x.Agent, x.ID == this})
		}
	}
	slices.SortFunc(out, func(a, b SessionView) int { return b.Used.Compare(a.Used) })
	return out
}

// EndOthers signs a user out everywhere but here.
func (s *Service) EndOthers(user, this string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.end(func(x *session) bool { return x.User == user && x.ID != this })
	return s.save()
}
