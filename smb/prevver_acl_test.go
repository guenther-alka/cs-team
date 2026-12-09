package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// Vorgaengerversion einer inzwischen geloeschten Datei: die ACL muss ohne Livepfad aufloesbar sein
// (Vererbung vom Elternordner), sonst ist "Wiederherstellen" nie moeglich.
func TestResolveACLDirDeletedFile(t *testing.T) {
	root := t.TempDir()
	b := NewJSONAclStore(filepath.Join(t.TempDir(), "acl.json"))
	if _, err := resolveACL(b, root, "weg.txt", "S-1-5-21-1", everyoneSID); err == nil {
		t.Fatal("resolveACL: Datei fehlt live, Fehler erwartet")
	}
	acl, err := resolveACLDir(b, root, "weg.txt", "S-1-5-21-1", everyoneSID, false)
	if err != nil {
		t.Fatalf("resolveACLDir fuer geloeschte Datei: %v", err)
	}
	if acl.Owner == "" {
		t.Fatal("Besitzer fehlt")
	}
	// Unterordner, der live nicht mehr existiert
	if _, err := resolveACLDir(b, root, "alt\\weg.txt", "S-1-5-21-1", everyoneSID, false); err != nil {
		t.Fatalf("geloeschter Ordner: %v", err)
	}
	_ = os.Remove(filepath.Join(root, "x"))
}
