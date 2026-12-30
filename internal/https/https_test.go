package https

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func own(t *testing.T, dir string, names ...string) *Keeper {
	t.Helper()
	k, err := Own(dir, names)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestOwn(t *testing.T) {
	dir := t.TempDir()
	k := own(t, dir, " NTB.lan ", "2001:DB8::0001", "", "ntb.lan")
	i := k.Info()
	if !i.Own || !slices.Contains(i.Names, "ntb.lan") || !slices.Contains(i.Names, "2001:db8::1") || !slices.Contains(i.Names, "localhost") || len(i.Fingerprint) != 32*3-1 {
		t.Errorf("%+v", i)
	}
	if len(i.Names) != 5 {
		t.Errorf("tells more than it was asked for: %v", i.Names)
	}
	if host, _ := os.Hostname(); host != "" && len(own(t, t.TempDir()).Info().Names) < 4 {
		t.Error("made for nothing but itself")
	}
	if days := time.Until(i.Until).Hours() / 24; days < 820 || days > 826 {
		t.Errorf("valid for %v days", days)
	}
	// Somebody trusts it: it stays while it is good.
	if again := own(t, dir, "2001:db8:0::1").Info(); again.Fingerprint != i.Fingerprint {
		t.Error("another certificate after a restart")
	}
	if other := own(t, dir, "new.lan").Info(); other.Fingerprint == i.Fingerprint || !slices.Contains(other.Names, "new.lan") {
		t.Error("no certificate for the new name")
	}
	if _, err := Own(dir, []string{"https://ntb.lan"}); err == nil {
		t.Error("an address for a name")
	}
	// Damaged: a new one.
	os.WriteFile(filepath.Join(dir, "tls", "key.pem"), []byte("x"), 0o600)
	was := own(t, dir).Info().Fingerprint

	// Renewed while the server runs, a month before the end, and the new one is saved.
	k = own(t, dir)
	k.now = func() time.Time { return time.Now().AddDate(0, 0, ownDays-renewDays-2) }
	if k.Info().Fingerprint != was {
		t.Error("renewed too early")
	}
	k.now = func() time.Time { return time.Now().AddDate(0, 0, ownDays-renewDays+1) }
	if fp := k.Info().Fingerprint; fp == was {
		t.Error("not renewed")
	} else if c, err := load(k.certFile, k.keyFile); err != nil || fingerprint(c) != fp {
		t.Error("the new one is not saved", err)
	}
}

func TestFiles(t *testing.T) {
	one, two := own(t, t.TempDir()), own(t, t.TempDir())
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	at := time.Now().Add(-time.Hour)
	put := func(from, to string) { // each with a time of its own, however coarse the clock of the disk is
		t.Helper()
		b, err := os.ReadFile(from)
		if err == nil {
			err = os.WriteFile(to, b, 0o600)
		}
		at = at.Add(time.Minute)
		if err == nil {
			err = os.Chtimes(to, at, at)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Files(cert, ""); err == nil {
		t.Error("a certificate without a key")
	}
	if _, err := Files(cert, key); err == nil || !strings.Contains(err.Error(), "c.pem") {
		t.Error(err)
	}
	put(one.certFile, cert)
	put(two.keyFile, key)
	if _, err := Files(cert, key); err == nil {
		t.Error("the key of another certificate")
	}
	put(one.keyFile, key)
	k, err := Files(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	k.now = func() time.Time { now = now.Add(checkEvery); return now }
	a, b := one.Info().Fingerprint, two.Info().Fingerprint
	if i := k.Info(); i.Own || i.Fingerprint != a {
		t.Errorf("%+v", i)
	}
	put(two.certFile, cert) // the key follows a little later
	for range 2 {
		if k.Info().Fingerprint != a {
			t.Fatal("took a certificate without its key")
		}
	}
	put(two.keyFile, key)
	if k.Info().Fingerprint != b {
		t.Error("the new certificate is not taken")
	}
	os.Remove(cert)
	if k.Info().Fingerprint != b {
		t.Error("lost with the file")
	}
}

func TestServe(t *testing.T) {
	k := own(t, t.TempDir(), "ntb.lan")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" { // the live channel and the terminal take the connection over
			if c, err := websocket.Accept(w, r, nil); err == nil {
				c.Write(r.Context(), websocket.MessageText, []byte("live"))
				c.Close(websocket.StatusNormalClosure, "")
			}
			return
		}
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Proto+" "+r.RequestURI+" "+string(b))
	})}
	over := make(chan error, 1)
	go func() { over <- Serve(ln, srv, k) }()

	// Someone who connects and says nothing holds nobody up.
	mute, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer mute.Close()

	pool := x509.NewCertPool() // what a program does that was given cert.pem
	b, _ := os.ReadFile(k.CertFile())
	pool.AppendCertsFromPEM(b)
	client := func(name string, h2 bool) *http.Client {
		return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{ForceAttemptHTTP2: h2, TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: name}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	for _, c := range []struct {
		name string
		h2   bool
		want string
	}{{"ntb.lan", false, "HTTP/1.1 /a?b=c hello"}, {"localhost", true, "HTTP/2.0 /a?b=c hello"}, {"", false, "HTTP/1.1 /a?b=c hello"}} {
		res, err := client(c.name, c.h2).Post("https://"+addr+"/a?b=c", "text/plain", strings.NewReader("hello"))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(got) != c.want {
			t.Errorf("%q", got)
		}
	}
	if _, err := client("other.lan", false).Get("https://" + addr); err == nil {
		t.Error("good for any name")
	}

	ws, _, err := websocket.Dial(t.Context(), "wss://"+addr+"/ws", &websocket.DialOptions{HTTPClient: client("", false)})
	if err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.Read(t.Context()); err != nil || string(b) != "live" {
		t.Errorf("%q %v", b, err)
	}
	ws.CloseNow()

	plain := client("", false)
	for _, c := range []struct {
		method, auth string
		want         int
	}{{"GET", "", 307}, {"HEAD", "", 307}, {"POST", "", 403}, {"GET", "Bearer x", 403}} {
		req, _ := http.NewRequest(c.method, "http://"+addr+"/map?x=1", nil)
		if c.auth != "" {
			req.Header.Set("Authorization", c.auth)
		}
		res, err := plain.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		to := res.Header.Get("Location")
		if res.StatusCode != c.want || c.want == 307 && to != "https://"+addr+"/map?x=1" || c.want == 403 && to != "" {
			t.Errorf("%+v: %d %q", c, res.StatusCode, to)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Error(err)
	}
	if err := <-over; err != http.ErrServerClosed {
		t.Error(err)
	}
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		t.Error("the port is still open")
	}
}
