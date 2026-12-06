package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestWildMatch(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"*", "abc.txt", true}, {"", "x", true}, {"*.*", "noext", true},
		{"*.txt", "A.TXT", true}, {"*.txt", "a.doc", false},
		{"a?c", "abc", true}, {"a?c", "abbc", false},
		{"desktop.ini", "Desktop.ini", true}, {"desktop.ini", "x.ini", false},
		{"<.txt", "a.txt", true}, // DOS_STAR
	}
	for _, c := range cases {
		if got := wildMatch(c.pat, c.name); got != c.want {
			t.Errorf("wildMatch(%q,%q)=%v want %v", c.pat, c.name, got, c.want)
		}
	}
}

func TestFileAndFsInfo(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	os.WriteFile(p, []byte("hello"), 0o644)
	fi, _ := os.Stat(p)
	of := &openFile{path: p, relPath: "a.txt"}
	for _, cl := range []byte{4, 5, 6, 7, 8, 14, 16, 17, 18, 22, 34, 35, 48} {
		if _, ok := fileInfo(cl, of, fi); !ok {
			t.Errorf("file class %d", cl)
		}
	}
	std, _ := fileInfo(5, of, fi)
	if binary.LittleEndian.Uint64(std[8:16]) != 5 || std[21] != 0 {
		t.Fatalf("standard info falsch: % x", std)
	}
	all, _ := fileInfo(18, of, fi)
	if len(all) != 100+len(smbPathName("a.txt")) {
		t.Fatalf("FileAllInformation Laenge %d", len(all))
	}
	for _, cl := range []byte{1, 3, 4, 5, 7, 11} {
		if _, ok := fsInfo(cl, dir, "share", ""); !ok {
			t.Errorf("fs class %d", cl)
		}
	}
	attr, _ := fsInfo(5, dir, "share", "")
	if n := binary.LittleEndian.Uint32(attr[8:12]); n != 8 || len(attr) != 20 {
		t.Fatalf("FsAttribute: namelen %d len %d", n, len(attr))
	}
}

// TestQueryDirectoryClasses: FileIdBothDirectoryInformation ueber den echten Handler, mit Muster,
// 8-Byte-Ausrichtung, Paging ueber kleinen Ausgabepuffer und Endstatus.
func TestQueryDirectoryClasses(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"b.txt", "a.txt", "c.doc"} {
		os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644)
	}
	c := newConn(&Server{})
	c.sessions[1] = &session{authenticated: true, user: "u"}
	id := c.newFileID()
	names, _ := readDirNames(dir)
	c.files[id] = &openFile{path: dir, isDir: true, dirNames: names}

	q := func(pattern string, flags byte, outLen uint32) []byte {
		msg := header(cmdQueryDirectory, statusSuccess, 1, 1, 1)
		pb := utf16le(pattern)
		body := make([]byte, 32)
		binary.LittleEndian.PutUint16(body[0:2], 33)
		body[2], body[3] = 0x25, flags
		copy(body[8:24], id[:])
		binary.LittleEndian.PutUint16(body[24:26], 64+32)
		binary.LittleEndian.PutUint16(body[26:28], uint16(len(pb)))
		binary.LittleEndian.PutUint32(body[28:32], outLen)
		msg = append(append(msg, body...), pb...)
		h, _ := parseHeader(msg)
		return c.handleQueryDirectory(msg, h)
	}
	count := func(resp []byte) (n int) {
		data := resp[64+8:]
		for off := 0; ; {
			n++
			next := int(binary.LittleEndian.Uint32(data[off:]))
			if next == 0 {
				return
			}
			if next%8 != 0 {
				t.Fatalf("NextEntryOffset %d nicht 8-ausgerichtet", next)
			}
			off += next
		}
	}

	r := q("*.txt", 0, 65536)
	if st := binary.LittleEndian.Uint32(r[8:12]); st != statusSuccess {
		t.Fatalf("status %08x", st)
	}
	if n := count(r); n != 2 {
		t.Fatalf("*.txt: %d Eintraege", n)
	}
	if st := binary.LittleEndian.Uint32(q("*.txt", 0, 65536)[8:12]); st != statusNoMoreFiles {
		t.Fatalf("zweite Anfrage: %08x", st)
	}
	// RESTART mit kleinem Puffer: ein Eintrag je Antwort (".", "..", 3 Dateien = 5 Runden)
	total := 0
	for i, fl := 0, byte(0x01); i < 10; i, fl = i+1, 0 {
		r = q("*", fl, 120)
		if binary.LittleEndian.Uint32(r[8:12]) != statusSuccess {
			break
		}
		total += count(r)
	}
	if total != 5 {
		t.Fatalf("Paging: %d Eintraege statt 5", total)
	}
	if st := binary.LittleEndian.Uint32(q("nix*", 0x01, 65536)[8:12]); st != statusNoSuchFile {
		t.Fatalf("kein Treffer: %08x", st)
	}
}
