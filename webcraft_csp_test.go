package main

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebcraftCSP(t *testing.T) {
	d := t.TempDir()
	js := "\nimport init from './a.js';\nawait init();\n"
	p := filepath.Join(d, "index.html")
	os.WriteFile(p, []byte(`<html><script type="module">`+js+`</script><script src="x.js"></script></html>`), 0o644)
	fi, _ := os.Stat(p)
	c := webcraftCSP(p, fi, ".html")
	sum := sha256.Sum256([]byte(js))
	if !strings.Contains(c, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") || strings.Count(c, "sha256-") != 1 {
		t.Fatal(c)
	}
	if strings.Contains(c, "unsafe-inline") || !strings.Contains(c, "frame-ancestors 'self'") {
		t.Fatal(c)
	}
	if c := webcraftCSP(p, fi, ".svg"); !strings.HasPrefix(c, "script-src 'none'") {
		t.Fatal(c)
	}
}
