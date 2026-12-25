// Package sshtest is a small SSH server with a pretend BusyBox shell, for tests and for trying the
// terminal without a router. It knows a few commands; everything else is "not found".
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

type Server struct {
	User, Password string
	Key            ssh.Signer
	Hostname       string

	// Exec answers commands sent without a shell; nil = the same few the shell knows.
	Exec func(cmd string) (out string, code int)

	mu   sync.Mutex
	Size [2]int // cols, rows of the last terminal, as the client asked
}

// NewKey makes a host key; a new one each time.
func NewKey() ssh.Signer {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, _ := ssh.NewSignerFromKey(priv)
	return s
}

func (s *Server) TermSize() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Size[0], s.Size[1]
}

func (s *Server) setSize(cols, rows uint32) {
	s.mu.Lock()
	s.Size = [2]int{int(cols), int(rows)}
	s.mu.Unlock()
}

// Serve answers SSH connections on ln until it is closed. Key is read for each connection, so a test
// can change it as a reset device would.
func (s *Server) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.handle(conn, s.config())
	}
}

func (s *Server) config() *ssh.ServerConfig {
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == s.User && string(pw) == s.Password {
				return nil, nil
			}
			return nil, fmt.Errorf("wrong password")
		},
	}
	s.mu.Lock()
	cfg.AddHostKey(s.Key)
	s.mu.Unlock()
	return cfg
}

// SetKey changes the host key for the connections that follow.
func (s *Server) SetKey(k ssh.Signer) {
	s.mu.Lock()
	s.Key = k
	s.mu.Unlock()
}

func (s *Server) handle(conn net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		conn.Close()
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go s.session(ch, creqs)
	}
}

func (s *Server) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			// string term, uint32 cols, uint32 rows, ...
			if len(r.Payload) >= 4 {
				n := binary.BigEndian.Uint32(r.Payload)
				if p := r.Payload[4+n:]; len(p) >= 8 {
					s.setSize(binary.BigEndian.Uint32(p), binary.BigEndian.Uint32(p[4:]))
				}
			}
			r.Reply(true, nil)
		case "window-change":
			if len(r.Payload) >= 8 {
				s.setSize(binary.BigEndian.Uint32(r.Payload), binary.BigEndian.Uint32(r.Payload[4:]))
			}
		case "shell":
			r.Reply(true, nil)
			go func() {
				code := s.shell(ch)
				ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, uint32(code)))
				ch.Close()
			}()
		case "exec":
			cmd := ""
			if len(r.Payload) >= 4 {
				cmd = string(r.Payload[4:])
			}
			r.Reply(true, nil)
			go func() {
				out, code := s.exec(cmd)
				ch.Write([]byte(out))
				ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, uint32(code)))
				ch.Close()
			}()
		default:
			r.Reply(false, nil)
		}
	}
}

func (s *Server) exec(cmd string) (string, int) {
	if s.Exec != nil {
		return s.Exec(cmd)
	}
	out := s.run(cmd)
	if strings.HasSuffix(out, ": not found") {
		return out + "\n", 127
	}
	return out + "\n", 0
}

func (s *Server) prompt() string {
	return "\x1b[1;32mroot@" + s.Hostname + "\x1b[0m:\x1b[1;34m~\x1b[0m# "
}

// shell is a line editor over the channel, the way a terminal shows it.
func (s *Server) shell(ch ssh.Channel) int {
	w := func(text string) { ch.Write([]byte(text)) }
	w("\r\n\r\nBusyBox v1.36.1 built-in shell (ash)\r\n\r\n" + s.prompt())
	var line []rune
	buf := make([]byte, 1024)
	for {
		n, err := ch.Read(buf)
		if err != nil {
			return 0
		}
		for _, r := range string(buf[:n]) {
			switch r {
			case '\r', '\n':
				w("\r\n")
				cmd := strings.TrimSpace(string(line))
				line = line[:0]
				if cmd == "exit" {
					return 0
				}
				if out := s.run(cmd); out != "" {
					w(strings.ReplaceAll(out, "\n", "\r\n") + "\r\n")
				}
				w(s.prompt())
			case 0x7f, '\b':
				if len(line) > 0 {
					line = line[:len(line)-1]
					w("\b \b")
				}
			case 0x03: // Ctrl+C
				line = line[:0]
				w("^C\r\n" + s.prompt())
			case 0x04: // Ctrl+D on an empty line
				if len(line) == 0 {
					w("\r\n")
					return 0
				}
			default:
				if r >= ' ' {
					line = append(line, r)
					w(string(r))
				}
			}
		}
	}
}

func (s *Server) run(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return ""
	}
	switch cmd {
	case "uname -a":
		return "Linux " + s.Hostname + " 5.15.167 #0 SMP Tue Oct 14 09:12:33 2025 armv7l GNU/Linux"
	case "uptime":
		return " 14:02:11 up 3 days,  0:00,  load average: 0.32, 0.26, 0.19"
	case "stty size":
		cols, rows := s.TermSize()
		return fmt.Sprintf("%d %d", rows, cols)
	case "ls", "ls /etc/config":
		return "\x1b[1;34mbackup\x1b[0m  dhcp  dropbear  firewall  network  \x1b[1;32mrms_mqtt\x1b[0m  system  wireless"
	case "cat /etc/banner":
		return "  Teltonika RutOS (mock)\n  -----------------------"
	case "colors":
		var b strings.Builder
		for i := 30; i <= 37; i++ {
			fmt.Fprintf(&b, "\x1b[%dm%d\x1b[0m \x1b[1;%dm%d\x1b[0m  ", i, i, i, i)
		}
		return b.String()
	case "seq":
		var b strings.Builder
		for i := 1; i <= 200; i++ {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	if f[0] == "echo" {
		return strings.TrimSpace(strings.TrimPrefix(cmd, "echo"))
	}
	return "-ash: " + f[0] + ": not found"
}
