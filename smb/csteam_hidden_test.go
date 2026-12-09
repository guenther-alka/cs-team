package smb

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCsteamAlwaysHidden(t *testing.T) {
	for _, p := range []string{".csteam", ".CSTEAM\\acl", "a\\.csteam", "a\\b\\.csteam\\x", "a/.csteam/x"} {
		if !isHiddenRoot(p) {
			t.Errorf("%q must be hidden", p)
		}
	}
	for _, p := range []string{"", "a", "a\\b.csteam", "x.csteam\\y", "csteam"} {
		if isHiddenRoot(p) {
			t.Errorf("%q must not be hidden", p)
		}
	}
}

func TestInCsteam(t *testing.T) {
	if !InCsteam(filepath.Join("d", ".csteam")) || !InCsteam(filepath.Join("d", ".csteam", "acl")) {
		t.Fatal("not recognised")
	}
	if InCsteam(filepath.Join("d", "csteam")) || InCsteam(filepath.Join("d", "x.csteam")) {
		t.Fatal("false positive")
	}
}

func TestSetSharesRefusesCsteam(t *testing.T) {
	s := NewServer()
	d := t.TempDir()
	good, bad := filepath.Join(d, "ok"), filepath.Join(d, ".csteam", "acl")
	os.MkdirAll(good, 0o755)
	os.MkdirAll(bad, 0o755)
	s.SetShares([]*Share{{Name: "ok", Root: good}, {Name: "bad", Root: bad}})
	s.shmu.Lock()
	n := len(s.extra)
	s.shmu.Unlock()
	if n != 1 {
		t.Fatalf("%d shares kept, want 1", n)
	}
}
