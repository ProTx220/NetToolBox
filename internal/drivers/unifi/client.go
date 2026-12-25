package unifi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
)

// UniFi Network comes in two shapes. On a UniFi OS console (UDM, Cloud Key Gen2+, UniFi OS Server) the
// login is the console's and the application sits under /proxy/network; the older Network Server listens
// on 8443 itself. The API behind is the same one the UniFi pages use: Ubiquiti does not document it, but
// the official API has no port counters, neighbours or clients' signal. Both take an API key.

const (
	maxAnswer  = 64 << 20
	restRefuse = 5 * time.Minute // UniFi locks an account after some wrong tries
)

// apiError is an answer with meta.rc = error, or a status that says no.
type apiError struct {
	Status int
	Code   string // api.err.NoPermission
}

func (e *apiError) Error() string {
	switch e.Code {
	case "api.err.NoPermission", "api.err.Forbidden":
		return "the UniFi account has no rights for this"
	case "api.err.NoSiteContext":
		return "the UniFi account does not see this site"
	case "api.err.UnknownDevice":
		return "the controller does not know this device"
	case "":
		if e.Status == http.StatusForbidden {
			return "the UniFi account has no rights for this"
		}
		return fmt.Sprintf("the controller answered %d %s", e.Status, http.StatusText(e.Status))
	}
	return "the controller answered " + e.Code
}

type client struct {
	base            *url.URL
	user, pass, key string
	http            *http.Client
	jar             jar

	mu      sync.Mutex
	known   bool // which shape it is
	unifiOS bool // UniFi OS
	in      bool
	gen     int // counts the logins, so that of many refused requests one logs in again
	csrf    string

	refused   error // the last login; it is not tried again for a while
	refusedAt time.Time
}

func newClient(t driver.Target) (*client, error) {
	host := strings.TrimSpace(t.Host)
	if host == "" {
		return nil, errors.New("address is required")
	}
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}
	base, err := url.Parse(host)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, fmt.Errorf("bad address %q", t.Host)
	}
	base = &url.URL{Scheme: base.Scheme, Host: base.Host}
	c := &client{base: base, user: strings.TrimSpace(t.String("username")), pass: t.Secrets["password"], key: strings.TrimSpace(t.Secrets["apiKey"])}
	if c.key == "" && (c.user == "" || c.pass == "") {
		return nil, errors.New("enter an API key, or a username and a password")
	}
	c.http = &http.Client{
		Transport: &http.Transport{
			Proxy:               nil, // see package rutos
			DialContext:         netx.Dialer().DialContext,
			TLSHandshakeTimeout: 8 * time.Second,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: !t.Bool("verifyTLS", false)}, //nolint:gosec
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	c.jar.reset()
	c.http.Jar = &c.jar
	return c, nil
}

// jar can be emptied while requests are on their way.
type jar struct {
	mu sync.RWMutex
	in http.CookieJar
}

func (j *jar) reset() {
	j.mu.Lock()
	j.in, _ = cookiejar.New(nil)
	j.mu.Unlock()
}

func (j *jar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mu.RLock()
	defer j.mu.RUnlock()
	j.in.SetCookies(u, cookies)
}

func (j *jar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.in.Cookies(u)
}

// get reads the "data" of an answer. Paths begin with /api/.
func (c *client) get(ctx context.Context, path string, out any) error {
	return c.call(ctx, http.MethodGet, path, nil, out)
}

func (c *client) call(ctx context.Context, method, path string, body, out any) error {
	status, data, err := c.raw(ctx, method, path, body)
	if err != nil {
		return err
	}
	return answer(status, data, out)
}

// raw sends a request with the login and gives the answer as it is.
func (c *client) raw(ctx context.Context, method, path string, body any) (int, []byte, error) {
	for attempt := 0; ; attempt++ {
		gen, prefix, csrf, err := c.signIn(ctx)
		if err != nil {
			return 0, nil, err
		}
		status, hdr, data, err := c.request(ctx, method, prefix+path, csrf, body)
		if err != nil {
			return 0, nil, err
		}
		if v := hdr.Get("X-Updated-Csrf-Token"); v != "" {
			c.mu.Lock()
			c.csrf = v
			c.mu.Unlock()
		}
		if status == http.StatusUnauthorized {
			if c.key != "" {
				err := fmt.Errorf("%w: the API key is not accepted", driver.ErrAuth)
				c.mu.Lock()
				c.refused, c.refusedAt = err, time.Now()
				c.mu.Unlock()
				return 0, nil, err
			}
			if attempt == 0 { // the session ran out
				c.mu.Lock()
				if c.gen == gen {
					c.in = false
				}
				c.mu.Unlock()
				continue
			}
			return 0, nil, fmt.Errorf("%w: the controller ends the session at once", driver.ErrAuth)
		}
		return status, data, nil
	}
}

func answer(status int, data []byte, out any) error {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return fmt.Errorf("%w: UniFi Network is not running on the console (%d)", driver.ErrUnreachable, status)
	}
	var env struct {
		Meta struct {
			RC  string `json:"rc"`
			Msg string `json:"msg"`
		} `json:"meta"`
		Data json.RawMessage `json:"data"`
	}
	err := json.Unmarshal(data, &env)
	if status >= 300 || (err == nil && env.Meta.RC == "error") {
		return &apiError{Status: status, Code: env.Meta.Msg}
	}
	if err != nil || env.Meta.RC == "" {
		return errors.New("this is not an answer of UniFi Network")
	}
	if out == nil || len(env.Data) == 0 {
		return nil
	}
	return json.Unmarshal(env.Data, out)
}

// signIn makes sure there is a login and tells how to send requests with it.
func (c *client) signIn(ctx context.Context) (gen int, prefix, csrf string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refused != nil {
		if time.Since(c.refusedAt) < restRefuse {
			return 0, "", "", c.refused
		}
		c.refused = nil
	}
	if !c.known {
		if err := c.look(ctx); err != nil {
			return 0, "", "", err
		}
	}
	if c.key == "" && !c.in {
		if err := c.login(ctx); err != nil {
			if errors.Is(err, driver.ErrAuth) {
				c.refused, c.refusedAt = err, time.Now()
			}
			return 0, "", "", err
		}
	}
	if c.unifiOS {
		prefix = "/proxy/network"
	}
	return c.gen, prefix, c.csrf, nil
}

var classicPage = regexp.MustCompile(`(?i)<base\s+href=["']/manage/`)

// look finds out which shape this is: a console shows its page at /, a Network Server sends one on to /manage.
func (c *client) look(ctx context.Context) error {
	status, _, page, err := c.request(ctx, http.MethodGet, "/", "", nil)
	if err != nil {
		return err
	}
	if status >= 500 {
		return fmt.Errorf("%w: the console answers %d", driver.ErrUnreachable, status)
	}
	c.unifiOS = status == http.StatusOK && !classicPage.Match(page)
	c.known = true
	return nil
}

func (c *client) login(ctx context.Context) error {
	path := "/api/login"
	if c.unifiOS {
		path = "/api/auth/login"
	}
	c.jar.reset() // an old cookie makes a console refuse a good password
	status, hdr, data, err := c.request(ctx, http.MethodPost, path, "",
		map[string]any{"username": c.user, "password": c.pass, "rememberMe": true})
	if err != nil {
		return err
	}
	low := strings.ToLower(string(data))
	switch {
	case status == http.StatusOK:
	case status == 499 || strings.Contains(low, "2fa") || strings.Contains(low, "mfa_auth_required"):
		return fmt.Errorf("%w: this account asks for a second factor. Use an API key, or a local account without it", driver.ErrAuth)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%w: too many tries, UniFi lets nobody in for some minutes", driver.ErrAuth)
	case status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("%w: wrong username or password", driver.ErrAuth)
	case status == http.StatusNotFound:
		return errors.New("no UniFi Network here. A Network Server on a computer usually needs :8443 after the address")
	case status >= 500:
		return fmt.Errorf("%w: the console answers %d", driver.ErrUnreachable, status)
	default:
		return &apiError{Status: status}
	}
	c.csrf = hdr.Get("X-Csrf-Token")
	if c.csrf == "" {
		c.csrf = c.tokenCSRF()
	}
	c.in = true
	c.gen++
	return nil
}

// tokenCSRF: older consoles only write it inside the TOKEN cookie, a JWT.
func (c *client) tokenCSRF() string {
	for _, k := range c.jar.Cookies(c.base) {
		if k.Name != "TOKEN" {
			continue
		}
		parts := strings.Split(k.Value, ".")
		if len(parts) != 3 {
			continue
		}
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
		if err != nil {
			continue
		}
		var claims struct {
			CSRF string `json:"csrfToken"`
		}
		_ = json.Unmarshal(b, &claims)
		return claims.CSRF
	}
	return ""
}

func (c *client) logout() {
	c.mu.Lock()
	in, unifiOS, csrf := c.in, c.unifiOS, c.csrf
	c.in = false
	c.mu.Unlock()
	if in {
		path := "/api/logout"
		if unifiOS {
			path = "/api/auth/logout"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, _, _ = c.request(ctx, http.MethodPost, path, csrf, map[string]any{})
	}
	c.http.CloseIdleConnections()
}

type patientKey struct{}

// patient lets a request take as long as ctx does: a large controller works minutes on a backup.
func patient(ctx context.Context) context.Context { return context.WithValue(ctx, patientKey{}, true) }

func (c *client) request(ctx context.Context, method, path, csrf string, body any) (int, http.Header, []byte, error) {
	limit := 30 * time.Second
	if ctx.Value(patientKey{}) != nil {
		limit = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/json, */*")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		req.Header.Set("X-Api-Key", c.key)
	} else if csrf != "" && method != http.MethodGet {
		req.Header.Set("X-Csrf-Token", csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return 0, nil, nil, ctx.Err()
		}
		if strings.Contains(err.Error(), "server gave HTTP response to HTTPS client") {
			return 0, nil, nil, fmt.Errorf("%w: no TLS on this port", driver.ErrUnreachable)
		}
		return 0, nil, nil, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	if len(data) > maxAnswer {
		return 0, nil, nil, errors.New("the answer is too large")
	}
	return resp.StatusCode, resp.Header, data, nil
}
