package main

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"
)

func TestTLSDefault(t *testing.T) {
	d := t.TempDir()
	old := confFile
	confFile = filepath.Join(d, "team.cfg")
	defer func() { confFile = old }()
	for _, c := range []struct {
		cert, proxy string
		want        string
	}{
		{"", "", filepath.Join(d, "pem", "cert.pem")},
		{"off", "", ""},
		{"", "1", ""},
		{"/own.pem", "", "/own.pem"},
	} {
		t.Setenv("CS_TLS_CERT", c.cert)
		t.Setenv("CS_TLS_KEY", "")
		t.Setenv("CS_TRUST_PROXY", c.proxy)
		if err := tlsDefault(); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv("CS_TLS_CERT"); got != c.want {
			t.Fatalf("cert=%q proxy=%q: got %q, want %q", c.cert, c.proxy, got, c.want)
		}
	}
	if _, err := tls.LoadX509KeyPair(filepath.Join(d, "pem", "cert.pem"), filepath.Join(d, "pem", "key.pem")); err != nil {
		t.Fatal(err)
	}
}
