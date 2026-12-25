package rutos

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

func reaches(a model.Access) string {
	var out []string
	for _, s := range a.Services {
		out = append(out, s.ID+":"+s.Port+":"+s.Reach)
	}
	return strings.Join(out, " ")
}

func TestAccess(t *testing.T) {
	answers := map[string]string{
		epTelnet:      `[{"id":"telnet","enabled":"1","wan_access":"0","port":"23","wan_port":"23"}]`,
		epSSH:         `[{"id":"ssh","enabled":"0","wan_access":"1","port":"22","wan_port":"2222"}]`,
		epWebUI:       `[{"id":"webui","enable_http":"1","enable_https":"1","redirect_https":"1","http_wan_access":"0","https_wan_access":"1","listen_http":["80"],"listen_https":["443"],"wan_listen_https":["8443"]}]`,
		epCLI:         `[{"id":"cli","enabled":"0","wan_access":"0","port":"4200-4220"}]`,
		epAgent:       `[{"id":"general","enabled":"1","allow_ra":"0","port":"161","v1mode":"0","v2cmode":"1"}]`,
		epCommunities: `[{"id":"1","community":"public","secname":"ro"},{"id":"2","community":"x","secname":"rw"}]`,
		epZones:       `[{"id":"1","name":"lan","input":"ACCEPT"},{"id":"2","name":"wan","input":"REJECT"}]`,
		epRules:       `[{"id":"1","enabled":"1","src":"wan","target":"ACCEPT","proto":["icmp"]},{"id":"2","enabled":"0","src":"wan","target":"ACCEPT","proto":["tcp"],"dest_port":["23"]}]`,
		epInterfaces:  `[{"id":"lan","ipaddrs":["192.168.1.1/24"]},{"id":"mob1s1a1","ipaddrs":["203.0.113.9/32"]}]`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"success":true,"data":{"token":"t","expires":299}}`))
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if v, ok := answers[r.URL.Path]; ok {
			w.Write([]byte(`{"success":true,"data":` + v + `}`))
			return
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"success":false,"errors":[{"code":122,"error":"Endpoint not implemented","source":"Request"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s, err := Driver{}.Open(driver.Target{Host: strings.TrimPrefix(srv.URL, "http://"), Config: map[string]any{"username": "admin", "https": false}, Secrets: map[string]string{"password": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	get := func() model.Access {
		t.Helper()
		a, err := s.(driver.AccessReader).Access(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := get()
	if got := reaches(a); got != "telnet:23:inside ssh:2222:internet http:80:inside https:8443:internet snmp:161:inside" {
		t.Error(got)
	}
	if a.Services[2].Plain || !a.Services[0].Plain || !a.Services[4].Guessable || !a.Services[4].Write || len(a.Public) != 1 {
		b, _ := json.Marshal(a)
		t.Errorf("%s", b)
	}
	// Firewall rules let in too: for one address, then for all.
	answers[epRules] = `[{"id":"2","enabled":"1","src":"wan","target":"ACCEPT","proto":["tcp"],"dest_port":["20-25"],"src_ip":["198.51.100.1"]}]`
	if got := reaches(get()); !strings.HasPrefix(got, "telnet:23:some") || !strings.Contains(got, "http:80:inside") {
		t.Error(got)
	}
	answers[epRules] = `[{"id":"2","src":"wan","target":"ACCEPT","proto":["tcp","udp"]}]`
	if got := reaches(get()); strings.Contains(got, "inside") {
		t.Error(got)
	}
	// Behind a provider's shared address, and without SNMP.
	delete(answers, epAgent)
	delete(answers, epRules)
	answers[epInterfaces] = `[{"id":"wan","ipaddrs":["100.70.0.5/10"]}]`
	answers[epZones] = `[{"id":"2","name":"wan","input":"ACCEPT"}]`
	if got := reaches(get()); got != "telnet:23:outside ssh:2222:outside http:80:outside https:8443:outside" {
		t.Error(got)
	}
	clear(answers)
	if _, err := s.(driver.AccessReader).Access(context.Background()); !errors.Is(err, driver.ErrUnsupported) {
		t.Error(err)
	}
}
