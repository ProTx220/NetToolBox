package rutos

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
)

// RutOS 7.x JSON API: POST /api/login gives a bearer token (about 5 minutes); every answer is an
// envelope {"success", "data", "errors": [{code, error, source, section}]}.

// APIError is a RutOS answer with success = false.
type APIError struct {
	Status  int
	Code    int // first RutOS error code: 120/121 auth, 122 not implemented (package not installed)
	Message string
	Fields  []config.FieldError // validation messages; Field = the "source" field name when given
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("%s (code %d)", e.Message, e.Code)
	}
	return e.Message
}

func (e *APIError) notImplemented() bool { return e.Code == 122 || e.Status == 404 || e.Status == 501 }

type client struct {
	base *url.URL
	user string
	pass string
	http *http.Client

	mu       sync.Mutex
	token    string
	deadline time.Time
}

func newClient(t driver.Target) (*client, error) {
	host := strings.TrimSpace(t.Host)
	if host == "" {
		return nil, errors.New("address is required")
	}
	scheme := "https"
	if !t.Bool("https", true) {
		scheme = "http"
	}
	if !strings.Contains(host, "://") {
		host = scheme + "://" + host
	}
	base, err := url.Parse(host)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("bad address %q", t.Host)
	}
	base.Path = ""

	tr := &http.Transport{
		// Devices are on the managed network: never through a system proxy (WPAD lookups can stall logins).
		Proxy:               nil,
		DialContext:         netx.Dialer().DialContext,
		TLSHandshakeTimeout: 8 * time.Second,
		// RutOS ships a self-signed certificate; checking it is opt-in per device.
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: !t.Bool("verifyTLS", false)}, //nolint:gosec
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	return &client{
		base: base,
		user: t.String("username"),
		pass: t.Secrets["password"],
		http: &http.Client{Transport: tr}, // deadlines come from the context, see request()
	}, nil
}

// do sends one request and returns the "data" member.
func (c *client) do(ctx context.Context, method, path string, body any, out any) error {
	return c.authed(ctx, func(tok string) error { return c.raw(ctx, method, path, tok, body, out) })
}

// authed runs fn with a session token. A rejected token is renewed once.
func (c *client) authed(ctx context.Context, fn func(token string) error) error {
	for attempt := 0; ; attempt++ {
		tok, err := c.session(ctx)
		if err != nil {
			return err
		}
		err = fn(tok)
		var ae *APIError
		if attempt == 0 && errors.As(err, &ae) && (ae.Status == 401 || ae.Code == 120 || ae.Code == 121) {
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
			continue
		}
		return err
	}
}

// download runs a command that answers with a file (backup, troubleshoot pack).
func (c *client) download(ctx context.Context, path string, body any) (driver.File, error) {
	var f driver.File
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return f, err
		}
		payload = b
	}
	err := c.authed(ctx, func(tok string) error {
		status, hdr, data, err := c.request(ctx, http.MethodPost, path, tok, "application/json", payload)
		if err != nil {
			return err
		}
		ct := hdr.Get("Content-Type")
		if status >= 300 || strings.Contains(ct, "json") {
			if _, err := parseEnvelope(status, data, path); err != nil {
				return err
			}
			return errors.New("the device answered without a file")
		}
		if len(data) == 0 {
			return errors.New("the device answered with an empty file")
		}
		f = driver.File{ContentType: ct, Data: data}
		if _, params, err := mime.ParseMediaType(hdr.Get("Content-Disposition")); err == nil {
			f.Name = filepath.Base(params["filename"])
			if f.Name == "." {
				f.Name = ""
			}
		}
		return nil
	})
	return f, err
}

// upload sends plain fields and files as multipart/form-data.
func (c *client) upload(ctx context.Context, path string, fields map[string]string, files map[string]driver.File, out any) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return err
		}
	}
	for k, f := range files {
		w, err := mw.CreateFormFile(k, f.Name)
		if err != nil {
			return err
		}
		if _, err := w.Write(f.Data); err != nil {
			return err
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}
	return c.authed(ctx, func(tok string) error {
		status, _, data, err := c.request(ctx, http.MethodPost, path, tok, mw.FormDataContentType(), buf.Bytes())
		if err != nil {
			return err
		}
		raw, err := parseEnvelope(status, data, path)
		if err != nil || out == nil || len(raw) == 0 {
			return err
		}
		return json.Unmarshal(raw, out)
	})
}

func (c *client) session(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.deadline) {
		return c.token, nil
	}
	var data struct {
		Token   string `json:"token"`
		Expires int    `json:"expires"`
	}
	err := c.raw(ctx, http.MethodPost, "/api/login", "", map[string]string{"username": c.user, "password": c.pass}, &data)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 401 || ae.Code == 120 || ae.Code == 121) {
		return "", fmt.Errorf("%w: %s", driver.ErrAuth, ae.Message)
	}
	if err != nil {
		return "", err
	}
	if data.Token == "" {
		return "", errors.New("login answer has no token")
	}
	if data.Expires <= 0 {
		data.Expires = 299
	}
	c.token = data.Token
	// Renew a bit before the router drops it.
	c.deadline = time.Now().Add(time.Duration(max(10, data.Expires-15)) * time.Second)
	return c.token, nil
}

func (c *client) logout() {
	c.mu.Lock()
	tok := c.token
	c.token = ""
	c.mu.Unlock()
	if tok == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.raw(ctx, http.MethodPost, "/api/logout", tok, map[string]any{}, nil)
}

func (c *client) raw(ctx context.Context, method, path, token string, body any, out any) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = b
	}
	status, _, data, err := c.request(ctx, method, path, token, "application/json", payload)
	if err != nil {
		return err
	}
	raw, err := parseEnvelope(status, data, path)
	if err != nil || out == nil || len(raw) == 0 {
		return err
	}
	return json.Unmarshal(raw, out)
}

const maxAnswer = 128 << 20 // troubleshoot packs and backups are the big ones

func (c *client) request(ctx context.Context, method, path, token, contentType string, payload []byte) (int, http.Header, []byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "*/*")
	if payload != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return 0, nil, nil, ctx.Err()
		}
		return 0, nil, nil, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
	}
	if len(data) > maxAnswer {
		return 0, nil, nil, errors.New("the answer is too large") // never hand out a cut-off file
	}
	return resp.StatusCode, resp.Header, data, nil
}

// parseEnvelope returns the "data" member, or the device's error.
func parseEnvelope(status int, b []byte, path string) (json.RawMessage, error) {
	var env struct {
		Success *bool           `json:"success"`
		Data    json.RawMessage `json:"data"`
		Errors  []struct {
			Code   int    `json:"code"`
			Error  string `json:"error"`
			Source string `json:"source"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		if status >= 400 {
			return nil, &APIError{Status: status, Message: http.StatusText(status)}
		}
		if len(b) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("not a RutOS answer from %s (is this a Teltonika router?)", path)
	}
	ok := status < 300
	if env.Success != nil {
		ok = ok && *env.Success
	}
	if ok {
		return env.Data, nil
	}
	ae := &APIError{Status: status, Message: http.StatusText(status)}
	var msgs []string
	for _, e := range env.Errors {
		if ae.Code == 0 {
			ae.Code = e.Code
		}
		fe := config.FieldError{Message: e.Error}
		msg := e.Error
		if e.Source != "" && e.Source != "Request" {
			fe.Field = e.Source
			msg += " [" + e.Source + "]"
		}
		ae.Fields = append(ae.Fields, fe)
		msgs = append(msgs, msg)
	}
	if len(msgs) > 0 {
		ae.Message = strings.Join(msgs, "; ")
	}
	return nil, ae
}
