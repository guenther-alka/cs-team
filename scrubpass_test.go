package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScrubStartPass(t *testing.T) {
	d := t.TempDir()
	cfg, par := filepath.Join(d, "team.cfg"), filepath.Join(d, "team.par")
	os.WriteFile(cfg, []byte("CS_LISTEN=:9004\nCS_ADMIN_USER=root\nCS_ADMIN_PASS=geheim\nCS_DIR=/x\n"), 0o600)
	os.WriteFile(par, []byte("admin_pass=geheim\nadmin_user=root\n"), 0o600)
	scrubStartPass(cfg)
	c, _ := os.ReadFile(cfg)
	p, _ := os.ReadFile(par)
	if strings.Contains(string(c), "geheim") || !strings.Contains(string(c), "CS_ADMIN_USER=root") || !strings.Contains(string(c), "CS_DIR=/x") {
		t.Fatal(string(c))
	}
	if strings.Contains(string(p), "geheim") || !strings.Contains(string(p), "admin_user=root") {
		t.Fatal(string(p))
	}
	scrubStartPass("") // ohne Datei: nichts tun
}
