package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestStreams(t *testing.T) {
	root := t.TempDir()
	srv := NewServer()
	srv.SetMac(true, "Xserve", false)
	defer srv.SetMac(false, "", false)
	sh := &Share{Name: "s", Root: root, Mode: ShareGuest}
	c := newConn(srv)
	c.sessions[1] = &session{authenticated: true, user: "guest"}
	c.trees[1] = &tree{root: root, sh: sh}
	t.Cleanup(c.closeAll)
	h := parsedHeader{cmd: cmdCreate, messageID: 1, treeID: 1, sessionID: 1}
	mk := func(name string, disp uint32, dir bool) (uint32, *openFile) {
		r := c.handleCreate(reqCreate(1, 1, 1, name, disp, dir), h)
		st := binary.LittleEndian.Uint32(r[8:12])
		if st != statusSuccess {
			return st, nil
		}
		var id [16]byte
		copy(id[:], r[64+64:64+80])
		of, _ := c.openOf(id)
		return st, of
	}

	st, base := mk("doc.txt", 5, false)
	if st != statusSuccess {
		t.Fatalf("Datei: %08x", st)
	}
	if st, _ := mk("fehlt.txt:AFP_AfpInfo", 3, false); st != statusObjectNameNotFound {
		t.Fatalf("Strom ohne Datei: %08x", st)
	}
	if st, _ := mk("doc.txt:x:$INDEX_ALLOCATION", 3, false); st != statusObjectNameNotFound {
		t.Fatalf("falscher Typ: %08x", st)
	}
	if st, of := mk("doc.txt::$DATA", 1, false); st != statusSuccess || of == nil || of.stream {
		t.Fatalf("Hauptstrom: %08x", st)
	}
	st, s1 := mk("doc.txt:AFP_AfpInfo:$DATA", 3, false)
	if st != statusSuccess || s1 == nil || !s1.stream || s1.streamName != "AFP_AfpInfo" {
		t.Fatalf("Strom: %08x", st)
	}
	s1.f.WriteString("finder-info")
	if got, _ := os.ReadFile(filepath.Join(root, ".cs_streams", "f.doc.txt", "s.AFP_AfpInfo")); string(got) != "finder-info" {
		t.Fatalf("Stromdatei %q", got)
	}
	if st, _ := mk("doc.txt:AFP_AfpInfo", 2, false); st != statusObjectNameCollision {
		t.Fatalf("FILE_CREATE auf vorhandenem Strom: %08x", st)
	}
	if st, s2 := mk("doc.txt:com.apple.quarantine", 2, false); st != statusSuccess || s2 == nil {
		t.Fatalf("zweiter Strom: %08x", st)
	}
	// Strom an einem Ordner
	if st, _ := mk("dir", 3, true); st != statusSuccess {
		t.Fatalf("Ordner: %08x", st)
	}
	if st, _ := mk("dir:AFP_AfpInfo", 3, false); st != statusSuccess {
		t.Fatalf("Strom am Ordner: %08x", st)
	}

	// Auflistung: Hauptstrom + zwei Stroeme; .cs_streams unsichtbar und nicht ansprechbar
	fi, _ := os.Stat(filepath.Join(root, "doc.txt"))
	data, ok := fileInfo(22, base, fi)
	if !ok {
		t.Fatal("class 22")
	}
	var names []string
	for off := 0; ; {
		n := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		names = append(names, utf16leDecode(data[off+24:off+24+n]))
		next := int(binary.LittleEndian.Uint32(data[off : off+4]))
		if next == 0 {
			break
		}
		off += next
	}
	if len(names) != 3 || names[0] != "::$DATA" {
		t.Fatalf("Stroeme: %q", names)
	}
	if l, _ := shareDirNames(sh, root); len(l) != 4 { // ., .., doc.txt, dir
		t.Fatalf("Verzeichnis zeigt Stromablage: %q", l)
	}
	if st, _ := mk(".cs_streams", 1, true); st == statusSuccess {
		t.Fatal(".cs_streams ansprechbar")
	}

	// Umbenennen nimmt die Stroeme mit, Ueberschreiben entfernt fremde, Loeschen raeumt auf
	c.closeAll() // Windows-Host: offene Handles vor dem Umbenennen schliessen
	if err := os.Rename(filepath.Join(root, "doc.txt"), filepath.Join(root, "neu.txt")); err != nil {
		t.Fatal(err)
	}
	moveStreams(filepath.Join(root, "doc.txt"), filepath.Join(root, "neu.txt"), false)
	if _, err := os.Stat(filepath.Join(root, ".cs_streams", "f.neu.txt", "s.AFP_AfpInfo")); err != nil {
		t.Fatal("Strom folgt der Umbenennung nicht:", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".cs_streams", "f.doc.txt")); err == nil {
		t.Fatal("alte Stromablage bleibt")
	}
	removeStreams(filepath.Join(root, "neu.txt"), false)
	if _, err := os.Stat(filepath.Join(root, ".cs_streams", "f.neu.txt")); err == nil {
		t.Fatal("Strome nicht geloescht")
	}
	// Ordner mit nur Stromablage gilt als leer und laesst sich loeschen
	if !dirEmpty(filepath.Join(root, "dir")) {
		t.Fatal("Ordner mit Stroemen nicht leer?")
	}
	dropDirStreamDir(filepath.Join(root, "dir"))
	if err := os.Remove(filepath.Join(root, "dir")); err != nil {
		t.Fatal("Ordner loeschen:", err)
	}
}
