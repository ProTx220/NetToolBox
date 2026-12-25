// unifi-mock is a pretend UniFi console for trying NetToolBox without one: two sites with a gateway,
// switches and access points. Its certificate is self-signed, as on a real console.
//
//	go run ./cmd/unifi-mock --port 20443 --aps 40
//	go run ./cmd/unifi-mock --classic            a Network Server instead of a console
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"

	"nettoolbox/internal/drivers/unifi/unifitest"
)

func main() {
	port := flag.Int("port", 20443, "TCP port")
	user := flag.String("user", "admin", "user name")
	pass := flag.String("password", "admin", "password")
	key := flag.String("key", "mock-key", "API key")
	aps := flag.Int("aps", 4, "access points at the office")
	classic := flag.Bool("classic", false, "answer like a Network Server")
	events := flag.Bool("events", false, "an older version, with events instead of the system log")
	flag.Parse()

	s := &unifitest.Server{User: *user, Password: *pass, Key: *key, APs: *aps, Classic: *classic, Events: *events}
	mux := http.NewServeMux()
	mux.Handle("/", s)
	// GET /mock/lose?mac=...&back=1 cuts a device off; /mock/stop?back=1 stops UniFi Network on the console.
	mux.HandleFunc("/mock/lose", func(w http.ResponseWriter, r *http.Request) {
		s.Lose(r.FormValue("mac"), r.FormValue("back") == "")
	})
	mux.HandleFunc("/mock/stop", func(w http.ResponseWriter, r *http.Request) { s.Stop(r.FormValue("back") == "") })
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.StartTLS()
	log.Printf("UniFi on https://%s, login %s / %s, API key %s", ln.Addr(), *user, *pass, *key)
	select {}
}
