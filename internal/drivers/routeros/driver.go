// Package routeros is the driver for MikroTik routers and switches on RouterOS 6.43+ and 7, over the
// RouterOS API (TCP 8728, or 8729 with TLS). One API connection per device is kept open and shared by
// every request; it is made again when it breaks (a reboot, a network hiccup).
package routeros

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
	"nettoolbox/internal/drivers/routeros/api"
)

func init() { driver.Register(Driver{}) }

type Driver struct{}

func (Driver) Info() driver.Info {
	return driver.Info{
		ID:      "routeros",
		Vendor:  "MikroTik",
		Name:    "RouterOS",
		Port:    8728,
		Reach:   "the RouterOS API (port 8728, or 8729 with TLS), and that the api service is on in IP → Services",
		Undo:    true,
		Restore: "This router takes a backup back only from its own tools: upload the file in WinBox, then Files → Restore.",
		Fields: []driver.Field{
			{Key: "username", Label: "Username", Type: "text", Default: "admin", Required: true},
			{Key: "password", Label: "Password", Type: "password", Secret: true},
			{Key: "tls", Label: "API over TLS", Type: "bool", Default: false,
				Help: "Port 8729 (api-ssl). The router needs a certificate on the api-ssl service for it"},
			{Key: "verifyTLS", Label: "Check the certificate", Type: "bool", Default: false,
				Help: "Turn on when the router's certificate is signed by an authority this computer trusts"},
		},
	}
}

func (Driver) Open(t driver.Target) (driver.Session, error) {
	host := strings.TrimSpace(t.Host)
	if host == "" {
		return nil, errors.New("address is required")
	}
	useTLS := t.Bool("tls", false)
	addr := host
	if _, _, err := net.SplitHostPort(host); err != nil {
		port := "8728"
		if useTLS {
			port = "8729"
		}
		addr = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	o := api.Options{Address: addr, User: t.String("username"), Password: t.Secrets["password"], Dialer: netx.Dialer()}
	if o.User == "" {
		o.User = "admin"
	}
	if useTLS {
		o.TLS = &tls.Config{InsecureSkipVerify: !t.Bool("verifyTLS", false), MinVersion: tls.VersionTLS12} //nolint:gosec
	}
	return &session{o: o}, nil
}

type session struct {
	o api.Options

	mu   sync.Mutex
	conn *api.Conn

	poe  poePorts
	scan scanState
	fw   fwState
	cfg  settingsCache
}

var (
	_ driver.InterfaceLister = (*session)(nil)
	_ driver.Rebooter        = (*session)(nil)
	_ driver.Shell           = (*session)(nil)
)

func (s *session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		s.conn.Close()
		s.conn = nil
	}
}

// connection gives the open connection, or logs in anew.
func (s *session) connection(ctx context.Context) (*api.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil && s.conn.Err() == nil {
		return s.conn, nil
	}
	s.conn = nil
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := api.Dial(dctx, s.o)
	if err != nil {
		return nil, s.dialError(err)
	}
	s.conn = c
	return c, nil
}

func (s *session) dialError(err error) error {
	var le *api.LoginError
	var fe *api.FatalError
	switch {
	case errors.As(err, &le):
		return fmt.Errorf("%w: %s", driver.ErrAuth, le.Message)
	case errors.As(err, &fe):
		return fmt.Errorf("%w: %s", driver.ErrUnreachable, fe.Message)
	case s.o.TLS != nil && strings.Contains(err.Error(), "handshake failure"):
		// RouterOS offers api-ssl without a certificate only with anonymous ciphers, which TLS here refuses.
		return fmt.Errorf("%w: TLS refused; give the api-ssl service a certificate on the router", driver.ErrUnreachable)
	case s.o.TLS != nil && strings.Contains(err.Error(), "certificate"):
		return fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	return fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
}

// run sends one command. A connection that broke since the last one is made again once.
func (s *session) run(ctx context.Context, cmd string, args ...string) ([]map[string]string, error) {
	for attempt := 0; ; attempt++ {
		c, err := s.connection(ctx)
		if err != nil {
			return nil, err
		}
		items, err := c.Run(ctx, cmd, args...)
		if err == nil {
			return items, nil
		}
		var te *api.Error
		if errors.As(err, &te) || ctx.Err() != nil {
			return items, err
		}
		if attempt == 0 && c.Err() != nil {
			continue
		}
		return items, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
}

// one: a print that gives a single item (resource, identity, routerboard).
func (s *session) one(ctx context.Context, cmd string) (map[string]string, error) {
	items, err := s.run(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return map[string]string{}, nil
	}
	return items[0], nil
}

func (s *session) Reboot(ctx context.Context) error {
	_, err := s.run(ctx, "/system/reboot")
	if errors.Is(err, driver.ErrUnreachable) { // the router may drop the connection before it answers
		return nil
	}
	return err
}

// RouterOS takes SSH logins with the same user and password as the API.
func (s *session) ShellTarget() driver.ShellTarget {
	host, _, err := net.SplitHostPort(s.o.Address)
	if err != nil {
		host = s.o.Address
	}
	return driver.ShellTarget{Host: host, Port: 22, User: s.o.User, Password: s.o.Password}
}

// What the RouterOS console says about a mistake, at the start of a line. (The same words are looked for by
// the Ansible collection for RouterOS.)
var shellErrorRe = regexp.MustCompile(`(?m)^\s*((?:bad command name|expected end of command|expected command name|syntax error|no such item|no such command|invalid value|input does not match|ambiguous value|value of \S+ (?:expects|must|out of)|missing value|missing or invalid|unknown parameter|failure:|script error:|interrupted|not enough permissions|already have)[^\r\n]*)`)

func (s *session) ShellError(output string) string {
	if m := shellErrorRe.FindStringSubmatch(output); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}
