// Package terminal opens SSH sessions to devices for the terminal in the UI. The core speaks SSH
// itself, so the terminal works the same from the desktop window and from a browser on another
// machine, and needs no ssh program.
package terminal

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type Options struct {
	Host       string
	Port       int
	User       string
	Password   string
	Cols, Rows int
}

func (o Options) addr() string { return net.JoinHostPort(o.Host, strconv.Itoa(o.Port)) }

// KeyChangedError: the device shows another host key than the one remembered. That happens after a
// reset or a firmware change, and also when something sits between this app and the device.
type KeyChangedError struct {
	Old, New string // SHA256 fingerprints
}

func (e *KeyChangedError) Error() string {
	return "The device's SSH key is not the one remembered for it"
}

// ErrAuth: the device did not take the user and password.
var ErrAuth = errors.New("The device did not take this user and password")

// Keys remembers host keys in an OpenSSH known_hosts file: the first key a device shows is trusted
// (as "StrictHostKeyChecking=accept-new"), and a different one later is refused.
type Keys struct {
	path string
	mu   sync.Mutex
}

func NewKeys(path string) *Keys { return &Keys{path: path} }

// known reads the file; a missing file is an empty one.
func (k *Keys) known() ([]byte, error) {
	b, err := os.ReadFile(k.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// hostLines gives the lines of the file that are for addr, and the others.
func hostLines(file []byte, addr string) (mine, others []string) {
	host := knownhosts.Normalize(addr)
	sc := bufio.NewScanner(bytes.NewReader(file))
	for sc.Scan() {
		line := sc.Text()
		f := strings.Fields(line)
		match := false
		if len(f) >= 3 && !strings.HasPrefix(f[0], "#") {
			for _, h := range strings.Split(f[0], ",") {
				if h == host {
					match = true
				}
			}
		}
		if match {
			mine = append(mine, line)
		} else if strings.TrimSpace(line) != "" {
			others = append(others, line)
		}
	}
	return mine, others
}

// algorithms: when a key is remembered, ask for that kind of key, or a device that has several
// kinds could show another kind and look "changed".
func algorithms(lines []string) []string {
	var out []string
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		if f[1] == ssh.KeyAlgoRSA {
			out = append(out, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		}
		out = append(out, f[1])
	}
	return out
}

// Forget drops what is remembered for host:port, so the next connection trusts the key it sees.
func (k *Keys) Forget(host string, port int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	b, err := k.known()
	if err != nil || b == nil {
		return err
	}
	_, others := hostLines(b, net.JoinHostPort(host, strconv.Itoa(port)))
	out := strings.Join(others, "\n")
	if out != "" {
		out += "\n"
	}
	return os.WriteFile(k.path, []byte(out), 0o600)
}

// Seen is what happened with the host key on a connection.
type Seen struct {
	Fingerprint string
	New         bool // first connection: the key was remembered now
}

func (k *Keys) config(addr string) (ssh.HostKeyCallback, []string, *Seen, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	b, err := k.known()
	if err != nil {
		return nil, nil, nil, err
	}
	mine, _ := hostLines(b, addr)
	seen := &Seen{}
	cb := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		seen.Fingerprint = ssh.FingerprintSHA256(key)
		if len(mine) == 0 {
			seen.New = true
			return k.add(addr, key)
		}
		old := ""
		for _, l := range mine {
			_, _, known, _, _, err := ssh.ParseKnownHosts([]byte(l))
			if err != nil {
				continue
			}
			if bytes.Equal(known.Marshal(), key.Marshal()) {
				return nil
			}
			if old == "" || known.Type() == key.Type() {
				old = ssh.FingerprintSHA256(known)
			}
		}
		return &KeyChangedError{Old: old, New: seen.Fingerprint}
	}
	return cb, algorithms(mine), seen, nil
}

func (k *Keys) add(addr string, key ssh.PublicKey) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	f, err := os.OpenFile(k.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintln(f, knownhosts.Line([]string{knownhosts.Normalize(addr)}, key))
	return err
}

// Session is a shell on the device with a terminal of its own.
type Session struct {
	Seen   Seen
	client *ssh.Client
	sess   *ssh.Session
	stdin  io.WriteCloser
	out    *io.PipeReader
	done   chan struct{}
	err    error
}

func Dial(ctx context.Context, keys *Keys, o Options) (*Session, error) {
	if o.Cols <= 0 || o.Rows <= 0 {
		o.Cols, o.Rows = 80, 24
	}
	client, seen, err := connect(ctx, keys, o)
	if err != nil {
		return nil, err
	}
	s, err := open(client, o)
	if err != nil {
		client.Close()
		return nil, err
	}
	s.Seen = *seen
	go s.keepAlive()
	return s, nil
}

// maxOutput of a command is kept; the rest is read and dropped.
const maxOutput = 64 << 10

type clipped struct {
	mu  sync.Mutex
	buf bytes.Buffer
	cut bool
}

func (c *clipped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := maxOutput - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:room])
		c.cut = true
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

func (c *clipped) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := strings.ToValidUTF8(strings.ReplaceAll(c.buf.String(), "\r\n", "\n"), "?")
	if c.cut {
		t += "\n… (the rest was not kept)"
	}
	return t
}

// Exec runs one command without a terminal and gives what it printed and its exit code. When ctx ends the
// connection is cut and what was printed so far is given with ctx's error; the command may go on.
func Exec(ctx context.Context, keys *Keys, o Options, command string) (output string, code int, err error) {
	client, _, err := connect(ctx, keys, o)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", 0, err
	}
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return "", 0, fmt.Errorf("The device refused a command: %w", err)
	}
	var out clipped
	sess.Stdout, sess.Stderr = &out, &out
	defer context.AfterFunc(ctx, func() { client.Close() })()
	err = sess.Run(command)
	var exit *ssh.ExitError
	var missing *ssh.ExitMissingError
	switch {
	case ctx.Err() != nil:
		return out.text(), 0, ctx.Err()
	case errors.As(err, &exit):
		return out.text(), exit.ExitStatus(), nil
	case errors.As(err, &missing): // it hung up without a word on how it went, as after a reboot command
		return out.text(), 0, nil
	case err != nil:
		return out.text(), 0, fmt.Errorf("The device did not run the command: %w", err)
	}
	return out.text(), 0, nil
}

func connect(ctx context.Context, keys *Keys, o Options) (*ssh.Client, *Seen, error) {
	if o.Port == 0 {
		o.Port = 22
	}
	addr := o.addr()
	cb, algos, seen, err := keys.config(addr)
	if err != nil {
		return nil, nil, err
	}
	pw := o.Password
	cfg := &ssh.ClientConfig{
		User: o.User,
		Auth: []ssh.AuthMethod{
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					if !echos[i] { // a hidden question is the password
						answers[i] = pw
					}
				}
				return answers, nil
			}),
		},
		HostKeyCallback:   cb,
		HostKeyAlgorithms: algos,
		Timeout:           15 * time.Second,
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("No SSH answer from %s: %w", addr, unwrapNet(err))
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	stop()
	if err != nil {
		conn.Close()
		var kc *KeyChangedError
		switch {
		case errors.As(err, &kc):
			return nil, nil, kc
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, nil, ErrAuth
		case ctx.Err() != nil:
			return nil, nil, fmt.Errorf("The device did not finish the SSH handshake in time")
		}
		return nil, nil, fmt.Errorf("SSH to %s failed: %w", addr, err)
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), seen, nil
}

func open(client *ssh.Client, o Options) (*Session, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("The device refused a shell: %w", err)
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 115200, ssh.TTY_OP_OSPEED: 115200}
	if err := sess.RequestPty("xterm-256color", o.Rows, o.Cols, modes); err != nil {
		sess.Close()
		return nil, fmt.Errorf("The device gave no terminal: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		return nil, err
	}
	r, w := io.Pipe()
	sess.Stdout, sess.Stderr = w, w
	if err := sess.Shell(); err != nil {
		sess.Close()
		return nil, fmt.Errorf("The device refused a shell: %w", err)
	}
	s := &Session{client: client, sess: sess, stdin: stdin, out: r, done: make(chan struct{})}
	go func() {
		s.err = sess.Wait()
		w.Close()
		close(s.done)
	}()
	return s, nil
}

// keepAlive notices a device that went away (a cable pulled), which TCP alone notices late.
func (s *Session) keepAlive() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			res := make(chan error, 1)
			go func() {
				_, _, err := s.client.SendRequest("keepalive@openssh.com", true, nil)
				res <- err
			}()
			select {
			case err := <-res:
				if err != nil {
					s.Close()
					return
				}
			case <-time.After(15 * time.Second):
				s.Close()
				return
			case <-s.done:
				return
			}
		}
	}
}

// Read gives what the shell prints; io.EOF when it has ended.
func (s *Session) Read(p []byte) (int, error) { return s.out.Read(p) }

// Write types into the shell.
func (s *Session) Write(p []byte) (int, error) { return s.stdin.Write(p) }

func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 || cols > 1000 || rows > 1000 {
		return nil
	}
	return s.sess.WindowChange(rows, cols)
}

// Done is closed when the shell has ended.
func (s *Session) Done() <-chan struct{} { return s.done }

// Ended says how the shell ended: "" when it was left normally.
func (s *Session) Ended() string {
	var ee *ssh.ExitError
	switch {
	case s.err == nil:
		return ""
	case errors.As(s.err, &ee):
		return fmt.Sprintf("The shell ended with code %d", ee.ExitStatus())
	default:
		var me *ssh.ExitMissingError
		if errors.As(s.err, &me) {
			return "The connection to the device was lost"
		}
		return s.err.Error()
	}
}

func (s *Session) Close() error {
	s.sess.Close()
	return s.client.Close()
}

func unwrapNet(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		var se *os.SyscallError
		if errors.As(oe.Err, &se) {
			return se.Err
		}
		return oe.Err
	}
	return err
}
