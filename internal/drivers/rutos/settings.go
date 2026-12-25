package rutos

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
)

var _ driver.Configurable = (*session)(nil)

// The settings pages come from the API specification of the router's own model and firmware.
type specState struct {
	mu       sync.Mutex
	spec     *Spec
	model    string
	firmware string
	tree     *config.Tree
}

func (s *session) spec(ctx context.Context) (*Spec, string, error) {
	s.st.mu.Lock()
	defer s.st.mu.Unlock()
	if s.st.spec != nil {
		return s.st.spec, s.st.model, nil
	}
	f, err := s.readFacts(ctx) // not Facts(): it takes the same lock
	if err != nil {
		return nil, "", err
	}
	sp, err := loadSpec(ctx, f.Model, f.Firmware)
	if err != nil {
		return nil, "", err
	}
	s.st.spec, s.st.model, s.st.firmware, s.st.tree = sp, f.Model, f.Firmware, nil
	return sp, f.Model, nil
}

func (s *session) ConfigTree(ctx context.Context) (*config.Tree, error) {
	sp, model, err := s.spec(ctx)
	if err != nil {
		return nil, err
	}
	s.st.mu.Lock()
	defer s.st.mu.Unlock()
	if s.st.tree == nil {
		s.st.tree = sp.Tree(model)
	}
	return s.st.tree, nil
}

func (s *session) ConfigPage(ctx context.Context, menu []string) (*config.Page, error) {
	sp, model, err := s.spec(ctx)
	if err != nil {
		return nil, err
	}
	p, ok := sp.Page(menu, model)
	if !ok {
		return nil, errors.New("no such settings page")
	}
	return p, nil
}

// apiPath: section paths are relative to /api, as in the specification.
func apiPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "..") || strings.ContainsAny(p, "{}?#") {
		return "", errors.New("bad settings path")
	}
	return "/api" + p, nil
}

func (s *session) ConfigRead(ctx context.Context, path string, allOptions bool) (any, error) {
	p, err := apiPath(path)
	if err != nil {
		return nil, err
	}
	if allOptions {
		p += "?all_options=1"
	}
	var v any
	if err := s.c.do(ctx, http.MethodGet, p, nil, &v); err != nil {
		return nil, settingsError(err)
	}
	return v, nil
}

func (s *session) ConfigWrite(ctx context.Context, method, path string, data any) (any, error) {
	p, err := apiPath(path)
	if err != nil {
		return nil, err
	}
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return nil, errors.New("bad method")
	}
	var body any = map[string]any{}
	if data != nil {
		body = map[string]any{"data": data}
	}
	var v any
	if err := s.c.do(ctx, method, p, body, &v); err != nil {
		return nil, settingsError(err)
	}
	return v, nil
}

// settingsError: a missing package reads "not installed"; validation errors keep their fields.
func settingsError(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) {
		return err
	}
	if ae.notImplemented() {
		return config.ErrNotInstalled
	}
	if len(ae.Fields) > 0 && ae.Status != 401 {
		return &config.WriteError{Message: ae.Message, Fields: ae.Fields}
	}
	return err
}
