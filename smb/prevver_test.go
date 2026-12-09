package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"
)

// Dataset mit zwei Snapshots; die Freigabe liegt in einem Unterordner des Datasets.
func pvSetup(t *testing.T) (ds, root string, t1, t2 time.Time) {
	t.Helper()
	ds = t.TempDir()
	root = filepath.Join(ds, "share")
	t1 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 = time.Date(2026, 12, 8, 23, 59, 59, 0, time.UTC)
	for name, tm := range map[string]time.Time{"daily-1": t1, "daily-2": t2} {
		d := filepath.Join(ds, ".zfs", "snapshot", name, "share", "dir")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.txt"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(ds, ".zfs", "snapshot", name), tm, tm); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	return
}

func TestGMTToken(t *testing.T) {
	tm := time.Date(2026, 12, 9, 7, 5, 3, 0, time.UTC)
	tok := gmtToken(tm)
	if tok != "@GMT-2026.12.09-07.05.03" {
		t.Fatal(tok)
	}
	if got, ok := parseGMT(tok); !ok || !got.Equal(tm) {
		t.Fatal("parse", got, ok)
	}
	for _, bad := range []string{"", "@GMT-2026.12.09", "@GMT-2026.13.09-07.05.03", "GMT-2026.12.09-07.05.03", "@GMT-2026.12.09-07.05.0x"} {
		if _, ok := parseGMT(bad); ok {
			t.Fatalf("%q darf nicht gelten", bad)
		}
	}
	for in, want := range map[string]string{
		tok:                         "",
		tok + `\dir\a.txt`:          `dir\a.txt`,
		`dir\` + tok:                "dir",
		`dir\` + tok + `\a.txt`:     `dir\a.txt`,
		`dir\a.txt`:                 `dir\a.txt`,
		`x@GMT-2026.12.09-07.05.03`: `x@GMT-2026.12.09-07.05.03`,
	} {
		_, rest, has := splitGMT(in)
		if has != (in != want) {
			t.Fatalf("%q: has=%v", in, has)
		}
		if rest != want {
			t.Fatalf("%q -> %q, erwartet %q", in, rest, want)
		}
	}
}

func TestTwrpTime(t *testing.T) {
	tm := time.Date(2026, 12, 9, 7, 5, 3, 0, time.UTC)
	ft := uint64(tm.Unix()+11644473600) * 10_000_000
	d := make([]byte, 8)
	binary.LittleEndian.PutUint64(d, ft+5) // Bruchteil einer Sekunde faellt weg
	if got, ok := twrpTime(d); !ok || !got.Equal(tm) {
		t.Fatal(got, ok)
	}
	if _, ok := twrpTime(d[:4]); ok {
		t.Fatal("zu kurz")
	}
	if _, ok := twrpTime(make([]byte, 8)); ok {
		t.Fatal("0 ist kein Token")
	}
}

func TestSnapFilePath(t *testing.T) {
	ds, root, t1, t2 := pvSetup(t)
	if b, sub, ok := snapBase(root); !ok || b != ds || sub != "share" {
		t.Fatalf("snapBase: %q %q %v", b, sub, ok)
	}
	l := listSnaps(ds)
	if len(l) != 2 || !l[0].t.Equal(t2) || !l[1].t.Equal(t1) {
		t.Fatalf("Reihenfolge neueste zuerst: %+v", l)
	}
	p, ok := snapFilePath(root, t1, `dir\a.txt`)
	if !ok {
		t.Fatal("Snapshot nicht gefunden")
	}
	if b, _ := os.ReadFile(p); string(b) != "daily-1" {
		t.Fatalf("falscher Snapshot: %q (%s)", b, p)
	}
	if _, ok := snapFilePath(root, t1.Add(time.Second), `dir\a.txt`); ok {
		t.Fatal("unbekannte Zeit darf nicht passen")
	}
	if _, ok := snapFilePath(root, t1, `..\..\x`); ok {
		t.Fatal("Pfad-Traversal im Snapshot")
	}
	if _, ok := snapFilePath(t.TempDir(), t1, ""); ok {
		t.Fatal("ohne .zfs keine Vorgaengerversionen")
	}
}

func pvIoctl(id [16]byte, maxOut uint32) []byte {
	b := make([]byte, 64+56)
	body := b[64:]
	binary.LittleEndian.PutUint16(body[0:2], 57)
	binary.LittleEndian.PutUint32(body[4:8], fsctlEnumSnapshots)
	copy(body[8:24], id[:])
	binary.LittleEndian.PutUint32(body[44:48], maxOut)
	return b
}

func TestEnumSnapshotsIoctl(t *testing.T) {
	_, root, t1, t2 := pvSetup(t)
	srv := NewServer()
	c := newConn(srv)
	c.sessions[1] = &session{authenticated: true, user: "me"}
	id := c.newFileID()
	c.files[id] = &openFile{path: root, isDir: true, sh: &Share{Name: "s", Root: root, Snaps: true}}
	h := parsedHeader{cmd: cmdIoctl, messageID: 1, sessionID: 1}
	run := func(max uint32) (uint32, []byte) {
		resp := c.handleIoctl(pvIoctl(id, max), h)
		st := binary.LittleEndian.Uint32(resp[8:12])
		body := resp[64:]
		n := binary.LittleEndian.Uint32(body[36:40])
		return st, body[48 : 48+n]
	}
	st, out := run(4096)
	if st != 0 || len(out) < 12 {
		t.Fatalf("Status %x, %d Byte", st, len(out))
	}
	if binary.LittleEndian.Uint32(out[0:4]) != 2 || binary.LittleEndian.Uint32(out[4:8]) != 2 {
		t.Fatal("Anzahl")
	}
	size := int(binary.LittleEndian.Uint32(out[8:12]))
	if size != len(out)-12 {
		t.Fatalf("SnapShotArraySize %d, Daten %d", size, len(out)-12)
	}
	u := make([]uint16, size/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(out[12+2*i:])
	}
	want := string(utf16.Decode(nil)) + gmtToken(t2) + "\x00" + gmtToken(t1) + "\x00\x00"
	if got := string(utf16.Decode(u)); got != want {
		t.Fatalf("Zeitmarken %q, erwartet %q", got, want)
	}
	// zu kleiner Puffer: nur der Kopf mit der noetigen Groesse
	st, out = run(20)
	if st != statusBufferOverflow || len(out) != 12 || binary.LittleEndian.Uint32(out[4:8]) != 0 ||
		int(binary.LittleEndian.Uint32(out[8:12])) != size {
		t.Fatalf("Overflow: Status %x, %d Byte", st, len(out))
	}
	// erste Abfrage des Explorers (16 Byte): Erfolg mit Anzahl und Groesse, keine Liste
	st, out = run(16)
	if st != 0 || len(out) != 12 || binary.LittleEndian.Uint32(out[0:4]) != 2 || binary.LittleEndian.Uint32(out[4:8]) != 0 ||
		int(binary.LittleEndian.Uint32(out[8:12])) != size {
		t.Fatalf("16-Byte-Abfrage: Status %x, %d Byte", st, len(out))
	}
	if st, _ = run(8); st != statusBufferTooSmall {
		t.Fatalf("Puffer < 12: %x", st)
	}
	// Schalter Snapshots (.zfs) aus: leere Liste
	c.files[id].sh = &Share{Name: "s", Root: root}
	if st, out = run(4096); st != 0 || binary.LittleEndian.Uint32(out[0:4]) != 0 || len(out) != 12 {
		t.Fatalf("Schalter aus: Status %x, %d Byte", st, len(out))
	}
	c.files[id].sh = &Share{Name: "s", Root: t.TempDir(), Snaps: true}
	// Dataset ohne Snapshots: erfolgreich, aber leer
	c.files[id].sh = &Share{Name: "s", Root: t.TempDir()}
	if st, out = run(4096); st != 0 || binary.LittleEndian.Uint32(out[0:4]) != 0 || len(out) != 12 {
		t.Fatalf("keine Snapshots: Status %x, %d Byte", st, len(out))
	}
}
