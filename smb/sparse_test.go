package smb

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func spMsg(ctl uint32, id [16]byte, in []byte, maxOut uint32) []byte {
	return ccMsg(ctl, id, in, maxOut)
}

func spPair(a, b uint64) []byte {
	in := make([]byte, 16)
	binary.LittleEndian.PutUint64(in[0:8], a)
	binary.LittleEndian.PutUint64(in[8:16], b)
	return in
}

func spEnv(t *testing.T, size int64) (*conn, [16]byte, string, parsedHeader) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.bin")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	c := newConn(NewServer())
	c.sessions[1] = &session{authenticated: true, user: "me"}
	id := c.newFileID()
	c.files[id] = &openFile{path: p, relPath: "s.bin", f: f}
	return c, id, p, parsedHeader{cmd: cmdIoctl, messageID: 1, sessionID: 1}
}

func spRanges(t *testing.T, resp []byte) [][2]uint64 {
	t.Helper()
	out := ccOut(resp)
	var r [][2]uint64
	for i := 0; i+16 <= len(out); i += 16 {
		r = append(r, [2]uint64{binary.LittleEndian.Uint64(out[i:]), binary.LittleEndian.Uint64(out[i+8:])})
	}
	return r
}

// Belegte Bereiche: die Daten liegen mitten in einer sonst leeren Datei. Mit SEEK_DATA/SEEK_HOLE (Linux, illumos, ...)
// kommt ein Bereich, der die Daten umfasst (Blockgrenzen des Dateisystems); ohne (Windows) die ganze Datei.
func TestQueryAllocatedRanges(t *testing.T) {
	const size = 3 << 20
	c, id, p, h := spEnv(t, size)
	if err := os.WriteFile(p+".w", nil, 0o644); err == nil {
		os.Remove(p + ".w")
	}
	f, _ := os.OpenFile(p, os.O_RDWR, 0o644)
	f.WriteAt(bytes.Repeat([]byte{7}, 4096), 1<<20)
	f.Close()
	resp := c.handleIoctl(spMsg(fsctlQueryAllocatedRanges, id, spPair(0, 1<<40), 4096), h)
	if ccStatus(resp) != 0 {
		t.Fatalf("Status %x", ccStatus(resp))
	}
	r := spRanges(t, resp)
	if len(r) == 0 {
		t.Fatal("keine Bereiche")
	}
	covered := false
	var prevEnd uint64
	for _, x := range r {
		if x[1] == 0 || x[0] < prevEnd || x[0]+x[1] > size {
			t.Fatalf("ungueltiger Bereich %v (Datei %d)", x, size)
		}
		prevEnd = x[0] + x[1]
		covered = covered || (x[0] <= 1<<20 && x[0]+x[1] >= 1<<20+4096)
	}
	if !covered {
		t.Fatalf("Daten nicht abgedeckt: %v", r)
	}
	if sparseSeekOK && len(r) == 1 && r[0][0] == 0 && r[0][1] == size {
		t.Skip("Dateisystem meldet keine Loecher (z.B. kein Sparse-Support im Temp-Ordner)")
	}
	// Fenster hinter dem Dateiende und leere Datei: keine Bereiche
	if r := spRanges(t, c.handleIoctl(spMsg(fsctlQueryAllocatedRanges, id, spPair(size+10, 100), 4096), h)); len(r) != 0 {
		t.Fatalf("hinter dem Ende: %v", r)
	}
	// zu kleiner Ausgabepuffer: so viele wie passen, mit Warnung
	if sparseSeekOK && len(r) >= 1 {
		resp := c.handleIoctl(spMsg(fsctlQueryAllocatedRanges, id, spPair(0, 1<<40), 8), h)
		if ccStatus(resp) != statusBufferOverflow || len(ccOut(resp)) != 0 {
			t.Fatalf("Puffer zu klein: Status %x, %d Byte", ccStatus(resp), len(ccOut(resp)))
		}
	}
	// ungueltige Eingaben
	if st := ccStatus(c.handleIoctl(spMsg(fsctlQueryAllocatedRanges, id, make([]byte, 8), 64), h)); st != statusInvalidParameter {
		t.Fatalf("zu kurze Eingabe: %x", st)
	}
	if st := ccStatus(c.handleIoctl(spMsg(fsctlQueryAllocatedRanges, id, spPair(1<<63, 1<<63), 64), h)); st != statusInvalidParameter {
		t.Fatalf("negativ: %x", st)
	}
}

func TestSetZeroData(t *testing.T) {
	c, id, p, h := spEnv(t, 0)
	data := bytes.Repeat([]byte{0xAB}, 3000)
	os.WriteFile(p, data, 0o644)
	// Mitte nullen
	if st := ccStatus(c.handleIoctl(spMsg(fsctlSetZeroData, id, spPair(1000, 2000), 0), h)); st != 0 {
		t.Fatalf("Status %x", st)
	}
	got, _ := os.ReadFile(p)
	want := append(append(append([]byte{}, data[:1000]...), make([]byte, 1000)...), data[2000:]...)
	if !bytes.Equal(got, want) {
		t.Fatal("falscher Inhalt nach Nullen")
	}
	// bis hinter das Ende: Datei wird nicht laenger
	if st := ccStatus(c.handleIoctl(spMsg(fsctlSetZeroData, id, spPair(2500, 99999), 0), h)); st != 0 {
		t.Fatalf("Status %x", st)
	}
	got, _ = os.ReadFile(p)
	if len(got) != 3000 || !bytes.Equal(got[2500:], make([]byte, 500)) || got[2499] != 0xAB {
		t.Fatalf("hinter dem Ende: %d Byte", len(got))
	}
	// Ende vor Anfang, negativer Anfang
	for _, in := range [][]byte{spPair(100, 50), spPair(1<<63, 10)} {
		if st := ccStatus(c.handleIoctl(spMsg(fsctlSetZeroData, id, in, 0), h)); st != statusInvalidParameter {
			t.Fatalf("ungueltig: %x", st)
		}
	}
	if !c.files[id].written.Load() {
		t.Fatal("Audit-Markierung")
	}
}

func TestSmallFsctls(t *testing.T) {
	c, id, _, h := spEnv(t, 10)
	if st := ccStatus(c.handleIoctl(spMsg(fsctlSetSparse, id, []byte{1}, 0), h)); st != 0 {
		t.Fatalf("SET_SPARSE: %x", st)
	}
	if st := ccStatus(c.handleIoctl(spMsg(fsctlSetSparse, id, nil, 0), h)); st != 0 {
		t.Fatalf("SET_SPARSE ohne Eingabe: %x", st)
	}
	if st := ccStatus(c.handleIoctl(spMsg(fsctlGetReparsePoint, id, nil, 1024), h)); st != statusNotAReparsePoint {
		t.Fatalf("GET_REPARSE_POINT: %x", st)
	}
	resp := c.handleIoctl(spMsg(fsctlGetCompression, id, nil, 2), h)
	if ccStatus(resp) != 0 || !bytes.Equal(ccOut(resp), []byte{0, 0}) {
		t.Fatalf("GET_COMPRESSION: %x %v", ccStatus(resp), ccOut(resp))
	}
	if st := ccStatus(c.handleIoctl(spMsg(fsctlGetCompression, id, nil, 1), h)); st != statusBufferTooSmall {
		t.Fatalf("GET_COMPRESSION Puffer: %x", st)
	}
	if st := ccStatus(c.handleIoctl(spMsg(fsctlSetZeroData, [16]byte{9}, spPair(0, 1), 0), h)); st != statusInvalidHandle {
		t.Fatalf("unbekanntes Handle: %x", st)
	}
	if st := ccStatus(c.handleIoctl(spMsg(fsctlSetSparse, id, nil, 0), parsedHeader{cmd: cmdIoctl, messageID: 1, sessionID: 5})); st != statusAccessDenied {
		t.Fatalf("nicht angemeldet: %x", st)
	}
}
