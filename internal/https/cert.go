// Package https lets the server speak TLS by itself: with a certificate from files, or with one it makes.
package https

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/safefile"
)

const (
	ownDays    = 825 // Apple trusts no longer ones, even when the user does
	renewDays  = 30
	checkEvery = 10 * time.Second
)

// Info is what may be known of the certificate: everybody who connects is shown as much.
type Info struct {
	Own         bool      `json:"own"` // made here: browsers warn of it until it is trusted
	Names       []string  `json:"names"`
	Until       time.Time `json:"until"`
	Fingerprint string    `json:"fingerprint"` // SHA-256, as browsers show it
}

// Keeper has the certificate in use and changes it while the server runs: when its files were replaced,
// or when the own one is about to expire.
type Keeper struct {
	certFile, keyFile string
	own               bool
	names             []string // the own one has to be good for these
	now               func() time.Time

	mu      sync.Mutex
	cert    *tls.Certificate
	stamp   string // of the files it was read from
	tried   string // of the files that could not be read, to say so once
	checked time.Time
}

// Files takes the certificate (with the chain, the server's own first) and its key from PEM files.
func Files(cert, key string) (*Keeper, error) {
	if cert == "" || key == "" {
		return nil, errors.New("TLS needs both files, the certificate and its key")
	}
	k := &Keeper{certFile: cert, keyFile: key, now: time.Now}
	stamp := k.stampNow()
	c, err := load(cert, key)
	if err != nil {
		return nil, err
	}
	k.cert, k.stamp = c, stamp
	return k, nil
}

// Own takes the certificate made before, kept in <dataDir>/tls, or makes one. names are those the server
// is reached by; without any it is made for what this computer knows of itself.
func Own(dataDir string, names []string) (*Keeper, error) {
	dir := filepath.Join(dataDir, "tls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	k := &Keeper{certFile: filepath.Join(dir, "cert.pem"), keyFile: filepath.Join(dir, "key.pem"), own: true, now: time.Now}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if ip := net.ParseIP(n); ip != nil {
			n = ip.String() // as it is read back
		}
		switch {
		case n == "" || slices.Contains(k.names, n):
			continue
		case strings.ContainsAny(n, "/:@ ") && net.ParseIP(n) == nil:
			return nil, fmt.Errorf("%q is not a name or an address: write it without https:// and without a port", n)
		}
		k.names = append(k.names, n)
	}
	c, err := load(k.certFile, k.keyFile)
	if err == nil && k.good(c.Leaf) {
		k.cert = c
		return k, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("TLS: making a new certificate: %v", err)
	}
	return k, k.make()
}

// CertFile is where the certificate lies, for programs that have to trust it.
func (k *Keeper) CertFile() string { return k.certFile }

func load(certFile, keyFile string) (*tls.Certificate, error) {
	c, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("the TLS certificate %s with the key %s: %w", certFile, keyFile, err)
	}
	if c.Leaf == nil {
		if c.Leaf, err = x509.ParseCertificate(c.Certificate[0]); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

// good: valid for a while yet, and for the names that were asked for. What the computer itself is called is
// not looked at: in a container that changes each time, and a certificate somebody trusts must not.
func (k *Keeper) good(c *x509.Certificate) bool {
	if k.now().AddDate(0, 0, renewDays).After(c.NotAfter) {
		return false
	}
	for _, n := range k.names {
		if !slices.Contains(namesOf(c), n) {
			return false
		}
	}
	return true
}

func namesOf(c *x509.Certificate) []string {
	out := slices.Clone(c.DNSNames)
	for _, ip := range c.IPAddresses {
		out = append(out, ip.String())
	}
	return out
}

func (k *Keeper) make() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return err
	}
	now := k.now()
	t := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "NetToolBox"},
		NotBefore:    now.Add(-time.Hour), // for clocks that are a little behind
		NotAfter:     now.AddDate(0, 0, ownDays),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// Not an authority: who trusts it trusts this server and nothing it might sign.
		BasicConstraintsValid: true,
	}
	for _, n := range append(slices.Clone(k.names), itself(len(k.names) == 0)...) {
		if ip := net.ParseIP(n); ip != nil {
			if !slices.ContainsFunc(t.IPAddresses, ip.Equal) {
				t.IPAddresses = append(t.IPAddresses, ip)
			}
		} else if !slices.Contains(t.DNSNames, n) {
			t.DNSNames = append(t.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	k.cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf} // even if it cannot be written
	for _, f := range []struct {
		path, kind string
		b          []byte
	}{{k.keyFile, "PRIVATE KEY", pk}, {k.certFile, "CERTIFICATE", der}} {
		if err := os.WriteFile(f.path+".tmp", pem.EncodeToMemory(&pem.Block{Type: f.kind, Bytes: f.b}), 0o600); err != nil {
			return err
		}
		if err := safefile.Rename(f.path+".tmp", f.path); err != nil {
			return err
		}
	}
	return nil
}

// itself: how this computer reaches itself and, with all, what it is called and its addresses in every
// network. Everybody who connects can read them in the certificate, so they are left out when not needed.
func itself(all bool) []string {
	out := []string{"localhost", "127.0.0.1", "::1"}
	if !all {
		return out
	}
	if h, err := os.Hostname(); err == nil && h != "" && !strings.ContainsFunc(h, func(r rune) bool { return r <= ' ' || r > '~' }) {
		out = append(out, strings.ToLower(h))
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

func (k *Keeper) stampNow() string {
	out := ""
	for _, f := range []string{k.certFile, k.keyFile} {
		if st, err := os.Stat(f); err == nil {
			out += fmt.Sprint(st.ModTime().UnixNano(), " ", st.Size(), "|")
		}
	}
	return out
}

// current gives the certificate to use now. A new one that is not right (its key may still be on the way)
// leaves the old one in use.
func (k *Keeper) current() *tls.Certificate {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	if d := now.Sub(k.checked); d >= 0 && d < checkEvery {
		return k.cert
	}
	k.checked = now
	if k.own {
		if !k.good(k.cert.Leaf) {
			if err := k.make(); err != nil {
				log.Printf("TLS: the new certificate could not be saved: %v", err)
			}
			log.Printf("TLS: made a new certificate, SHA-256 %s", fingerprint(k.cert))
		}
		return k.cert
	}
	stamp := k.stampNow()
	if stamp == k.stamp || stamp == k.tried {
		return k.cert
	}
	c, err := load(k.certFile, k.keyFile)
	if err != nil {
		log.Printf("TLS: the certificate stays as it was: %v", err)
		k.tried = stamp
		return k.cert
	}
	k.cert, k.stamp, k.tried = c, stamp, ""
	log.Printf("TLS: took the new certificate, valid until %s", c.Leaf.NotAfter.Format("2006-01-02"))
	return k.cert
}

func (k *Keeper) Info() Info {
	c := k.current()
	return Info{Own: k.own, Names: namesOf(c.Leaf), Until: c.Leaf.NotAfter, Fingerprint: fingerprint(c)}
}

func fingerprint(c *tls.Certificate) string {
	sum := sha256.Sum256(c.Certificate[0])
	return strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":")
}
