package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"nettoolbox/internal/audit"
	"nettoolbox/internal/auth"
	"nettoolbox/internal/desktop"
	"nettoolbox/internal/https"
	"nettoolbox/internal/instance"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/server"
	"nettoolbox/internal/users"
)

func runDesktop(args []string) error {
	fs := flag.NewFlagSet("desktop", flag.ExitOnError)
	browser := fs.Bool("browser", false, "open the UI in the web browser instead of an app window")
	dataDir := fs.String("data", "", "data folder (default: per-user config folder)")
	fs.Parse(args)

	dir, err := desktopDataDir(*dataDir)
	if err != nil {
		return err
	}

	lock, err := instance.Acquire(dir)
	if used := (*instance.InUse)(nil); errors.As(err, &used) && used.Info.ShowURL != "" {
		if err := used.Info.Show(); err != nil {
			return fmt.Errorf("%w, and it does not answer: %v", used, err)
		}
		log.Printf("NetToolBox is running already (process %d)", used.Info.PID)
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Release()

	// Only this PC can reach the server, and only with the one-time token the window is opened with.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	token, err := auth.NewToken()
	if err != nil {
		return err
	}
	showToken, err := auth.NewToken()
	if err != nil {
		return err
	}
	c, err := openCore(dir, true)
	if err != nil {
		return err
	}
	quit := make(chan struct{}, 1)
	show := make(chan string, 1) // the page to open, empty: as it is
	bring := func(page string) {
		select {
		case show <- page:
		default: // asked already
		}
	}
	popups := desktop.NewPopups(desktop.PopupOptions{Open: bring, Quit: func() { quit <- struct{}{} }})
	defer popups.Close()
	if err := c.warn.OnDesktop(func(title, text, page string) error {
		return popups.Show(desktop.Popup{Title: title, Text: text, Path: page})
	}); err != nil {
		return err
	}
	defer c.start()()
	srv := server.New(server.Options{
		Mode:    server.ModeDesktop,
		Version: version,
		DataDir: dir,
		Token:   token,
		Audit:   audit.Open(dir),
		OnQuit:  func() { quit <- struct{}{} },
		Store:   c.store,
		Monitor: c.mon,
		Snaps:   c.snaps,
		Configs: c.cfgs,
		Speed:   c.speed,
		Alerts:  c.warn, Backups: c.backs, Bulk: c.jobs, Topology: c.topo, Tiles: c.land, Templates: c.tmpl, Updates: c.upd, Vulns: c.weak, Exposure: c.open, Policy: c.rules, Syslog: c.logs, Reports: c.reps, Trends: c.trend, Inbox: c.inbox,

		ShowToken: showToken,
		OnShow:    func() { bring("") },
	})
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go httpSrv.Serve(ln)
	defer shutdown(httpSrv)

	// Ctrl+C, and on Linux the end of the session: everything is written down before the program ends.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		quit <- struct{}{}
		<-sig // still here, and somebody is impatient
		os.Exit(1)
	}()

	url := fmt.Sprintf("http://%s/auth?token=%s", ln.Addr(), token)
	log.Printf("desktop mode, data in %s", dir)
	if err := lock.Publish(instance.Info{Mode: "desktop", ShowURL: fmt.Sprintf("http://%s/show", ln.Addr()), ShowToken: showToken}); err != nil {
		log.Printf("instance.json: %v", err)
	}

	if !*browser {
		front := make(chan struct{}, 1)
		closed := make(chan struct{})
		go func() {
			for {
				select {
				case page := <-show:
					if page != "" {
						c.mon.Hub().Publish(monitor.Event{Type: "open", Path: page})
					}
					select {
					case front <- struct{}{}:
					default:
					}
				case <-closed:
					return
				}
			}
		}()
		err := desktop.RunWindow(desktop.WindowOptions{
			Title:   "NetToolBox",
			URL:     url,
			DataDir: filepath.Join(dir, "webview"),
			Width:   1360,
			Height:  860,
			Quit:    quit,
			Show:    front,
		})
		close(closed)
		if err == nil {
			return nil // the window was closed
		}
		if !errors.Is(err, desktop.ErrNoWindow) {
			return err
		}
		log.Printf("%v; using the web browser", err)
	}

	if err := desktop.OpenBrowser(url); err != nil {
		log.Printf("open the UI yourself: %s", url)
	}
	// A browser tab cannot tell us it was closed: run until Quit in the UI or Ctrl+C.
	for {
		select {
		case page := <-show:
			at := url
			if page != "" {
				at += "&to=" + neturl.QueryEscape(page)
			}
			if err := desktop.OpenBrowser(at); err != nil {
				log.Printf("open the UI yourself: %s", url)
			}
		case <-quit:
			return nil
		}
	}
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", envOr("NTB_LISTEN", ":8080"), "address to listen on")
	dataDir := fs.String("data", envOr("NTB_DATA", "data"), "data folder")
	secure := tlsFlags(fs)
	fs.Parse(args)

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	lock, err := instance.Acquire(*dataDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := lock.Publish(instance.Info{Mode: "server"}); err != nil {
		log.Printf("instance.json: %v", err)
	}
	keeper, err := secure.keeper(*dataDir)
	if err != nil {
		return err
	}
	token, created, err := auth.ServerToken(*dataDir, os.Getenv("NTB_TOKEN"))
	if err != nil {
		return err
	}

	c, err := openCore(*dataDir, false)
	if err != nil {
		return err
	}
	people, err := users.Open(*dataDir, c.box)
	if err != nil {
		return err
	}
	defer c.start()()

	srv := server.New(server.Options{
		Mode:       server.ModeServer,
		TrustProxy: os.Getenv("NTB_TRUST_PROXY") == "1",
		Version:    version,
		DataDir:    *dataDir,
		Token:      token,
		Audit:      audit.Open(*dataDir),
		Users:      people,
		TLS:        keeper,
		Store:      c.store,
		Monitor:    c.mon,
		Snaps:      c.snaps,
		Configs:    c.cfgs,
		Speed:      c.speed,
		Alerts:     c.warn, Backups: c.backs, Bulk: c.jobs, Topology: c.topo, Tiles: c.land, Templates: c.tmpl, Updates: c.upd, Vulns: c.weak, Exposure: c.open, Policy: c.rules, Syslog: c.logs, Reports: c.reps, Trends: c.trend, Inbox: c.inbox,
	})
	httpSrv := &http.Server{Addr: *listen, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}

	log.Printf("NetToolBox %s serving the web UI on %s, data in %s", version, *listen, *dataDir)
	switch {
	case keeper != nil:
		c := keeper.Info()
		log.Printf("HTTPS with the certificate %s, valid until %s, SHA-256 %s", keeper.CertFile(), c.Until.Format("2006-01-02"), c.Fingerprint)
	case os.Getenv("NTB_TRUST_PROXY") != "1" && !loopback(*listen):
		log.Printf("passwords cross the network in the open: turn HTTPS on with NTB_TLS=1, or put a proxy with TLS in front")
	}
	switch {
	case !people.Empty(): // the token has done its work
	case os.Getenv("NTB_TOKEN") != "":
		log.Printf("access token for the first administrator: from NTB_TOKEN")
	case created:
		log.Printf("access token for the first administrator (also saved in %s): %s", auth.TokenFile(*dataDir), token)
	default:
		log.Printf("access token for the first administrator: in %s", auth.TokenFile(*dataDir))
	}

	errc := make(chan error, 1)
	go func() {
		if keeper != nil {
			errc <- https.Serve(ln, httpSrv, keeper)
		} else {
			errc <- httpSrv.Serve(ln)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errc:
		return err
	case <-sig:
		log.Printf("stopping")
		shutdown(httpSrv)
		return nil
	}
}

// runPasswd lets the owner of the server in again, or in for the first time: the account gets a new
// password, is an administrator and needs no code. The server has to be stopped: it keeps the accounts
// in memory.
func runPasswd(args []string) error {
	name := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("passwd", flag.ExitOnError)
	dataDir := fs.String("data", envOr("NTB_DATA", "data"), "data folder of the server")
	fs.Parse(args)
	if name == "" {
		name = fs.Arg(0)
	}
	if name == "" {
		return errors.New("say whose password: nettoolbox passwd NAME [--data DIR]")
	}
	if _, err := os.Stat(*dataDir); err != nil {
		return err
	}
	lock, err := instance.Acquire(*dataDir)
	if used := (*instance.InUse)(nil); errors.As(err, &used) {
		return fmt.Errorf("stop the server first: %w", err)
	}
	if err != nil {
		return err
	}
	defer lock.Release()
	box, err := secrets.Open(*dataDir, false)
	if err != nil {
		return err
	}
	people, err := users.Open(*dataDir, box)
	if err != nil {
		return err
	}
	password, err := auth.NewToken()
	if err != nil {
		return err
	}
	password = password[:16]
	u, err := people.Rescue(name, password)
	if err != nil {
		return err
	}
	if err := audit.Open(*dataDir).Add(audit.Entry{User: u.Name, UserID: u.ID, Act: "Got a new password on the command line"}); err != nil {
		log.Printf("journal: %v", err)
	}
	fmt.Printf("%s is an administrator and signs in with %s\nNetToolBox asks for a new password then.\n", u.Name, password)
	return nil
}

func runHealthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ExitOnError)
	url := fs.String("url", "http://127.0.0.1"+portOf(envOr("NTB_LISTEN", ":8080"))+"/api/v1/health", "health URL")
	fs.Parse(args)

	c := &http.Client{Timeout: 3 * time.Second}
	if u, err := neturl.Parse(*url); err == nil && loopback(u.Host) { // this computer; its certificate is not for this name
		c.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}
	resp, err := c.Get(*url)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: HTTP %d", resp.StatusCode)
	}
	return nil
}

// tlsOptions say whether the server speaks TLS, and with which certificate.
type tlsOptions struct{ on, cert, key, names *string }

func tlsFlags(fs *flag.FlagSet) tlsOptions {
	return tlsOptions{
		on:    fs.String("tls", os.Getenv("NTB_TLS"), "1: HTTPS, with a certificate made here unless there are files"),
		cert:  fs.String("tls-cert", os.Getenv("NTB_TLS_CERT"), "file of the certificate with its chain, PEM"),
		key:   fs.String("tls-key", os.Getenv("NTB_TLS_KEY"), "file of its key, PEM"),
		names: fs.String("tls-names", os.Getenv("NTB_TLS_NAMES"), "names and addresses of the server for the certificate made here, with commas"),
	}
}

// keeper gives nil when the server speaks plain HTTP. What cannot be understood is an error: nobody should
// think that passwords are safe on the way when they are not.
func (o tlsOptions) keeper(dataDir string) (*https.Keeper, error) {
	files := *o.cert != "" || *o.key != ""
	switch strings.ToLower(strings.TrimSpace(*o.on)) {
	case "1", "true", "on", "yes":
	case "0", "false", "off", "no":
		return nil, nil
	case "":
		if !files {
			if *o.names != "" {
				return nil, errors.New("NTB_TLS_NAMES is of use only with NTB_TLS=1")
			}
			return nil, nil
		}
	default:
		return nil, fmt.Errorf("NTB_TLS is 1 or 0, not %q; files are given in NTB_TLS_CERT and NTB_TLS_KEY", *o.on)
	}
	if files {
		return https.Files(*o.cert, *o.key)
	}
	return https.Own(dataDir, strings.Split(*o.names, ","))
}

// loopback: only this computer gets to that address.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func shutdown(s *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.Shutdown(ctx)
}

func desktopDataDir(override string) (string, error) {
	dir := override
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "NetToolBox")
	}
	return dir, os.MkdirAll(dir, 0o700)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// ":8080" / "0.0.0.0:8080" -> ":8080"
func portOf(addr string) string {
	if _, port, err := net.SplitHostPort(addr); err == nil {
		return ":" + port
	}
	return ":8080"
}
