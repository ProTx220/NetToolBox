package main

import (
	"flag"
	"testing"
)

func TestTLSOptions(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		args []string
		on   bool
		bad  bool
	}{
		{},
		{env: map[string]string{"NTB_TLS": "1"}, on: true},
		{env: map[string]string{"NTB_TLS": "True", "NTB_TLS_NAMES": "a.lan, 10.0.0.1"}, on: true},
		{args: []string{"--tls", "1"}, on: true},
		{env: map[string]string{"NTB_TLS": "1"}, args: []string{"--tls", "0"}},
		{env: map[string]string{"NTB_TLS": "yess"}, bad: true},
		{env: map[string]string{"NTB_TLS_NAMES": "a.lan"}, bad: true},
		{env: map[string]string{"NTB_TLS_CERT": "only.pem"}, bad: true},
		{env: map[string]string{"NTB_TLS_CERT": "no.pem", "NTB_TLS_KEY": "no.key"}, bad: true},
		{env: map[string]string{"NTB_TLS": "0", "NTB_TLS_CERT": "no.pem", "NTB_TLS_KEY": "no.key"}},
	} {
		for _, k := range []string{"NTB_TLS", "NTB_TLS_CERT", "NTB_TLS_KEY", "NTB_TLS_NAMES"} {
			t.Setenv(k, c.env[k])
		}
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		o := tlsFlags(fs)
		if err := fs.Parse(c.args); err != nil {
			t.Fatal(err)
		}
		k, err := o.keeper(t.TempDir())
		if (k != nil) != c.on || (err != nil) != c.bad {
			t.Errorf("%+v: %v %v", c, k != nil, err)
		}
	}
}

func TestLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:8080": true, "localhost:1": true, "[::1]:80": true, "127.0.0.1": true,
		":8080": false, "0.0.0.0:8080": false, "10.0.0.1:8080": false, "ntb.lan": false} {
		if loopback(addr) != want {
			t.Error(addr)
		}
	}
}
