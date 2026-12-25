package server

import (
	"encoding/json"
	"strings"
	"testing"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/users"
)

func TestTemplates(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	anna := s.client().login("Anna", pw)
	add := func(name, where string) string {
		d, err := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: strings.ToLower(name) + ".lan", Name: name, Site: where})
		if err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	mine, other := add("Mine", "Lviv"), add("Other", "Office")
	oleg := s.member(users.User{Name: "Oleg", Role: operator, Limited: true, Sites: []string{"Lviv"}})

	body := func(name, scope string) string {
		return `{"name":"` + name + `","driver":"plain",` + scope + `,"sections":[{"path":"/snmp","menu":["SNMP"],"title":"SNMP","kind":"single","values":{"community":"hush-hush"}}]}`
	}
	var both, theirs templates.Template
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/templates", body("Both", `"sites":["Lviv","Office"]`), 201)), &both)
	json.Unmarshal([]byte(anna.call("POST", "/api/v1/templates", body("Theirs", `"sites":["Office"]`), 201)), &theirs)
	anna.call("POST", "/api/v1/templates", body("both", `"all":true`), 400)
	oleg.call("POST", "/api/v1/templates", body("Mine", `"sites":["Lviv"]`), 403)
	oleg.call("DELETE", "/api/v1/templates/"+both.ID, "", 403)

	l := oleg.call("GET", "/api/v1/templates", "", 200)
	one := oleg.call("GET", "/api/v1/templates/"+both.ID, "", 200)
	for _, b := range []string{l, one} {
		if !strings.Contains(b, mine) || strings.Contains(b, other) || strings.Contains(b, "Office") || strings.Contains(b, "Theirs") {
			t.Error(b)
		}
	}
	if strings.Contains(l, "hush") {
		t.Error("the list tells values")
	}
	oleg.call("GET", "/api/v1/templates/"+theirs.ID, "", 404)
	oleg.call("GET", "/api/v1/templates/"+both.ID+"/found/"+other, "", 404)
	oleg.call("GET", "/api/v1/templates/"+both.ID+"/found/"+mine, "", 200)
	oleg.call("POST", "/api/v1/templates/"+both.ID+"/check", `{"devices":["`+other+`"]}`, 404)
	anna.call("POST", "/api/v1/templates/"+both.ID+"/check", `{"devices":["`+other+`"]}`, 400) // it does not answer

	job := func(id, dev string) string {
		return `{"kind":"template","template":"` + id + `","devices":["` + dev + `"]}`
	}
	if b := oleg.call("POST", "/api/v1/jobs", job(both.ID, mine), 200); !strings.Contains(b, `"title":"Both"`) || !strings.Contains(b, `"rev":1`) {
		t.Error(b)
	}
	oleg.call("POST", "/api/v1/jobs", job(theirs.ID, mine), 400)
	anna.call("POST", "/api/v1/jobs", job("x", mine), 400)

	anna.call("PUT", "/api/v1/templates/"+both.ID, `{"rev":1,`+body("Renamed", `"all":true`)[1:], 200)
	anna.call("PUT", "/api/v1/templates/"+both.ID, `{"rev":1,`+body("Late", `"all":true`)[1:], 400)
	anna.call("PUT", "/api/v1/templates/schedule", `{"every":6}`, 204)
	anna.call("DELETE", "/api/v1/templates/"+both.ID, "", 204)
	anna.call("GET", "/api/v1/templates/"+both.ID, "", 404)
	if b := anna.call("GET", "/api/v1/audit", "", 200); !strings.Contains(b, "Renamed") || strings.Contains(b, "hush") {
		t.Error(b)
	}
}
