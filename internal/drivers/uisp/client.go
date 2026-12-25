package uisp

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
	root       = "/nms/api/v2.1"
	maxAnswer  = 256 << 20       // a provider's network with every interface of it
	restRefuse = 5 * time.Minute // a wrong password is not tried again and again
)

// apiError is an answer that says no.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	switch {
	case e.Status == http.StatusForbidden:
		return "the UISP account or token has no rights for this"
	case e.Status == http.StatusTooManyRequests:
		return "UISP asks for fewer requests; NetToolBox goes on in a moment"
	case e.Message != "":
		return "UISP answered: " + e.Message
	}
	return fmt.Sprintf("UISP answered %d %s", e.Status, http.StatusText(e.Status))
}

type client struct {
	base       *url.URL
	user, pass string
	fixed      string // an API token instead of an account
	http       *http.Client

	mu        sync.Mutex
	token     string
	refused   error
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
	c := &client{base: &url.URL{Scheme: base.Scheme, Host: base.Host}, user: strings.TrimSpace(t.String("username")),
		pass: t.Secrets["password"], fixed: strings.TrimSpace(t.Secrets["apiKey"])}
	if c.fixed == "" && (c.user == "" || c.pass == "") {
		return nil, errors.New("enter an API token, or a username and a password")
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
	return c, nil
}

func (c *client) get(ctx context.Context, path string, out any) error {
	return c.call(ctx, http.MethodGet, path, nil, out)
}

func (c *client) call(ctx context.Context, method, path string, body, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := c.signIn(ctx)
		if err != nil {
			return err
		}
		status, _, data, err := c.request(ctx, method, path, token, body)
		if err != nil {
			return err
		}
		if status == http.StatusUnauthorized {
			if c.fixed != "" {
				return c.refuse(fmt.Errorf("%w: the API token is not accepted", driver.ErrAuth))
			}
			if attempt == 0 { // the session ran out
				c.mu.Lock()
				if c.token == token {
					c.token = ""
				}
				c.mu.Unlock()
				continue
			}
			return fmt.Errorf("%w: UISP ends the session at once", driver.ErrAuth)
		}
		return answer(status, data, out)
	}
}

func answer(status int, data []byte, out any) error {
	switch {
	case status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout:
		return fmt.Errorf("%w: UISP is not running on the server (%d)", driver.ErrUnreachable, status)
	case status >= 300:
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if len(e.Message) > 200 {
			e.Message = ""
		}
		return &apiError{Status: status, Message: e.Message}
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("this is not an answer of UISP")
	}
	return nil
}

func (c *client) refuse(err error) error {
	c.mu.Lock()
	c.refused, c.refusedAt = err, time.Now()
	c.mu.Unlock()
	return err
}

// signIn gives the token requests carry.
func (c *client) signIn(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refused != nil {
		if time.Since(c.refusedAt) < restRefuse {
			return "", c.refused
		}
		c.refused = nil
	}
	if c.fixed != "" {
		return c.fixed, nil
	}
	if c.token != "" {
		return c.token, nil
	}
	status, hdr, data, err := c.request(ctx, http.MethodPost, "/user/login", "",
		map[string]any{"username": c.user, "password": c.pass, "sessionTimeout": int(time.Hour / time.Millisecond)})
	if err != nil {
		return "", err
	}
	switch {
	case status < 300 && hdr.Get("X-Auth-Token") != "":
		c.token = hdr.Get("X-Auth-Token")
		return c.token, nil
	case status < 300: // it goes on with a code from an app
		err = fmt.Errorf("%w: this account asks for a second factor. Use an API token, or an account without it", driver.ErrAuth)
	case status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden:
		err = fmt.Errorf("%w: wrong username or password", driver.ErrAuth)
	case status == http.StatusTooManyRequests:
		err = fmt.Errorf("%w: too many tries, UISP lets nobody in for a while", driver.ErrAuth)
	case status == http.StatusNotFound:
		return "", errors.New("no UISP at this address")
	default:
		return "", answer(status, data, nil)
	}
	c.refused, c.refusedAt = err, time.Now()
	return "", err
}

func (c *client) logout() {
	c.mu.Lock()
	token := c.token
	c.token = ""
	c.mu.Unlock()
	if token != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, _, _ = c.request(ctx, http.MethodPost, "/user/logout", token, map[string]any{})
	}
	c.http.CloseIdleConnections()
}

func (c *client) request(ctx context.Context, method, path, token string, body any) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchLimit)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+root+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("X-Auth-Token", token)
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
