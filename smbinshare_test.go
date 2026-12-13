package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 0.85.0: the old central ACL file is copied into the share, the old one stays
func TestCopiedACLFile(t *testing.T) {
	old := filepath.Join(t.TempDir(), "media.json")
	os.WriteFile(old, []byte("{}"), 0o600)
	os.WriteFile(old+".sha256", []byte("x\n"), 0o600)
	root := t.TempDir()
	newp := inShareACLFile(root)
	if got := copiedACLFile(newp, old); got != old {
		t.Fatalf("empty folder (not mounted?) must keep the old file: %s", got)
	}
	os.WriteFile(filepath.Join(root, "data.txt"), []byte("1"), 0o600)
	if got := copiedACLFile(newp, old); got != newp {
		t.Fatalf("got %s", got)
	}
	for _, f := range []string{newp, newp + ".sha256", old} {
		if _, err := os.Stat(f); err != nil {
			t.Fatal(err)
		}
	}
}
