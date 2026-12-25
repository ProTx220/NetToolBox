package airos

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
)

const (
	maxAnswer  = 16 << 20
	askLimit   = 15 * time.Second // an old radio under load is slow
	restRefuse = 5 * time.Minute  // a wrong password is not tried again and again
	formType   = "application/x-www-form-urlencoded"
)

var errNotFound = errors.New("the radio has no such page")

type client struct {
	base       *url.URL
	user, pass string
	http       *http.Client

	mu        sync.Mutex
	in        bool
	old       bool   // airOS 6 and older: a login form instead of an API
	cookies   string // AIROS_...=...
	csrf      string // airOS 8
	refused   error
	refusedAt time.Time
}

func newClient(t driver.Target) (*client, error) {
	host := strings.TrimSpace(t.Host)
	if host == "" {
		return nil, errors.New("address is required")
	}
	if !strings.Contains(host, "://") {
		if t.Bool("https", true) {
			host = "https://" + host
		} else {
			host = "http://" + host
		}
	}
	base, err := url.Parse(host)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, fmt.Errorf("bad address %q", t.Host)
	}
	c := &client{base: &url.URL{Scheme: base.Scheme, Host: base.Host}, user: strings.TrimSpace(t.String("username")), pass: t.Secrets["password"]}
	c.http = &http.Client{
		Transport: &http.Transport{
			Proxy:               nil, // see package rutos
			DialContext:         netx.Dialer().DialContext,
			TLSHandshakeTimeout: 12 * time.Second,
			TLSClientConfig:     tlsConfig(t.Bool("verifyTLS", false)),
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     60 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

// tlsConfig takes what airOS 5 and 6 offer, too: TLS 1.0 and ciphers nobody would choose today.
func tlsConfig(verify bool) *tls.Config {
	c := &tls.Config{InsecureSkipVerify: !verify, MinVersion: tls.VersionTLS10} //nolint:gosec
	for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		if !strings.Contains(s.Name, "RC4") {
			c.CipherSuites = append(c.CipherSuites, s.ID)
		}
	}
	return c
}

type reply struct {
	status int
	head   http.Header
	body   []byte
}

func (r reply) redirect() bool { return r.status >= 300 && r.status < 400 }

// signIn logs in when there is no session. airOS 8 has an API for it; where it is missing, it is airOS 6.
func (c *client) signIn(ctx context.Context) error {
	if c.in {
		return nil
	}
	if c.refused != nil {
		if time.Since(c.refusedAt) < restRefuse {
			return c.refused
		}
		c.refused = nil
	}
	body, _ := json.Marshal(map[string]string{"username": c.user, "password": c.pass})
	r, err := c.send(ctx, http.MethodPost, "/api/auth", "application/json", body, nil)
	if err != nil {
		return err
	}
	if c.base.Scheme == "http" && r.redirect() && strings.HasPrefix(r.head.Get("Location"), "https:") {
		return errors.New("the radio wants HTTPS: turn it on in the settings of this device")
	}
	switch {
	case r.status == http.StatusNotFound || r.redirect():
		return c.signInOld(ctx)
	case r.status == http.StatusUnauthorized || r.status == http.StatusForbidden:
		return c.refuse()
	case r.status >= 300:
		return fmt.Errorf("the radio answered %d to the login", r.status)
	}
	c.cookies, c.csrf, c.old = cookies(r.head), r.head.Get("X-Csrf-Id"), false
	if c.cookies == "" {
		return errors.New("this is not an airOS radio")
	}
	c.in = true
	return nil
}

func (c *client) signInOld(ctx context.Context) error {
	r, err := c.send(ctx, http.MethodGet, "/login.cgi", "", nil, nil)
	if err != nil {
		return err
	}
	c.cookies, c.csrf, c.old = cookies(r.head), "", true
	if c.cookies == "" {
		return errors.New("this is not an airOS radio")
	}
	form := url.Values{"username": {c.user}, "password": {c.pass}, "uri": {"/index.cgi"}}
	from := map[string]string{"Origin": c.base.String(), "Referer": c.base.String() + "/login.cgi"}
	if r, err = c.send(ctx, http.MethodPost, "/login.cgi", formType, []byte(form.Encode()), from); err != nil {
		return err
	}
	if !r.redirect() || strings.Contains(r.head.Get("Location"), "login.cgi") { // the form once more
		return c.refuse()
	}
	if more := cookies(r.head); more != "" {
		c.cookies = more
	}
	if _, err = c.send(ctx, http.MethodGet, "/index.cgi", "", nil, from); err != nil { // the session begins with it
		return err
	}
	c.in = true
	return nil
}

func (c *client) refuse() error {
	c.refused, c.refusedAt = fmt.Errorf("%w: wrong username or password", driver.ErrAuth), time.Now()
	return c.refused
}

func cookies(h http.Header) string {
	var l []string
	for _, k := range (&http.Response{Header: h}).Cookies() {
		if strings.HasPrefix(k.Name, "AIROS") {
			l = append(l, k.Name+"="+k.Value)
		}
	}
	return strings.Join(l, "; ")
}

// do sends a request with the session, which is renewed once when the radio has forgotten it. The radio
// is a small computer: one request at a time.
func (c *client) do(ctx context.Context, method, path string, form url.Values) (reply, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for attempt := 0; ; attempt++ {
		if err := c.signIn(ctx); err != nil {
			return reply{}, err
		}
		kind, body := "", []byte(nil)
		if form != nil {
			kind, body = formType, []byte(form.Encode())
		}
		r, err := c.send(ctx, method, path, kind, body, map[string]string{"Referer": c.base.String() + "/"})
		if err != nil {
			return r, err
		}
		out := r.status == http.StatusUnauthorized || r.status == http.StatusForbidden || r.redirect() && strings.Contains(r.head.Get("Location"), "login")
		switch {
		case out && attempt == 0:
			c.in = false
			continue
		case out:
			return r, errors.New("this account of the radio may not do that")
		case r.status == http.StatusNotFound:
			return r, errNotFound
		case r.status >= 400:
			return r, fmt.Errorf("the radio answered %d %s", r.status, http.StatusText(r.status))
		}
		return r, nil
	}
}

func (c *client) get(ctx context.Context, path string, out any) error {
	r, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if json.Unmarshal(r.body, out) != nil {
		return errors.New("this is not an answer of airOS")
	}
	return nil
}

func (c *client) isOld() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.old
}

func (c *client) logout() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.in {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = c.send(ctx, http.MethodPost, "/logout.cgi", formType, nil, nil)
		c.in = false
	}
	c.http.CloseIdleConnections()
}

func (c *client) send(ctx context.Context, method, path, kind string, body []byte, head map[string]string) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, askLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if path != "/api/auth" && c.cookies != "" {
		req.Header.Set("Cookie", c.cookies)
	}
	if c.csrf != "" && path != "/api/auth" {
		req.Header.Set("X-Csrf-Id", c.csrf)
	}
	for k, v := range head {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			return reply{}, ctx.Err()
		case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
			return reply{}, fmt.Errorf("%w: no HTTPS on this port", driver.ErrUnreachable)
		case strings.Contains(err.Error(), "handshake failure"):
			return reply{}, fmt.Errorf("%w: its HTTPS is too old for NetToolBox. Update the radio, or turn HTTPS off in the settings of this device", driver.ErrUnreachable)
		}
		return reply{}, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return reply{}, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	return reply{resp.StatusCode, resp.Header, data}, nil
}
