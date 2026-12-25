package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	_ "nettoolbox/internal/drivers/uisp"
	"nettoolbox/internal/drivers/uisp/uisptest"
	"nettoolbox/internal/users"
)

func TestUISPDevices(t *testing.T) {
	s := newSite(t)
	srv := &uisptest.Server{Token: "secret-token"}
	mock := httptest.NewTLSServer(srv)
	defer mock.Close()
	admin := s.member(users.User{Name: "Anna", Role: admin})
	op := s.member(users.User{Name: "Oleg", Role: operator})
	vera := s.member(users.User{Name: "Vera", Role: viewer})

	var ctl struct{ ID string }
	b := admin.call("POST", "/api/v1/devices", `{"driver":"uisp","name":"UISP","host":"`+strings.TrimPrefix(mock.URL, "https://")+`","secrets":{"apiKey":"secret-token"}}`, 201)
	if err := json.Unmarshal([]byte(b), &ctl); err != nil || strings.Contains(b, "secret-token") {
		t.Fatal(b, err)
	}
	path := "/api/v1/devices/" + ctl.ID
	b = vera.call("GET", path+"/managed", "", 200)
	if strings.Count(b, `"ref"`) != 13 || !strings.Contains(b, `"customer":"Customer 001"`) || strings.Contains(b, uisptest.Found) {
		t.Error(b)
	}
	var made []struct{ ID, Name, Host string }
	b = admin.call("POST", path+"/managed", `{"devices":[{"ref":"`+uisptest.AP+`","site":"Tower"},{"ref":"`+uisptest.Mail+`"}]}`, 201)
	if err := json.Unmarshal([]byte(b), &made); err != nil || len(made) != 2 || made[0].Name != "ap-north" || made[0].Host != "10.20.0.3" {
		t.Fatal(b, err)
	}
	ap := "/api/v1/devices/" + made[0].ID
	if b := vera.call("GET", ap+"/clients", "", 200); !strings.Contains(b, "Home 001") {
		t.Error(b)
	}
	if b := vera.call("GET", ap+"/neighbors", "", 200); !strings.Contains(b, "sw-north") {
		t.Error(b)
	}
	if b := vera.call("GET", path+"/log?limit=50", "", 200); !strings.Contains(b, "is disconnected") {
		t.Error(b)
	}
	op.call("POST", ap+"/clients/block", `{"mac":"24:5a:4c:00:00:65"}`, 404) // UISP has no such thing
	vera.call("POST", ap+"/reboot", "", 403)
	op.call("POST", ap+"/reboot", "", 204)
	if len(srv.Restarted) != 1 {
		t.Error(srv.Restarted)
	}
}
