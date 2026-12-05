package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func renameData(name string, replace bool) []byte {
	nb := utf16le(name)
	b := make([]byte, 20, 20+len(nb))
	if replace {
		b[0] = 1
	}
	binary.LittleEndian.PutUint32(b[16:20], uint32(len(nb)))
	return append(b, nb...)
}

func TestSetFileInfoOps(t *testing.T) {
	root := t.TempDir()
	c := newConn(&Server{})
	c.trees[1] = &tree{root: root}
	w := func(n, s string) string {
		p := filepath.Join(root, n)
		os.WriteFile(p, []byte(s), 0o644)
		return p
	}
	pa := w("a.txt", "aaaa")
	w("b.txt", "bb")
	of := &openFile{path: pa, relPath: "a.txt"}

	// Umbenennen auf vorhandenes Ziel ohne Replace -> Kollision, mit Replace -> ok
	if st := c.setFileInfo(10, renameData(`\b.txt`, false), of, 1); st != statusObjectNameCollision {
		t.Fatalf("rename ohne replace: %08x", st)
	}
	if st := c.setFileInfo(10, renameData(`\b.txt`, true), of, 1); st != statusSuccess {
		t.Fatalf("rename mit replace: %08x", st)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(got) != "aaaa" || of.relPath != "b.txt" {
		t.Fatalf("nach rename: %q rel=%q", got, of.relPath)
	}
	// Ausbruchsversuche
	for _, bad := range []string{`..\x.txt`, `sub\..\..\x`, `con.txt`, ``} {
		if st := c.setFileInfo(10, renameData(bad, true), of, 1); st == statusSuccess {
			t.Fatalf("rename nach %q erlaubt", bad)
		}
	}
	// Dateigroesse
	f, _ := os.OpenFile(of.path, os.O_RDWR, 0)
	defer f.Close()
	of.f = f
	eofData := make([]byte, 8)
	binary.LittleEndian.PutUint64(eofData, 2)
	if st := c.setFileInfo(20, eofData, of, 1); st != statusSuccess {
		t.Fatalf("eof: %08x", st)
	}
	if fi, _ := os.Stat(of.path); fi.Size() != 2 {
		t.Fatalf("Groesse %d", fi.Size())
	}
	// Disposition: Verzeichnis nicht leer -> Fehler, Wurzel nie
	os.Mkdir(filepath.Join(root, "d"), 0o755)
	w(filepath.Join("d", "x"), "x")
	dof := &openFile{path: filepath.Join(root, "d"), relPath: "d", isDir: true}
	if st := c.setFileInfo(13, []byte{1}, dof, 1); st != statusDirectoryNotEmpty {
		t.Fatalf("dir not empty: %08x", st)
	}
	rof := &openFile{path: root, relPath: "", isDir: true}
	if st := c.setFileInfo(13, []byte{1}, rof, 1); st != statusCannotDelete {
		t.Fatalf("Wurzel loeschbar: %08x", st)
	}
	if st := c.setFileInfo(13, []byte{1}, of, 1); st != statusSuccess || !of.deleteOnClose {
		t.Fatalf("disposition: %08x", st)
	}
}

// TestDeleteOnCloseViaHandler: Disposition setzen, Close ueber den echten Handler -> Datei weg.
func TestDeleteOnCloseViaHandler(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "gone.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	c := newConn(&Server{})
	c.sessions[1] = &session{authenticated: true}
	c.trees[1] = &tree{root: root}
	id := c.newFileID()
	c.files[id] = &openFile{path: p, relPath: "gone.txt", deleteOnClose: true}
	msg := header(cmdClose, statusSuccess, 1, 1, 1)
	body := make([]byte, 24)
	binary.LittleEndian.PutUint16(body[0:2], 24)
	copy(body[8:24], id[:])
	msg = append(msg, body...)
	h, _ := parseHeader(msg)
	r := c.handleClose(msg, h)
	if binary.LittleEndian.Uint32(r[8:12]) != statusSuccess {
		t.Fatal("close fehlgeschlagen")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("Datei nicht geloescht")
	}
}
