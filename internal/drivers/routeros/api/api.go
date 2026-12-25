// Package api speaks the MikroTik RouterOS API (TCP 8728, TLS 8729): the protocol WinBox-era tools use,
// on RouterOS 6.43+ and 7.
//
// A sentence is a list of words ended by an empty word; a word is its length (1 to 5 bytes) and its bytes.
// A command is a CLI path ("/interface/print") with attribute words "=name=value" and query words "?name=value".
// Answers come as "!re" (one item each), then "!done"; "!trap" is an error, "!fatal" closes the connection.
// Every command here carries a ".tag", so many can run at once on one connection.
package api

import (
	"bufio"
	"context"
	"crypto/md5" //nolint:gosec // RouterOS before 6.43 logs in with an MD5 challenge; nothing else uses it
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// --- words and sentences ---

// maxWord keeps a broken or hostile peer from making us allocate gigabytes.
const maxWord = 64 << 20

func writeLen(w *bufio.Writer, n int) {
	switch {
	case n < 0x80:
		w.WriteByte(byte(n))
	case n < 0x4000:
		n |= 0x8000
		w.Write([]byte{byte(n >> 8), byte(n)})
	case n < 0x200000:
		n |= 0xC00000
		w.Write([]byte{byte(n >> 16), byte(n >> 8), byte(n)})
	case n < 0x10000000:
		n |= 0xE0000000
		w.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	default:
		w.Write([]byte{0xF0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	}
}

func readLen(r *bufio.Reader) (int, error) {
	b, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	more := 0
	n := int(b)
	switch {
	case b&0x80 == 0:
		return n, nil
	case b&0xC0 == 0x80:
		n, more = n&0x3F, 1
	case b&0xE0 == 0xC0:
		n, more = n&0x1F, 2
	case b&0xF0 == 0xE0:
		n, more = n&0x0F, 3
	case b == 0xF0:
		n, more = 0, 4
	default:
		return 0, fmt.Errorf("bad word length byte %#x", b)
	}
	for range more {
		c, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		n = n<<8 | int(c)
	}
	return n, nil
}

// WriteSentence writes the words and the empty word that ends them.
func WriteSentence(w *bufio.Writer, words []string) error {
	for _, wd := range words {
		writeLen(w, len(wd))
		w.WriteString(wd)
	}
	w.WriteByte(0)
	return w.Flush()
}

// ReadSentence reads words up to the empty one.
func ReadSentence(r *bufio.Reader) ([]string, error) {
	var out []string
	for {
		n, err := readLen(r)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return out, nil
		}
		if n > maxWord {
			return nil, fmt.Errorf("word of %d bytes is too long", n)
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		out = append(out, string(b))
	}
}

// Sentence is one parsed answer: its type ("!re", "!done", "!trap", ...), its tag and its attributes.
type Sentence struct {
	Type  string
	Tag   string
	Attrs map[string]string
}

// Parse splits words into a Sentence. "=name=value" keeps everything after the second "=" as the value.
func Parse(words []string) Sentence {
	s := Sentence{Attrs: map[string]string{}}
	for i, w := range words {
		switch {
		case i == 0:
			s.Type = w
		case strings.HasPrefix(w, ".tag="):
			s.Tag = w[5:]
		case strings.HasPrefix(w, "="):
			k, v, _ := strings.Cut(w[1:], "=")
			s.Attrs[k] = v
		default:
			// "!fatal" gives its reason as a bare word
			if s.Attrs["message"] == "" {
				s.Attrs["message"] = w
			}
		}
	}
	return s
}

// --- errors ---

// Error is a "!trap": the router refused the command. Category: 0 missing item or command, 1 bad argument,
// 2 interrupted, 3 script failure, 4 general failure, 5 API failure, 6 TTY, 7 :return value. RouterOS 7
// mostly sends none, which reads as 0 too: go by the message.
type Error struct {
	Category int
	Message  string
}

func (e *Error) Error() string { return e.Message }

// LoginError: the router answers, but not to this user and password.
type LoginError struct{ Message string }

func (e *LoginError) Error() string { return e.Message }

// ErrClosed: the connection is gone (closed here, by the router, or by the network).
var ErrClosed = errors.New("connection closed")

// FatalError is a "!fatal": the router closed the connection, saying why.
type FatalError struct{ Message string }

func (e *FatalError) Error() string { return "the router closed the connection: " + e.Message }

// --- the connection ---

type Options struct {
	Address  string // host:port
	User     string
	Password string
	TLS      *tls.Config // nil = plain API (8728)
	Dialer   *net.Dialer // nil = a 5 second one
}

// Conn is one logged-in API connection. It is safe for use by many goroutines.
type Conn struct {
	c  net.Conn
	w  *bufio.Writer
	wm sync.Mutex // one sentence at a time

	heard atomic.Int64 // when the router last said something, Unix milliseconds

	mu      sync.Mutex
	next    int
	pending map[string]*call
	err     error // set once the connection is gone
}

// Only the reader goroutine sends on out and closes it: after "!done", or for all calls when the
// connection ends.
type call struct {
	out  chan Sentence     // the "!re" items, then "!done"
	trap *Error            // a "!trap" comes before "!done"
	done map[string]string // what "!done" itself carries (=ret= of /execute, an added item's id)
	quit chan struct{}     // closed when given up here: what still comes is dropped
	once sync.Once
}

// Dial connects and logs in.
func Dial(ctx context.Context, o Options) (*Conn, error) {
	d := o.Dialer
	if d == nil {
		d = &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	}
	var nc net.Conn
	var err error
	if o.TLS != nil {
		td := &tls.Dialer{NetDialer: d, Config: o.TLS}
		nc, err = td.DialContext(ctx, "tcp", o.Address)
	} else {
		nc, err = d.DialContext(ctx, "tcp", o.Address)
	}
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(nc)
	c := &Conn{c: nc, w: bufio.NewWriter(nc), pending: map[string]*call{}}
	if err := c.login(ctx, r, o.User, o.Password); err != nil {
		nc.Close()
		return nil, err
	}
	c.heard.Store(time.Now().UnixMilli())
	go c.read(r)
	return c, nil
}

// login runs before the reader starts, so it reads its own answers. RouterOS 6.43+ takes the password
// at once; older ones answer with a challenge ("=ret=") for an MD5 response.
func (c *Conn) login(ctx context.Context, r *bufio.Reader, user, pass string) error {
	if dl, ok := ctx.Deadline(); ok {
		c.c.SetDeadline(dl)
		defer c.c.SetDeadline(time.Time{})
	} else {
		c.c.SetDeadline(time.Now().Add(10 * time.Second))
		defer c.c.SetDeadline(time.Time{})
	}
	ask := func(words ...string) (Sentence, error) {
		if err := WriteSentence(c.w, words); err != nil {
			return Sentence{}, err
		}
		var trap *Sentence
		for {
			ws, err := ReadSentence(r)
			if err != nil {
				return Sentence{}, err
			}
			s := Parse(ws)
			switch s.Type {
			case "!trap":
				trap = &s
			case "!fatal":
				return Sentence{}, &FatalError{s.Attrs["message"]}
			case "!done":
				if trap != nil {
					return Sentence{}, &LoginError{trap.Attrs["message"]}
				}
				return s, nil
			}
		}
	}
	s, err := ask("/login", "=name="+user, "=password="+pass)
	if err != nil {
		return err
	}
	if ch := s.Attrs["ret"]; ch != "" {
		b, err := hex.DecodeString(ch)
		if err != nil {
			return fmt.Errorf("bad login challenge: %w", err)
		}
		h := md5.New() //nolint:gosec
		h.Write([]byte{0})
		h.Write([]byte(pass))
		h.Write(b)
		_, err = ask("/login", "=name="+user, "=response=00"+hex.EncodeToString(h.Sum(nil)))
		return err
	}
	return nil
}

// read hands every answer to the command it belongs to, until the connection ends.
func (c *Conn) read(r *bufio.Reader) {
	var err error
	for {
		var ws []string
		ws, err = ReadSentence(r)
		if err != nil {
			break
		}
		c.heard.Store(time.Now().UnixMilli())
		s := Parse(ws)
		if s.Type == "!fatal" {
			err = &FatalError{s.Attrs["message"]}
			break
		}
		// "!empty" (RouterOS 7.18+) says a print found nothing; "!done" still follows.
		c.mu.Lock()
		cl := c.pending[s.Tag]
		end := s.Type == "!done"
		if cl != nil && end {
			delete(c.pending, s.Tag)
		}
		c.mu.Unlock()
		if cl == nil {
			continue
		}
		switch s.Type {
		case "!trap":
			cl.trap = &Error{Category: atoi(s.Attrs["category"]), Message: s.Attrs["message"]}
		case "!re":
			select {
			case cl.out <- s:
			case <-cl.quit:
			}
		}
		if end {
			cl.done = s.Attrs
			close(cl.out)
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		err = ErrClosed
	}
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	pend := c.pending
	c.pending = map[string]*call{}
	c.mu.Unlock()
	c.c.Close()
	for _, cl := range pend {
		close(cl.out)
	}
}

// shut marks the connection dead and closes it; the reader then ends every command still waiting.
func (c *Conn) shut(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
	c.c.Close()
}

// Err is why the connection is gone, or nil while it works.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Conn) Close() { c.shut(ErrClosed) }

// Quiet is how long the router has said nothing at all on this connection.
func (c *Conn) Quiet() time.Duration { return time.Since(time.UnixMilli(c.heard.Load())) }

// start sends a command with a new tag and returns its answers' channel.
func (c *Conn) start(cmd string, args []string) (string, *call, error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return "", nil, c.err
	}
	c.next++
	tag := strconv.Itoa(c.next)
	// Buffered so the reader never waits for a slow consumer of a long list.
	cl := &call{out: make(chan Sentence, 64), quit: make(chan struct{})}
	c.pending[tag] = cl
	c.mu.Unlock()

	words := append([]string{cmd}, args...)
	words = append(words, ".tag="+tag)
	c.wm.Lock()
	c.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := WriteSentence(c.w, words)
	c.wm.Unlock()
	if err != nil {
		c.shut(err)
		return "", nil, err
	}
	return tag, cl, nil
}

// abandon stops waiting for a command and asks the router to stop it.
func (c *Conn) abandon(tag string) {
	c.mu.Lock()
	if cl := c.pending[tag]; cl != nil {
		cl.once.Do(func() { close(cl.quit) })
	}
	c.mu.Unlock()
	if _, cl, err := c.start("/cancel", []string{"=tag=" + tag}); err == nil {
		go func() {
			for range cl.out {
			}
		}()
	}
}

// Run sends a command and returns its items. A "!trap" is an *Error.
func (c *Conn) Run(ctx context.Context, cmd string, args ...string) ([]map[string]string, error) {
	items, _, err := c.Call(ctx, cmd, args...)
	return items, err
}

// Call is Run that also gives the attributes of "!done": "ret" of /execute, the id of an added item.
func (c *Conn) Call(ctx context.Context, cmd string, args ...string) ([]map[string]string, map[string]string, error) {
	tag, cl, err := c.start(cmd, args)
	if err != nil {
		return nil, nil, err
	}
	var items []map[string]string
	for {
		select {
		case s, ok := <-cl.out:
			if !ok {
				if cl.trap != nil {
					return items, cl.done, cl.trap
				}
				if cl.done == nil { // ended without "!done": the connection is gone
					if e := c.Err(); e != nil {
						return items, nil, e
					}
				}
				return items, cl.done, nil
			}
			if s.Type == "!re" {
				items = append(items, s.Attrs)
			}
		case <-ctx.Done():
			c.abandon(tag)
			return items, nil, ctx.Err()
		}
	}
}

// Stream sends a command that goes on answering (listen, monitor, ping with no count) and calls fn with
// each item until the context ends, fn returns false, or the router ends it. The command is cancelled
// on the router when it ends here.
func (c *Conn) Stream(ctx context.Context, fn func(map[string]string) bool, cmd string, args ...string) error {
	tag, cl, err := c.start(cmd, args)
	if err != nil {
		return err
	}
	for {
		select {
		case s, ok := <-cl.out:
			if !ok {
				if cl.trap != nil && cl.trap.Category != 2 { // 2 = interrupted, our own cancel
					return cl.trap
				}
				return c.Err()
			}
			if s.Type == "!re" && !fn(s.Attrs) {
				c.abandon(tag)
				return nil
			}
		case <-ctx.Done():
			c.abandon(tag)
			return ctx.Err()
		}
	}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
