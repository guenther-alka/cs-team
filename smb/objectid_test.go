package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// TestObjectID: stabil je Datei, folgt dem Umbenennen, verschieden fuer verschiedene Dateien und Ordner.
func TestObjectID(t *testing.T) {
	d := t.TempDir()
	a := filepath.Join(d, "a.txt")
	b := filepath.Join(d, "b.txt")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, ok := fileKey(a); !ok {
		t.Fatal("fileKey: keine Kennung")
	}
	ida := objectIDFor(a)
	if ida != objectIDFor(a) {
		t.Fatal("ID nicht stabil")
	}
	if ida == objectIDFor(b) {
		t.Fatal("zwei Dateien mit gleicher ID")
	}
	if ida == objectIDFor(d) {
		t.Fatal("Datei und Ordner mit gleicher ID")
	}
	c := filepath.Join(d, "c.txt")
	if err := os.Rename(a, c); err != nil {
		t.Fatal(err)
	}
	if objectIDFor(c) != ida {
		t.Fatal("ID folgt dem Umbenennen nicht")
	}
	buf := objectIDBuffer(c)
	if len(buf) != objectIDBufferLen {
		t.Fatalf("Pufferlaenge %d", len(buf))
	}
	for _, x := range buf[16:] {
		if x != 0 {
			t.Fatal("erweiterte Felder nicht 0")
		}
	}
	fs, ok := fsInfo(8, d, "share", "") // FileFsObjectIdInformation: ID der Wurzel
	if !ok || len(fs) != objectIDBufferLen || [16]byte(fs[:16]) != objectIDFor(d) {
		t.Fatal("FS-Klasse 8 liefert nicht die Objekt-ID der Wurzel")
	}
}
