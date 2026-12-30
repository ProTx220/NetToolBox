package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nettoolbox/internal/inventory"
	"nettoolbox/internal/tiles"
	"nettoolbox/internal/users"
)

func TestPlaces(t *testing.T) {
	s := newSite(t)
	if _, err := s.s.opt.Users.Setup("Anna", pw); err != nil {
		t.Fatal(err)
	}
	anna := s.client().login("Anna", pw)
	oleg := s.member(users.User{Name: "Oleg", Role: operator, Limited: true, Sites: []string{"Lviv"}})
	ids := map[string]string{}
	for host, site := range map[string]string{"l.lan": "Lviv", "o.lan": "Office"} {
		d, err := s.s.opt.Store.Create(inventory.Input{Driver: "plain", Host: host, Name: host, Site: site})
		if err != nil {
			t.Fatal(err)
		}
		ids[host] = d.ID
	}
	anna.call("PUT", "/api/v1/places", `{"site":"Lviv","place":"49.84, 24.03"}`, 204)
	anna.call("PUT", "/api/v1/places", `{"site":"Office","place":"50.45, 30.52"}`, 204)
	anna.call("PUT", "/api/v1/places", `{"site":"Nowhere","place":"1, 2"}`, 400)
	anna.call("PUT", "/api/v1/places", `{"site":"Office","place":"here"}`, 400)
	anna.call("PUT", "/api/v1/places", `{"device":"`+ids["o.lan"]+`","place":"50.46, 30.53"}`, 204)
	anna.call("PUT", "/api/v1/places", `{"device":"x","place":""}`, 404)
	if x := anna.call("GET", "/api/v1/devices", "", 200); !strings.Contains(x, `"place":{"lat":50.46,"lon":30.53}`) {
		t.Error(x)
	}
	oleg.call("PUT", "/api/v1/places", `{"site":"Lviv","place":""}`, 403)
	oleg.call("PUT", "/api/v1/places/base", `{"source":""}`, 403)

	pic := "\x89PNG\r\n\x1a\nmap"
	land := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("the cookie of a user went to the map server")
		}
		fmt.Fprint(w, pic)
	}))
	defer land.Close()
	oleg.call("GET", "/api/v1/tiles/0/0/0", "", 404)
	conf, _ := json.Marshal(tiles.Settings{Source: tiles.Own, URL: land.URL + "/{z}/{x}/{y}?key=s3cret", By: "Our maps"})
	anna.call("PUT", "/api/v1/places/base", string(conf), 200)
	anna.call("PUT", "/api/v1/places/base", `{"source":"own","url":"nothing"}`, 400)
	if x := oleg.call("GET", "/api/v1/tiles/0/0/0", "", 200); x != pic {
		t.Errorf("%q", x)
	}
	oleg.call("GET", "/api/v1/tiles/0/0/x", "", 404)
	oleg.call("GET", "/api/v1/tiles/0/0/1", "", 404)
	x := oleg.call("GET", "/api/v1/places", "", 200)
	if !strings.Contains(x, "49.84") || !strings.Contains(x, "Our maps") {
		t.Error(x)
	}
	for _, secret := range []string{"Office", "50.45", "s3cret", "settings"} {
		if strings.Contains(x, secret) {
			t.Errorf("%s is told: %s", secret, x)
		}
	}
	if x := anna.call("GET", "/api/v1/places", "", 200); !strings.Contains(x, "Office") || !strings.Contains(x, "s3cret") {
		t.Error(x)
	}
	if x := anna.call("GET", "/api/v1/audit", "", 200); !strings.Contains(x, "Changed where something stands") || strings.Contains(x, "s3cret") {
		t.Error(x)
	}
}
