package https

import (
	"bytes"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// Serve is http.Server.Serve with TLS. Whoever comes to the same port with plain HTTP, by an old bookmark,
// is sent to https.
func Serve(ln net.Listener, srv *http.Server, k *Keeper) error {
	f := split(ln)
	plain := &http.Server{Handler: http.HandlerFunc(onward), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second}
	go plain.Serve(f.plain)
	defer plain.Close()
	srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return k.current(), nil }}
	if srv.ErrorLog == nil {
		srv.ErrorLog = log.New(quiet{os.Stderr}, "", log.LstdFlags)
	}
	return srv.ServeTLS(f.tls, "", "")
}

// onward sends a browser to the same address over TLS; not for good, or the browser would remember it after
// TLS is turned off again. A password or a key that came in the open is refused, for somebody to notice.
func onward(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	if r.Host == "" || r.Header.Get("Authorization") != "" || r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":"This server speaks HTTPS only: begin the address with https://"}`+"\n")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
}

// quiet leaves out the handshakes that failed: a browser that does not trust the certificate, or a scanner,
// would fill the log with them.
type quiet struct{ to io.Writer }

func (q quiet) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte("TLS handshake error")) {
		return len(b), nil
	}
	return q.to.Write(b)
}

// fork tells the connections of one listener apart by their first byte.
type fork struct {
	ln         net.Listener
	tls, plain *branch
	once       sync.Once
	done       chan struct{}
	err        error
}

func split(ln net.Listener) *fork {
	f := &fork{ln: ln, done: make(chan struct{})}
	f.tls, f.plain = &branch{f, make(chan net.Conn)}, &branch{f, make(chan net.Conn)}
	go f.accept()
	return f
}

func (f *fork) accept() {
	wait := time.Duration(0)
	for {
		c, err := f.ln.Accept()
		if ne, ok := err.(interface{ Temporary() bool }); ok && ne.Temporary() { // too many open files, for one
			wait = min(max(2*wait, 5*time.Millisecond), time.Second)
			log.Printf("https: %v", err)
			time.Sleep(wait)
			continue
		}
		if err != nil {
			f.close(err)
			return
		}
		wait = 0
		go f.sort(c)
	}
}

func (f *fork) sort(c net.Conn) {
	first := make([]byte, 1)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(c, first); err != nil {
		c.Close()
		return
	}
	c.SetReadDeadline(time.Time{})
	to := f.plain
	if first[0] == 0x16 { // a TLS handshake
		to = f.tls
	}
	select {
	case to.conns <- &begun{Conn: c, first: first}:
	case <-f.done:
		c.Close()
	}
}

func (f *fork) close(err error) error {
	f.once.Do(func() {
		f.err = err
		close(f.done)
		err = f.ln.Close()
	})
	return err
}

type branch struct {
	*fork
	conns chan net.Conn
}

func (b *branch) Accept() (net.Conn, error) {
	select {
	case c := <-b.conns:
		return c, nil
	case <-b.done:
		return nil, b.err
	}
}

func (b *branch) Close() error   { return b.fork.close(net.ErrClosed) }
func (b *branch) Addr() net.Addr { return b.ln.Addr() }

// begun is a connection of which the first byte was read already.
type begun struct {
	net.Conn
	first []byte
}

func (c *begun) Read(b []byte) (int, error) {
	if len(c.first) > 0 && len(b) > 0 {
		n := copy(b, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}
