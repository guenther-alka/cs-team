package main

import (
	"log"
	"os"
	"path/filepath"
)

// tlsDefault: cs-team serves https (0.84.2). Without CS_TLS_CERT an own self-signed certificate is created once in
// pem/ next to team.cfg (without a config file: next to the program), not in the data folder, so the key is never
// replicated. Plain http only with CS_TLS_CERT=off or behind a reverse proxy (CS_TRUST_PROXY=1).
func tlsDefault() error {
	switch os.Getenv("CS_TLS_CERT") {
	case "off":
		os.Unsetenv("CS_TLS_CERT")
		os.Unsetenv("CS_TLS_KEY")
		return nil
	case "":
	default:
		return nil
	}
	if os.Getenv("CS_TRUST_PROXY") == "1" {
		return nil
	}
	base := ""
	if confFile != "" {
		base = filepath.Dir(confFile)
	} else {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		base = filepath.Dir(exe)
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return err
	}
	cert, key := filepath.Join(base, "pem", "cert.pem"), filepath.Join(base, "pem", "key.pem")
	made, err := genCert(cert, key)
	if err != nil {
		return err
	}
	if made {
		log.Println("tls: created a private (self-signed) certificate:", cert)
	}
	os.Setenv("CS_TLS_CERT", cert)
	os.Setenv("CS_TLS_KEY", key)
	return nil
}
