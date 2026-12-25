package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"nettoolbox/internal/drivers/unifi/unifitest"
	"nettoolbox/internal/topology"
	"nettoolbox/internal/users"
)

func TestTopology(t *testing.T) {
	s := newSite(t)
	mock := httptest.NewTLSServer(&unifitest.Server{User: "admin", Password: "pw"})
	defer mock.Close()
	admin := s.member(users.User{Name: "Anna", Role: admin})
	op := s.member(users.User{Name: "Oleg", Role: operator})
	vera := s.member(users.User{Name: "Vera", Role: viewer})
	part := s.member(users.User{Name: "Petro", Role: operator, Limited: true, Sites: []string{"Office"}})

	var ctl struct{ ID string }
	json.Unmarshal([]byte(admin.call("POST", "/api/v1/devices", `{"driver":"unifi","name":"Console","host":"`+strings.TrimPrefix(mock.URL, "https://")+`","config":{"username":"admin"},"secrets":{"password":"pw"}}`, 201)), &ctl)
	b := admin.call("POST", "/api/v1/devices/"+ctl.ID+"/managed", `{"devices":[{"ref":"default/`+unifitest.Gateway+`","site":"Office"},{"ref":"default/`+unifitest.Core+`","site":"Office"},{"ref":"default/74:ac:b9:00:02:01","site":"Yard"}]}`, 201)
	var made []struct{ ID, Name string }
	if json.Unmarshal([]byte(b), &made); len(made) != 3 {
		t.Fatal(b)
	}
	for _, d := range made {
		admin.call("POST", "/api/v1/devices/"+d.ID+"/poll", "", 200)
	}
	read := func(c *client, method, path string) (g topologyView) {
		t.Helper()
		if err := json.Unmarshal([]byte(c.call(method, path, "", 200)), &g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	between := func(g topologyView, a, b string) *topology.Link {
		for _, l := range g.Links {
			if topology.PairKey(l.A, l.B) == topology.PairKey(a, b) {
				return &l
			}
		}
		return nil
	}
	gw, core, ap := made[0].ID, made[1].ID, made[2].ID
	g := read(vera, "POST", "/api/v1/topology/poll")
	if l := between(g, gw, core); l == nil || l.PortA == "" || l.PortB == "" {
		t.Errorf("%+v", g.Graph)
	}
	if between(g, core, ap) == nil || strings.Contains(vera.call("GET", "/api/v1/topology", "", 200), ctl.ID) {
		t.Errorf("%+v", g.Graph)
	}
	if b := part.call("GET", "/api/v1/topology", "", 200); strings.Contains(b, ap) || !strings.Contains(b, gw) || strings.Contains(b, "74:ac:b9:00:02:01") {
		t.Error(b)
	}

	link := `{"a":"` + gw + `","b":"` + ap + `","kind":"wireless","note":"spare"}`
	vera.call("POST", "/api/v1/topology/links", link, 403)
	part.call("POST", "/api/v1/topology/links", link, 400)
	op.call("POST", "/api/v1/topology/links", `{"a":"`+gw+`","b":"`+ctl.ID+`"}`, 400)
	var d topology.Drawn
	json.Unmarshal([]byte(op.call("POST", "/api/v1/topology/links", link, 201)), &d)
	if l := between(read(vera, "GET", "/api/v1/topology"), gw, ap); l == nil || l.Drawn != d.ID || l.Note != "spare" {
		t.Errorf("%+v", l)
	}
	part.call("DELETE", "/api/v1/topology/links/"+d.ID, "", 404)
	op.call("DELETE", "/api/v1/topology/links/"+d.ID, "", 204)

	key := topology.PairKey(gw, core)
	part.call("PUT", "/api/v1/topology/hidden", `{"key":"`+key+`","hide":true}`, 403)
	op.call("PUT", "/api/v1/topology/hidden", `{"key":"`+gw+`","hide":true}`, 404) // a device of the list
	op.call("PUT", "/api/v1/topology/hidden", `{"key":"`+key+`","hide":true}`, 204)
	if g := read(op, "GET", "/api/v1/topology"); between(g, gw, core) != nil || len(g.Hidden) != 1 {
		t.Errorf("%+v", g)
	}
	op.call("PUT", "/api/v1/topology/hidden", `{"key":"`+key+`","hide":false}`, 204)

	at := func(view string) string { return `{"view":"` + view + `","at":{"` + gw + `":{"x":10,"y":20}}}` }
	vera.call("PUT", "/api/v1/topology/layout", at(""), 403)
	part.call("PUT", "/api/v1/topology/layout", at(""), 403)
	part.call("PUT", "/api/v1/topology/layout", at("Yard"), 403)
	part.call("PUT", "/api/v1/topology/layout", at("Office"), 204)
	if g := read(vera, "GET", "/api/v1/topology?view=Office"); g.Layout[gw].X != 10 || len(read(vera, "GET", "/api/v1/topology").Layout) != 0 {
		t.Errorf("%+v", g.Layout)
	}
}
