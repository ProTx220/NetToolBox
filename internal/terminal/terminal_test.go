package terminal

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/terminal/sshtest"
)

func start(t *testing.T, srv *sshtest.Server) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go srv.Serve(ln)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	return host, p
}

// readUntil reads the shell's output until want shows up.
func readUntil(t *testing.T, s *Session, want string) string {
	t.Helper()
	var got bytes.Buffer
	buf := make([]byte, 512)
	deadline := time.After(5 * time.Second)
	for !strings.Contains(got.String(), want) {
		res := make(chan int, 1)
		go func() {
			n, _ := s.Read(buf)
			res <- n
		}()
		select {
		case n := <-res:
			if n == 0 {
				t.Fatalf("output ended before %q:\n%s", want, got.String())
			}
			got.Write(buf[:n])
		case <-deadline:
			t.Fatalf("no %q in:\n%s", want, got.String())
		}
	}
	return got.String()
}

func TestSession(t *testing.T) {
	srv := &sshtest.Server{User: "root", Password: "admin01", Key: sshtest.NewKey(), Hostname: "mock"}
	host, port := start(t, srv)
	keys := NewKeys(filepath.Join(t.TempDir(), "known_hosts"))
	ctx := context.Background()

	s, err := Dial(ctx, keys, Options{Host: host, Port: port, User: "root", Password: "admin01", Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Seen.New || !strings.HasPrefix(s.Seen.Fingerprint, "SHA256:") {
		t.Errorf("first connection: %+v", s.Seen)
	}
	readUntil(t, s, "# ")
	if c, r := srv.TermSize(); c != 100 || r != 30 {
		t.Errorf("terminal %dx%d", c, r)
	}
	s.Resize(120, 40)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if c, _ := srv.TermSize(); c == 120 { // the test server takes sizes and input side by side
			break
		}
	}
	s.Write([]byte("stty size\r"))
	readUntil(t, s, "40 120")
	s.Write([]byte("exit\r"))
	go func() { // what the shell prints last has to be read, or it waits for a reader
		buf := make([]byte, 512)
		for {
			if _, err := s.Read(buf); err != nil {
				return
			}
		}
	}()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the shell did not end")
	}
	if s.Ended() != "" {
		t.Errorf("ended: %q", s.Ended())
	}

	// The second time the key is known.
	s, err = Dial(ctx, keys, Options{Host: host, Port: port, User: "root", Password: "admin01"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Seen.New {
		t.Error("the key was taken as new twice")
	}
	s.Close()

	if _, err := Dial(ctx, keys, Options{Host: host, Port: port, User: "root", Password: "nope"}); !errors.Is(err, ErrAuth) {
		t.Errorf("wrong password: %v", err)
	}
}

func TestKeyChanged(t *testing.T) {
	srv := &sshtest.Server{User: "root", Password: "pw", Key: sshtest.NewKey(), Hostname: "mock"}
	host, port := start(t, srv)
	path := filepath.Join(t.TempDir(), "known_hosts")
	// Another device's line stays when this one's key is forgotten.
	os.WriteFile(path, []byte("[10.0.0.9]:2222 "+strings.TrimSpace(string(mustLine(t)))+"\n"), 0o600)
	keys := NewKeys(path)
	o := Options{Host: host, Port: port, User: "root", Password: "pw"}
	s, err := Dial(context.Background(), keys, o)
	if err != nil {
		t.Fatal(err)
	}
	first := s.Seen.Fingerprint
	s.Close()

	srv.SetKey(sshtest.NewKey()) // the device was reset
	_, err = Dial(context.Background(), keys, o)
	var kc *KeyChangedError
	if !errors.As(err, &kc) || kc.Old != first || kc.New == first {
		t.Fatalf("changed key: %v", err)
	}

	if err := keys.Forget(host, port); err != nil {
		t.Fatal(err)
	}
	s, err = Dial(context.Background(), keys, o)
	if err != nil || !s.Seen.New {
		t.Fatalf("after forgetting: %v %+v", err, s)
	}
	s.Close()
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "[10.0.0.9]:2222") || strings.Count(string(b), "\n") != 2 {
		t.Errorf("known_hosts:\n%s", b)
	}
}

func mustLine(t *testing.T) string {
	t.Helper()
	return "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
}

func TestNoAnswer(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	_, err := Dial(context.Background(), NewKeys(filepath.Join(t.TempDir(), "k")), Options{Host: "127.0.0.1", Port: port, User: "root", Password: "x"})
	if err == nil || !strings.Contains(err.Error(), "No SSH answer") {
		t.Errorf("%v", err)
	}
}

func TestExec(t *testing.T) {
	srv := &sshtest.Server{User: "root", Password: "admin01", Key: sshtest.NewKey(), Hostname: "mock"}
	slow := make(chan struct{})
	defer close(slow)
	srv.Exec = func(cmd string) (string, int) {
		switch cmd {
		case "slow":
			<-slow
		case "bad":
			return "no\r\nway\n", 3
		case "long":
			return strings.Repeat("x", 200<<10), 0
		}
		return "ran " + cmd, 0
	}
	host, port := start(t, srv)
	keys := NewKeys(filepath.Join(t.TempDir(), "known_hosts"))
	o := Options{Host: host, Port: port, User: "root", Password: "admin01"}
	run := func(d time.Duration, cmd string) (string, int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		return Exec(ctx, keys, o, cmd)
	}
	if out, code, err := run(5*time.Second, "one\ntwo"); out != "ran one\ntwo" || code != 0 || err != nil {
		t.Errorf("%q %d %v", out, code, err)
	}
	if out, code, err := run(5*time.Second, "bad"); out != "no\nway\n" || code != 3 || err != nil {
		t.Errorf("%q %d %v", out, code, err)
	}
	if out, _, err := run(5*time.Second, "long"); err != nil || len(out) > 70<<10 || !strings.HasSuffix(out, "not kept)") {
		t.Errorf("%d bytes, %v", len(out), err)
	}
	if _, _, err := run(300*time.Millisecond, "slow"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("slow: %v", err)
	}
	srv.SetKey(sshtest.NewKey())
	var kc *KeyChangedError
	if _, _, err := run(5*time.Second, "one"); !errors.As(err, &kc) {
		t.Errorf("another key: %v", err)
	}
}
