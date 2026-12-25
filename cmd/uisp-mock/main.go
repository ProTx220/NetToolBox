// uisp-mock is a pretend UISP server for trying NetToolBox without one: a provider with two towers and
// some customers. Its certificate is self-signed.
//
//	go run ./cmd/uisp-mock --port 20445 --customers 300
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"

	"nettoolbox/internal/drivers/uisp/uisptest"
)

func main() {
	port := flag.Int("port", 20445, "TCP port")
	user := flag.String("user", "admin", "user name")
	pass := flag.String("password", "admin", "password")
	token := flag.String("token", "mock-token", "API token")
	customers := flag.Int("customers", 5, "homes served by the first tower")
	readOnly := flag.Bool("read-only", false, "the token may only look")
	flag.Parse()

	s := &uisptest.Server{User: *user, Password: *pass, Token: *token, Customers: *customers, ReadOnly: *readOnly}
	mux := http.NewServeMux()
	mux.Handle("/", s)
	// GET /mock/lose?n=4&back=1 cuts a device off, by its number; /mock/stop?back=1 stops UISP on the server.
	mux.HandleFunc("/mock/lose", func(w http.ResponseWriter, r *http.Request) {
		n := 0
		_, _ = fmt.Sscan(r.FormValue("n"), &n)
		s.Lose(uisptest.ID(n), r.FormValue("back") == "")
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
	log.Printf("UISP on https://%s, login %s / %s, API token %s", ln.Addr(), *user, *pass, *token)
	select {}
}
