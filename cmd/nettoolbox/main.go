// NetToolBox: multi-vendor network monitoring and management.
//
// One executable, two ways to run it:
//
//	nettoolbox                 desktop: local server on 127.0.0.1 + native window (the default)
//	nettoolbox serve           server: web UI for browsers (what the Docker image runs)
//	nettoolbox passwd NAME     server: a new password for someone who cannot sign in
//	nettoolbox healthcheck     exit 0 when a local server answers (Docker HEALTHCHECK)
//	nettoolbox version
//	nettoolbox licenses        the license of NetToolBox and of everything it is built with
//
// Both modes serve the same web UI and the same API, so they offer the same features.
package main

import (
	"fmt"
	"os"
	"strings"

	"nettoolbox"
	"nettoolbox/internal/console"
	"nettoolbox/internal/desktop"
	"nettoolbox/internal/driver"
)

// Set at build time: -ldflags "-X main.version=1.2.3".
var version = "0.2.0-dev"

func main() {
	printed := console.Attach() // Windows: the exe is a GUI program; reattach to the console it was started from

	args := os.Args[1:]
	cmd := "desktop"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	var err error
	switch cmd {
	case "desktop":
		err = runDesktop(args)
	case "serve":
		err = runServe(args)
	case "passwd":
		err = runPasswd(args)
	case "healthcheck":
		err = runHealthcheck(args)
	case "version":
		fmt.Println(version)
	case "licenses":
		fmt.Print(nettoolbox.License, "\n", nettoolbox.ThirdParty)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "nettoolbox:", err)
		if cmd == "desktop" && !printed {
			desktop.Alert("NetToolBox", driver.Describe(err))
		}
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `NetToolBox `+version+`

Usage:
  nettoolbox [desktop] [--browser] [--data DIR]   app window (default)
  nettoolbox serve [--listen ADDR] [--data DIR]   web UI for browsers (Docker)
  nettoolbox passwd NAME [--data DIR]             new password for an administrator (server stopped)
  nettoolbox healthcheck [--url URL]              check that a local server answers
  nettoolbox version
  nettoolbox licenses                             licenses of NetToolBox and of what it is built with

Environment for serve: NTB_LISTEN, NTB_DATA, NTB_TOKEN (access token for the first
administrator; generated when empty), NTB_TRUST_PROXY=1 (a reverse proxy in front sets X-Forwarded-For),
NTB_TLS=1 (HTTPS with a certificate made here, for the names in NTB_TLS_NAMES),
NTB_TLS_CERT and NTB_TLS_KEY (HTTPS with a certificate of your own, PEM files).
`)
}
