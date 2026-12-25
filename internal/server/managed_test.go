package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	_ "nettoolbox/internal/drivers/unifi"
	"nettoolbox/internal/drivers/unifi/unifitest"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/users"
)

func TestControllerDevices(t *testing.T) {
	s := newSite(t)
	mock := httptest.NewTLSServer(&unifitest.Server{Key: "secret-key"})
	defer mock.Close()
	admin := s.member(users.User{Name: "Anna", Role: admin})
	op := s.member(users.User{Name: "Oleg", Role: operator})
	lviv := s.member(users.User{Name: "Lesia", Role: operator, Limited: true, Sites: []string{"Lviv"}})

	var ctl struct{ ID string }
	b := admin.call("POST", "/api/v1/devices", `{"driver":"unifi","name":"Console","host":"`+strings.TrimPrefix(mock.URL, "https://")+`","secrets":{"apiKey":"secret-key"}}`, 201)
	if err := json.Unmarshal([]byte(b), &ctl); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/devices/" + ctl.ID + "/managed"
	type row struct{ Ref, Known, Name, Site string }
	list := func(c *client) (l []row) {
		if err := json.Unmarshal([]byte(c.call("GET", path, "", 200)), &l); err != nil {
			t.Fatal(err)
		}
		return
	}
	if l := list(op); len(l) != 9 || l[0].Known != "" {
		t.Fatalf("%+v", l)
	}
	lviv.call("GET", path, "", 404) // a controller of no site
	hall := "default/" + unifitest.HallAP
	add := `{"devices":[{"ref":"` + hall + `","site":"Lviv"},{"ref":"default/` + unifitest.Core + `","site":"Odesa"}],"tags":["unifi"]}`
	op.call("POST", path, add, 403)
	admin.call("POST", path, `{"devices":[{"ref":"default/00:00:00:00:00:00"}]}`, 409)
	admin.call("POST", path, `{"devices":[]}`, 400)

	var made []struct{ ID, Name, Host, Parent, Site string }
	if err := json.Unmarshal([]byte(admin.call("POST", path, add, 201)), &made); err != nil || len(made) != 2 {
		t.Fatal(made, err)
	}
	if d := made[0]; d.Name != "Hall AP" || d.Host != "10.10.0.20" || d.Parent != ctl.ID || d.Site != "Lviv" {
		t.Errorf("%+v", d)
	}
	known := 0
	for _, r := range list(op) {
		if r.Known != "" {
			known++
		}
	}
	if known != 2 {
		t.Errorf("%d known", known)
	}
	if b := admin.call("POST", path, add, 201); strings.TrimSpace(b) != "[]" { // twice changes nothing
		t.Error(b)
	}

	// The controller at one site, its devices at others: no links to what the user may not open.
	admin.call("PUT", "/api/v1/devices/"+ctl.ID, `{"driver":"unifi","name":"Console","host":"`+strings.TrimPrefix(mock.URL, "https://")+`","site":"Lviv"}`, 200)
	for _, r := range list(lviv) {
		if (r.Known != "") != (r.Ref == hall) {
			t.Errorf("%+v", r)
		}
	}
	admin.call("PUT", "/api/v1/devices/"+ctl.ID, `{"driver":"unifi","name":"Console","host":"`+strings.TrimPrefix(mock.URL, "https://")+`"}`, 200)

	// Each user meets only the devices of their sites; those work through the controller nobody shows them.
	if b := lviv.call("GET", "/api/v1/devices", "", 200); !strings.Contains(b, "Hall AP") || strings.Contains(b, `"name":"Core switch"`) || strings.Contains(b, `"name":"Console"`) {
		t.Error(b)
	}
	if b := lviv.call("GET", "/api/v1/devices/"+made[0].ID+"/clients", "", 200); !strings.Contains(b, "Anna's phone") {
		t.Error(b)
	}
	hallPath, corePath := "/api/v1/devices/"+made[0].ID, "/api/v1/devices/"+made[1].ID
	vera := s.member(users.User{Name: "Vera", Role: viewer})

	// Switching things
	const phone, elsewhere = `{"mac":"A4:83:E7:10:00:00","name":"Anna's phone"}`, `{"mac":"a4:83:e7:20:00:01"}`
	vera.call("POST", hallPath+"/clients/block", phone, 403)
	vera.call("POST", corePath+"/ports/off", `{"port":"Port 2"}`, 403)
	vera.call("POST", hallPath+"/locate", `{"on":true}`, 403)
	lviv.call("POST", corePath+"/ports/off", `{"port":"Port 2"}`, 404) // of another site
	lviv.call("POST", hallPath+"/clients/block", elsewhere, 422)       // on another access point
	lviv.call("POST", hallPath+"/clients/block", phone, 204)
	lviv.call("POST", hallPath+"/clients/unblock", phone, 204)
	op.call("POST", hallPath+"/clients/reconnect", phone, 204)
	op.call("POST", hallPath+"/clients/reconnect", `{"mac":"all"}`, 400)
	op.call("POST", hallPath+"/clients/hide", phone, 404)
	op.call("POST", hallPath+"/locate", `{"on":true}`, 204)
	op.call("POST", hallPath+"/ports/off", `{"port":"eth0"}`, 422)
	op.call("POST", corePath+"/ports/off", `{"port":"Port 2"}`, 204)
	op.call("POST", corePath+"/ports/cycle", `{"port":"Port 2"}`, 422) // no power to take off
	op.call("POST", corePath+"/ports/on", `{"port":"Port 2"}`, 204)
	if b := vera.call("GET", hallPath+"/log", "", 200); !strings.Contains(b, "Hall AP is offline") || strings.Contains(b, "Port 5") {
		t.Error(b)
	}
	vera.call("POST", "/api/v1/devices/"+ctl.ID+"/backup", `{}`, 403)
	if b := op.call("POST", "/api/v1/devices/"+ctl.ID+"/backup", `{}`, 200); !strings.HasPrefix(b, "UNF") {
		t.Errorf("%q", b)
	}
	op.call("POST", hallPath+"/backup", `{}`, 404)

	lviv.call("POST", hallPath+"/reboot", "", 204)
	if b := op.call("GET", "/api/v1/backups", "", 200); strings.Contains(b, made[0].ID) {
		t.Error("a device behind a controller has nothing to back up")
	}

	// Its own settings can be changed; the link to the controller stays, and a login is not kept.
	admin.call("PUT", "/api/v1/devices/"+made[0].ID, `{"driver":"unifi","name":"Hall","host":"10.10.0.20","site":"Lviv","secrets":{"password":"x"}}`, 200)
	d, _ := s.s.opt.Store.Get(made[0].ID)
	if d.Parent != ctl.ID || d.Ref != hall || len(d.Secrets) != 0 || d.Name != "Hall" {
		t.Errorf("%+v", d)
	}

	// An exported table read back finds each one; a line of an unknown device cannot be made up.
	res, err := s.s.opt.Store.Import("Name,Address,Type,Controller\nHall 2,10.10.0.20,Ubiquiti,Console\nX,10.9.9.9,Ubiquiti,Console\n", inventory.ImportOptions{Update: true})
	if err != nil || res.Rows[0].Action != "update" || res.Rows[1].Action != "error" {
		t.Errorf("%+v, %v", res, err)
	}

	admin.call("DELETE", "/api/v1/devices/"+ctl.ID, "", 204)
	if b := admin.call("GET", "/api/v1/devices", "", 200); strings.TrimSpace(b) != "[]" {
		t.Error(b)
	}
	log := admin.call("GET", "/api/v1/audit", "", 200)
	if !strings.Contains(log, "With 2 devices added from it") || !strings.Contains(log, "Added devices of a controller") || strings.Contains(log, "secret-key") ||
		!strings.Contains(log, "Blocked Anna's phone (a4:83:e7:10:00:00)") || !strings.Contains(log, "Port 2: power off") {
		t.Error(log)
	}
}
