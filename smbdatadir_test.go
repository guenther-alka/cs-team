package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACLPathsInStorageFolder(t *testing.T) {
	d := t.TempDir()
	t.Setenv("CS_DIR", d)
	root := filepath.Join(d, "smb-share")
	if got, want := primaryACLFile(root), filepath.Join(d, ".csteam", "acl", "@primary.json"); got != want {
		t.Fatalf("primary %s, want %s", got, want)
	}
	if got, want := shareACLPath("Media", root), filepath.Join(d, ".csteam", "acl", "media.json"); got != want {
		t.Fatalf("share %s, want %s", got, want)
	}
	t.Setenv("CS_DIR", "")
	if got := primaryACLFile(root); got != legacyPrimaryACLFile(root) {
		t.Fatalf("without storage folder the old place stays: %s", got)
	}
}

func TestMigratedACLFile(t *testing.T) {
	d := t.TempDir()
	root := filepath.Join(d, "share")
	oldp := legacyShareACLFile("Media", root)
	for _, s := range []string{"", ".journal", ".sha256", ".bak1"} {
		if err := os.WriteFile(oldp+s, []byte("x"+s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := legacyShareACLFile("Media2", root) // darf nicht mitwandern
	os.WriteFile(other, []byte("o"), 0o600)
	newp := filepath.Join(d, ".csteam", "acl", "media.json")
	if got := migratedACLFile(newp, oldp); got != newp {
		t.Fatalf("got %s", got)
	}
	for _, s := range []string{"", ".journal", ".sha256", ".bak1"} {
		b, err := os.ReadFile(newp + s)
		if err != nil || string(b) != "x"+s {
			t.Fatalf("%s: %v %q", s, err, b)
		}
		if _, err := os.Stat(oldp + s); err == nil {
			t.Fatalf("old %s remains", s)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("foreign file was moved")
	}
	// zweiter Lauf und vorhandene neue Datei: nichts ueberschreiben
	os.WriteFile(oldp, []byte("neu-alt"), 0o600)
	if migratedACLFile(newp, oldp) != newp {
		t.Fatal("second run")
	}
	if b, _ := os.ReadFile(newp); string(b) != "x" {
		t.Fatalf("existing new file overwritten: %q", b)
	}
}

func TestMigrateAuditDir(t *testing.T) {
	d := t.TempDir()
	oldd, newd := filepath.Join(d, "audit"), filepath.Join(d, ".csteam", "audit")
	os.MkdirAll(oldd, 0o700)
	os.WriteFile(filepath.Join(oldd, "2026-12-08.csv"), []byte("a"), 0o600)
	os.WriteFile(filepath.Join(oldd, "2026-12-09.csv"), []byte("b"), 0o600)
	migrateAuditDir(newd, oldd)
	l, _ := os.ReadDir(newd)
	if len(l) != 2 {
		t.Fatalf("moved %d", len(l))
	}
	// neuer Ordner nicht leer: nichts verschieben
	os.WriteFile(filepath.Join(oldd, "x.csv"), []byte("c"), 0o600)
	migrateAuditDir(newd, oldd)
	if _, err := os.Stat(filepath.Join(newd, "x.csv")); err == nil || strings.Contains(newd, "x.csv") {
		t.Fatal("second run moved files")
	}
}
