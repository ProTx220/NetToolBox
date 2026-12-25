// Command ssh-mock is an SSH server with a pretend BusyBox shell, for trying the terminal without a
// router (rutos-mock has no SSH). Development only; it is not part of the release.
//
//	go run ./cmd/ssh-mock --port 2222 --key ssh-mock.key
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"flag"
	"log"
	"net"
	"os"
	"strconv"

	"golang.org/x/crypto/ssh"

	"nettoolbox/internal/terminal/sshtest"
)

func main() {
	port := flag.Int("port", 2222, "port to listen on (127.0.0.1)")
	user := flag.String("user", "root", "user")
	pass := flag.String("password", "admin01", "password")
	keyFile := flag.String("key", "", "host key file, made when missing; empty = a new key each start")
	flag.Parse()

	key := sshtest.NewKey()
	if *keyFile != "" {
		key = loadKey(*keyFile)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("ssh-mock on %s (%s / %s), key %s", ln.Addr(), *user, *pass, ssh.FingerprintSHA256(key.PublicKey()))
	srv := &sshtest.Server{User: *user, Password: *pass, Key: key, Hostname: "Teltonika-RUTX11"}
	log.Fatal(srv.Serve(ln))
}

func loadKey(path string) ssh.Signer {
	if b, err := os.ReadFile(path); err == nil {
		k, err := ssh.ParsePrivateKey(b)
		if err != nil {
			log.Fatal(err)
		}
		return k
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		log.Fatal(err)
	}
	k, _ := ssh.NewSignerFromKey(priv)
	return k
}
