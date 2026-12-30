package server

import (
	"encoding/json"
	"strings"
	"testing"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/users"
)

func TestDeviceFields(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	anna := s.client().login("Anna", pw)
	oleg := s.member(users.User{Name: "Oleg", Role: operator, Limited: true, Sites: []string{"Lviv"}})
	field := func(body string, want int) fieldView {
		var f fieldView
		if err := json.Unmarshal([]byte(anna.call("POST", "/api/v1/fields", body, want)), &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	a, b := field(`{"name":"Contract","type":"text"}`, 200), field(`{"name":"Plan","type":"choice","options":["Gold"],"column":true}`, 200)
	field(`{"name":"plan","type":"text"}`, 400)
	field(`{"id":"x","name":"Other","type":"text"}`, 404)
	oleg.call("POST", "/api/v1/fields", `{"name":"Mine","type":"text"}`, 403)
	oleg.call("DELETE", "/api/v1/fields/"+a.ID, "", 403)
	oleg.call("PUT", "/api/v1/fields/order", `{"ids":[]}`, 403)

	made := anna.call("POST", "/api/v1/devices", `{"driver":"plain","host":"a.lan","name":"A","site":"Office","group":"Roof","fields":{"`+a.ID+`":"77-secret"}}`, 201)
	if !strings.Contains(made, `"group":"Roof"`) || !strings.Contains(made, "77-secret") {
		t.Error(made)
	}
	mine, err := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: "m.lan", Name: "M", Site: "Lviv"})
	if err != nil {
		t.Fatal(err)
	}
	anna.call("POST", "/api/v1/devices/labels", `{"ids":["`+mine.ID+`"],"group":"Cellar","fields":{"`+b.ID+`":"gold"}}`, 200)
	if x := anna.call("POST", "/api/v1/devices/labels", `{"ids":["`+mine.ID+`"],"fields":{"`+b.ID+`":"tin"}}`, 400); !strings.Contains(x, "not one of Gold") {
		t.Error(x)
	}
	if x := oleg.call("GET", "/api/v1/devices", "", 200); !strings.Contains(x, `"Gold"`) || !strings.Contains(x, "Cellar") || strings.Contains(x, "77-secret") || strings.Contains(x, "Roof") {
		t.Error(x)
	}
	// How many devices have a value would tell of devices that are not theirs.
	if x := oleg.call("GET", "/api/v1/fields", "", 200); !strings.Contains(x, "Contract") || strings.Contains(x, `"used":1`) {
		t.Error(x)
	}
	if x := anna.call("GET", "/api/v1/fields", "", 200); strings.Count(x, `"used":1`) != 2 {
		t.Error(x)
	}

	anna.call("PUT", "/api/v1/fields/order", `{"ids":["`+b.ID+`","`+a.ID+`"]}`, 204)
	if x := anna.call("GET", "/api/v1/fields", "", 200); strings.Index(x, "Plan") > strings.Index(x, "Contract") {
		t.Error(x)
	}
	anna.call("DELETE", "/api/v1/fields/"+a.ID, "", 204)
	anna.call("DELETE", "/api/v1/fields/"+a.ID, "", 404)
	if x := anna.call("GET", "/api/v1/devices", "", 200); strings.Contains(x, "77-secret") {
		t.Error("the values stay")
	}

	// A template for groups tells somebody limited only of their own.
	body := `{"name":"T","driver":"plain","groups":[{"site":"Lviv","name":"Cellar"},{"site":"Office","name":"Roof"}],"sections":[{"path":"/snmp","menu":["SNMP"],"title":"SNMP","kind":"single","values":{"a":"b"}}]}`
	anna.call("POST", "/api/v1/templates", body, 201)
	if x := oleg.call("GET", "/api/v1/templates", "", 200); !strings.Contains(x, "Cellar") || strings.Contains(x, "Roof") || strings.Contains(x, "Office") {
		t.Error(x)
	}
}
