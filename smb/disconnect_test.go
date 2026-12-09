package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// Client-Absturz / Netzausfall: reisst die Verbindung ab, ohne dass der Client Close sendet, gibt der Server die
// Handles frei wie bei einem Windows-Server: Sperren und Freigabemodus weg, "Beim Schliessen loeschen" wird
// ausgefuehrt, normale Dateien bleiben unveraendert.
func TestDisconnectWithoutCloseDeletesOnCloseFiles(t *testing.T) {
	srv := NewServer()
	c := newConn(srv)
	sess := &session{authenticated: true, user: "me"}
	c.sessions[1] = sess
	sh := &Share{Name: "data"}
	c.trees[1] = &tree{sh: sh}
	dir := t.TempDir()
	mk := func(name string, del bool) *openFile {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString("daten")
		of := &openFile{path: p, relPath: name, f: f, sess: sess, sh: sh, deleteOnClose: del}
		of.written.Store(true)
		c.files[c.newFileID()] = of
		return of
	}
	tmp := mk("~$doc.tmp", true)
	keep := mk("doc.txt", false)

	c.closeAll() // der Client ist weg

	if _, err := os.Stat(tmp.path); !os.IsNotExist(err) {
		t.Fatalf("Datei mit 'Beim Schliessen loeschen' muss entfernt sein: %v", err)
	}
	b, err := os.ReadFile(keep.path)
	if err != nil || string(b) != "daten" {
		t.Fatalf("normale Datei muss unveraendert bleiben: %v %q", err, b)
	}
	if _, err := keep.f.Write([]byte("x")); err == nil {
		t.Fatal("Handle muss geschlossen sein")
	}
	if len(c.files) != 0 {
		t.Fatal("alle Handles muessen freigegeben sein")
	}
}
