package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
)

type undoer struct {
	refuse, lost error
	log          []string
}

func (u *undoer) CanCutOff(p []string) bool { return len(p) == 0 || p[0] != "/system/identity" }
func (u *undoer) ArmUndo(context.Context) (driver.Undo, error) {
	u.log = append(u.log, "arm")
	return u, u.refuse
}
func (u *undoer) Extend(context.Context) error { return nil }
func (u *undoer) Keep(context.Context) error {
	u.log = append(u.log, "keep")
	return u.lost
}

func TestGuarded(t *testing.T) {
	no := &config.WriteError{Message: "No"}
	for name, c := range map[string]struct {
		dev    undoer
		paths  []string
		change error
		log    string
		code   int
		body   string
	}{
		"kept":                    {undoer{}, []string{"/ip/address"}, nil, "arm change keep", 200, ""},
		"harmless":                {undoer{}, []string{"/system/identity"}, nil, "change", 200, ""},
		"without":                 {undoer{}, nil, nil, "change", 200, ""},
		"refused":                 {undoer{refuse: errors.New("no room")}, []string{"/ip/address"}, nil, "arm", 409, `"noUndo":true`},
		"a mistake in it is told": {undoer{}, []string{"/ip/address"}, no, "arm change keep", 422, `"error":"No"`},
		"cut off, whatever the change said": {undoer{lost: &driver.UndoneError{In: 90e9, Reason: driver.ErrUnreachable}}, []string{"/ip/address"},
			driver.ErrUnreachable, "arm change keep", 502, `in about 2 min`},
	} {
		_, err := guarded(t.Context(), &c.dev, c.paths, func(context.Context) (any, error) {
			c.dev.log = append(c.dev.log, "change")
			return nil, c.change
		})
		w := httptest.NewRecorder()
		if err != nil {
			writeDeviceError(w, err)
		}
		if got := strings.Join(c.dev.log, " "); got != c.log || w.Code != c.code || !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s: %s, %d %s", name, got, w.Code, w.Body)
		}
	}
}
