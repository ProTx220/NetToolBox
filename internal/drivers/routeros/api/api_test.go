package api

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWordLengths(t *testing.T) {
	// Every length class, at its edges.
	for _, n := range []int{0, 1, 0x7F, 0x80, 0x3FFF, 0x4000, 0x1FFFFF, 0x200000, 0x10000000 - 1} {
		if n > 1<<21 && testing.Short() {
			continue
		}
		var b bytes.Buffer
		w := bufio.NewWriter(&b)
		writeLen(w, n)
		w.Flush()
		want := map[bool]int{}[false]
		switch {
		case n < 0x80:
			want = 1
		case n < 0x4000:
			want = 2
		case n < 0x200000:
			want = 3
		default:
			want = 4
		}
		if b.Len() != want {
			t.Errorf("length %d takes %d bytes, want %d", n, b.Len(), want)
		}
		got, err := readLen(bufio.NewReader(&b))
		if err != nil || got != n {
			t.Errorf("length %d read back as %d (%v)", n, got, err)
		}
	}
	var b bytes.Buffer
	w := bufio.NewWriter(&b)
	writeLen(w, 0x10000000)
	w.Flush()
	if b.Bytes()[0] != 0xF0 || b.Len() != 5 {
		t.Errorf("long length written as % x", b.Bytes())
	}
	if _, err := readLen(bufio.NewReader(bytes.NewReader([]byte{0xF8}))); err == nil {
		t.Error("a reserved length byte was taken")
	}
}

func TestSentence(t *testing.T) {
	var b bytes.Buffer
	w := bufio.NewWriter(&b)
	long := strings.Repeat("x", 300)
	if err := WriteSentence(w, []string{"!re", "=comment=a=b", "=name=" + long, ".tag=7"}); err != nil {
		t.Fatal(err)
	}
	ws, err := ReadSentence(bufio.NewReader(&b))
	if err != nil {
		t.Fatal(err)
	}
	s := Parse(ws)
	if s.Type != "!re" || s.Tag != "7" || s.Attrs["comment"] != "a=b" || s.Attrs["name"] != long {
		t.Errorf("parsed %+v", s)
	}
	if f := Parse([]string{"!fatal", "session terminated on request"}); f.Attrs["message"] != "session terminated on request" {
		t.Errorf("fatal reason lost: %+v", f)
	}
}

// fake answers like a router: login, a print, a trap, a command that never ends until cancelled.
func fake(t *testing.T, challenge bool) (string, *[]string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var seen []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				var wm sync.Mutex
				send := func(words ...string) {
					wm.Lock()
					WriteSentence(w, words)
					wm.Unlock()
				}
				for {
					ws, err := ReadSentence(r)
					if err != nil {
						return
					}
					s := Parse(ws)
					mu.Lock()
					seen = append(seen, strings.Join(ws, " "))
					mu.Unlock()
					tag := ".tag=" + s.Tag
					switch ws[0] {
					case "/login":
						switch {
						case s.Attrs["password"] == "bad":
							send("!trap", "=message=invalid user name or password (6)")
							send("!done")
						case challenge && s.Attrs["response"] == "":
							send("!done", "=ret=0123456789abcdef0123456789abcdef")
						default:
							send("!done")
						}
					case "/interface/print":
						send("!re", "=name=ether1", tag)
						send("!re", "=name=ether2", tag)
						send("!done", tag)
					case "/nope":
						send("!trap", "=category=0", "=message=no such command prefix", tag)
						send("!done", tag)
					case "/forever":
						go func() {
							for i := 0; ; i++ {
								send("!re", "=n=x", tag)
								time.Sleep(5 * time.Millisecond)
								mu.Lock()
								stop := strings.Contains(strings.Join(seen, "\n"), "/cancel =tag="+s.Tag)
								mu.Unlock()
								if stop {
									send("!trap", "=category=2", "=message=interrupted", tag)
									send("!done", tag)
									return
								}
							}
						}()
					case "/cancel":
						send("!done", tag)
					case "/bye":
						send("!fatal", "session terminated on request")
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String(), &seen
}

func TestRunTrapsAndConcurrency(t *testing.T) {
	addr, _ := fake(t, false)
	ctx := context.Background()
	c, err := Dial(ctx, Options{Address: addr, User: "admin", Password: "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := c.Run(ctx, "/interface/print")
			if err != nil || len(items) != 2 || items[1]["name"] != "ether2" {
				t.Errorf("print: %v %v", items, err)
			}
		}()
	}
	wg.Wait()

	_, err = c.Run(ctx, "/nope")
	var te *Error
	if !errors.As(err, &te) || te.Message != "no such command prefix" {
		t.Fatalf("trap: %v", err)
	}
	if c.Err() != nil {
		t.Fatal("a trap broke the connection")
	}

	// A command given up here is cancelled on the router, and the connection goes on working.
	n := 0
	err = c.Stream(ctx, func(map[string]string) bool { n++; return n < 3 }, "/forever")
	if err != nil || n != 3 {
		t.Fatalf("stream: n=%d %v", n, err)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	_, err = c.Run(cctx, "/forever")
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run with a deadline: %v", err)
	}
	if items, err := c.Run(ctx, "/interface/print"); err != nil || len(items) != 2 {
		t.Fatalf("after cancel: %v %v", items, err)
	}

	_, err = c.Run(ctx, "/bye")
	var fe *FatalError
	if !errors.As(err, &fe) || c.Err() == nil {
		t.Fatalf("fatal: %v / %v", err, c.Err())
	}
	if _, err := c.Run(ctx, "/interface/print"); err == nil {
		t.Fatal("a closed connection ran a command")
	}
}

func TestLogin(t *testing.T) {
	addr, seen := fake(t, true)
	ctx := context.Background()
	if _, err := Dial(ctx, Options{Address: addr, User: "admin", Password: "bad"}); err == nil {
		t.Fatal("a wrong password logged in")
	} else if le := (*LoginError)(nil); !errors.As(err, &le) {
		t.Fatalf("wrong password: %T %v", err, err)
	}
	// RouterOS before 6.43: the challenge is answered with MD5(0 + password + challenge).
	c, err := Dial(ctx, Options{Address: addr, User: "admin", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	got := strings.Join(*seen, "\n")
	if !strings.Contains(got, "=response=00") {
		t.Errorf("no challenge response sent:\n%s", got)
	}
}
