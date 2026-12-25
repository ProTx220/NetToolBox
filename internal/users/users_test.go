package users

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nettoolbox/internal/secrets"
)

const pw, pw2 = "correct horse", "battery staple"

type rig struct {
	*Service
	t     *testing.T
	dir   string
	clock time.Time
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), clock: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}
	r.open()
	return r
}

func (r *rig) open() {
	r.t.Helper()
	box, err := secrets.Open(r.dir, false)
	r.must(err)
	r.Service, err = Open(r.dir, box)
	r.must(err)
	r.now = func() time.Time { return r.clock }
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) in(name, password, code string) string {
	r.t.Helper()
	token, _, err := r.Login(name, password, code, "10.0.0.1", "test")
	r.must(err)
	return token
}

func TestSignIn(t *testing.T) {
	r := newRig(t)
	if !r.Empty() {
		t.Fatal("not empty")
	}
	if _, err := r.Setup("Anna", "short"); err == nil {
		t.Error("a short password")
	}
	_, err := r.Setup("Anna", pw)
	r.must(err)
	if _, err := r.Setup("Eve", pw); err == nil {
		t.Fatal("a second first administrator")
	}
	token := r.in(" anna ", pw, "")
	if _, _, err := r.Login("Anna", pw2, "", "", ""); err != ErrLogin {
		t.Error(err)
	}
	if _, _, err := r.Login("Nobody", pw, "", "", ""); err != ErrLogin {
		t.Error(err)
	}
	r.open() // a restart signs nobody out
	_, u, done, ok := r.Session(token)
	if !ok || u.Name != "Anna" || u.Role != Admin {
		t.Fatalf("%+v %v", u, ok)
	}
	b, _ := os.ReadFile(filepath.Join(r.dir, "users.json"))
	if strings.Contains(string(b), token) || strings.Contains(string(b), pw) {
		t.Error("the file lets one in")
	}
	r.Logout(token)
	select {
	case <-done:
	default:
		t.Error("what was open stays open")
	}
	if _, _, _, ok := r.Session(token); ok {
		t.Error("signed out, and still in")
	}
	token = r.in("Anna", pw, "")
	r.clock = r.clock.Add(idle + time.Hour)
	if _, _, _, ok := r.Session(token); ok {
		t.Error("in after two weeks away")
	}
	os.WriteFile(filepath.Join(r.dir, "users.json"), []byte("{"), 0o600)
	if _, err := Open(r.dir, r.box); err == nil {
		t.Error("a damaged file is taken for no users")
	}
}

func TestRights(t *testing.T) {
	r := newRig(t)
	anna, _ := r.Setup("Anna", pw)
	if _, err := r.Create(User{Name: "ANNA", Role: Viewer}, pw); err == nil {
		t.Error("two of one name")
	}
	if _, err := r.Create(User{Name: "x", Role: "king"}, pw); err == nil {
		t.Error("an unknown role")
	}
	if _, err := r.Create(User{Name: "x", Role: Viewer, Limited: true}, pw); err == nil {
		t.Error("limited to nothing")
	}
	bob, err := r.Create(User{Name: "Bob", Role: Operator, Limited: true, Sites: []string{"Lviv"}}, pw)
	r.must(err)
	if !bob.Renew || !bob.Sees("Lviv") || bob.Sees("Office") || bob.Sees("") || !anna.Sees("") {
		t.Errorf("%+v", bob)
	}
	token := r.in("Bob", pw, "")
	id, _, done, _ := r.Session(token)
	r.must(r.ChangePassword(bob.ID, pw, pw2, id))
	if _, u, _, ok := r.Session(token); !ok || u.Renew {
		t.Error("the session the password was changed in")
	}
	if err := r.ChangePassword(bob.ID, pw, pw2, id); err != ErrPassword {
		t.Error(err)
	}
	// New rights count at once and break off what is open.
	bob.Role = Viewer
	_, err = r.Update(bob.ID, bob)
	r.must(err)
	select {
	case <-done:
	default:
		t.Error("an open terminal survives the role")
	}
	if _, u, _, ok := r.Session(token); !ok || u.Role != Viewer {
		t.Errorf("%+v %v", u, ok)
	}
	bob.Off = true
	_, err = r.Update(bob.ID, bob)
	r.must(err)
	if _, _, _, ok := r.Session(token); ok {
		t.Error("switched off, and still in")
	}
	if _, _, err := r.Login("Bob", pw2, "", "", ""); err != ErrLogin {
		t.Error(err)
	}
	// Someone has to stay.
	if err := r.Remove(anna.ID); err != ErrLast {
		t.Error(err)
	}
	anna.Role = Viewer
	if _, err := r.Update(anna.ID, anna); err != ErrLast {
		t.Error(err)
	}
	r.must(r.Remove(bob.ID))
}

func TestGuessing(t *testing.T) {
	r := newRig(t)
	r.Setup("Anna", pw)
	var wait *Wait
	for i := range 5 {
		if _, _, err := r.Login("Anna", "wrong wrong", "", "10.0.0.9", ""); err != ErrLogin {
			t.Fatal(i, err)
		}
	}
	if _, _, err := r.Login("Anna", pw, "", "10.0.0.9", ""); !errors.As(err, &wait) {
		t.Error("no pause:", err)
	}
	r.in("Anna", pw, "") // from elsewhere she still gets in
	r.clock = r.clock.Add(time.Minute)
	if _, _, err := r.Login("Anna", pw, "", "10.0.0.9", ""); err != nil {
		t.Error(err)
	}
	// Many at the same moment get no more tries than one after another.
	var wg sync.WaitGroup
	var mu sync.Mutex
	tried := 0
	for range 20 {
		wg.Go(func() {
			if _, _, err := r.Login("Anna", "wrong wrong", "", "10.0.0.8", ""); err == ErrLogin {
				mu.Lock()
				tried++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if tried != 5 {
		t.Errorf("%d tries", tried)
	}
}

func TestSecondFactor(t *testing.T) {
	// RFC 6238, appendix B, cut to 6 digits.
	key := []byte("12345678901234567890")
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 20000000000: "353130"} {
		if got := codeAt(key, at/stepSec); got != want {
			t.Errorf("%d: %s, want %s", at, got, want)
		}
	}
	r := newRig(t)
	anna, _ := r.Setup("Anna", pw)
	secret, uri, err := r.BeginTOTP(anna.ID)
	r.must(err)
	if !strings.Contains(uri, "otpauth://totp/NetToolBox:Anna?secret="+secret) {
		t.Error(uri)
	}
	raw, _ := b32.DecodeString(secret)
	code := func() string { return codeAt(raw, r.clock.Unix()/stepSec) }
	if _, err := r.ConfirmTOTP(anna.ID, "000000"); err == nil {
		t.Error("any code will do")
	}
	r.in("Anna", pw, "") // not on yet
	recovery, err := r.ConfirmTOTP(anna.ID, code())
	r.must(err)
	if len(recovery) != 8 {
		t.Fatal(recovery)
	}
	if _, _, err := r.Login("Anna", pw, "", "", ""); err != ErrNeedCode {
		t.Error(err)
	}
	if _, _, err := r.Login("Anna", pw, code(), "", ""); err != ErrCode {
		t.Error("a code used twice:", err)
	}
	r.clock = r.clock.Add(stepSec * time.Second)
	c := code()
	r.in("Anna", pw, c[:3]+" "+c[3:])
	r.in("Anna", pw, strings.ToUpper(recovery[0]))
	r.open()
	if _, _, err := r.Login("Anna", pw, recovery[0], "", ""); err != ErrCode {
		t.Error("a recovery code used twice:", err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.dir, "users.json")); strings.Contains(string(b), secret) {
		t.Error("the secret is not sealed")
	}
	// The way back in from the server's own command line.
	_, err = r.Rescue("anna", pw2)
	r.must(err)
	token := r.in("Anna", pw2, "")
	if _, u, _, _ := r.Session(token); !u.Renew || u.TOTP {
		t.Errorf("%+v", u)
	}
}
