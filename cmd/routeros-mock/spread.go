package main

import (
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"nettoolbox/internal/drivers/routeros/rostest"
	"nettoolbox/internal/terminal/sshtest"
)

// serveSpread starts routers that take the API and SSH, as real ones do: SSH always goes to port 22, so
// each needs an address of its own.
func serveSpread(count, port int, user, pass, identity string, v6 bool, uptime time.Duration) error {
	for i := range count {
		host := fmt.Sprintf("127.0.%d.%d", 1+i/250, 1+i%250)
		srv := &rostest.Server{User: user, Password: pass, V6: v6, Identity: fmt.Sprintf("%s-%03d", identity, i+1),
			Uptime: uptime + time.Duration(i)*7*time.Hour}
		api, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
		if err != nil {
			return err
		}
		sh, err := net.Listen("tcp", net.JoinHostPort(host, "22"))
		if err != nil {
			return err
		}
		go func() { log.Fatal(srv.Serve(api)) }()
		console := &sshtest.Server{User: user, Password: pass, Key: sshtest.NewKey(), Exec: func(text string) (string, int) { return run(srv, text) }}
		go func() { log.Fatal(console.Serve(sh)) }()
	}
	log.Printf("%d routers from 127.0.1.1, API on %d and SSH on 22, login %s / %s", count, port, user, pass)
	select {}
}

// run knows enough of the console to try bulk commands with; an error ends the rest, as on a router.
func run(srv *rostest.Server, text string) (string, int) {
	var out strings.Builder
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch f := strings.Fields(strings.NewReplacer("/", " ", ";", " ").Replace(line)); {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, ":put "):
			fmt.Fprintf(&out, "%s\r\n", strings.Trim(strings.TrimPrefix(line, ":put "), `"`))
		case strings.HasPrefix(line, ":delay "):
			d, _ := time.ParseDuration(strings.TrimPrefix(line, ":delay "))
			time.Sleep(d)
		case len(f) == 3 && f[0] == "system" && f[1] == "identity" && f[2] == "print":
			fmt.Fprintf(&out, "  name: %s\r\n", srv.Name())
		case len(f) > 3 && f[0] == "system" && f[1] == "identity" && f[2] == "set":
			_, name, _ := strings.Cut(line, "name=")
			srv.Rename(strings.Trim(name, `"`))
		default: // RouterOS says it in words, and ends well all the same
			fmt.Fprintf(&out, "bad command name %s (line %d column 1)\r\n", strings.TrimPrefix(strings.Fields(line)[0], "/"), n+1)
			return out.String(), 0
		}
	}
	return out.String(), 0
}
