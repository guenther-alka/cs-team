package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func ccMsg(ctl uint32, id [16]byte, in []byte, maxOut uint32) []byte {
	b := make([]byte, 64+56+len(in))
	body := b[64:]
	binary.LittleEndian.PutUint16(body[0:2], 57)
	binary.LittleEndian.PutUint32(body[4:8], ctl)
	copy(body[8:24], id[:])
	binary.LittleEndian.PutUint32(body[24:28], 64+56)
	binary.LittleEndian.PutUint32(body[28:32], uint32(len(in)))
	binary.LittleEndian.PutUint32(body[44:48], maxOut)
	copy(b[64+56:], in)
	return b
}

func ccIn(key []byte, chunks ...[3]uint64) []byte {
	in := make([]byte, 32+24*len(chunks))
	copy(in, key)
	binary.LittleEndian.PutUint32(in[24:28], uint32(len(chunks)))
	for i, c := range chunks {
		e := in[32+24*i:]
		binary.LittleEndian.PutUint64(e[0:8], c[0])
		binary.LittleEndian.PutUint64(e[8:16], c[1])
		binary.LittleEndian.PutUint32(e[16:20], uint32(c[2]))
	}
	return in
}

type ccEnv struct {
	c        *conn
	srcID    [16]byte
	dstID    [16]byte
	dstPath  string
	h        parsedHeader
	srcBytes []byte
}

func ccSetup(t *testing.T, size int) *ccEnv {
	t.Helper()
	dir := t.TempDir()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*7 + i/251)
	}
	sp, dp := filepath.Join(dir, "src.bin"), filepath.Join(dir, "dst.bin")
	if err := os.WriteFile(sp, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sf, err := os.Open(sp)
	if err != nil {
		t.Fatal(err)
	}
	df, err := os.OpenFile(dp, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sf.Close(); df.Close() })
	c := newConn(NewServer())
	c.sessions[1] = &session{authenticated: true, user: "me"}
	e := &ccEnv{c: c, dstPath: dp, srcBytes: data, h: parsedHeader{cmd: cmdIoctl, messageID: 1, sessionID: 1}}
	e.srcID, e.dstID = c.newFileID(), c.newFileID()
	c.files[e.srcID] = &openFile{path: sp, relPath: "src.bin", f: sf}
	c.files[e.dstID] = &openFile{path: dp, relPath: "dst.bin", f: df}
	return e
}

func ccStatus(resp []byte) uint32 { return binary.LittleEndian.Uint32(resp[8:12]) }
func ccOut(resp []byte) []byte {
	body := resp[64:]
	return body[48 : 48+binary.LittleEndian.Uint32(body[36:40])]
}

func (e *ccEnv) key(t *testing.T) []byte {
	t.Helper()
	resp := e.c.handleIoctl(ccMsg(fsctlRequestResumeKey, e.srcID, nil, 64), e.h)
	if ccStatus(resp) != 0 || len(ccOut(resp)) != 28 {
		t.Fatalf("Fortsetzungsschluessel: Status %x, %d Byte", ccStatus(resp), len(ccOut(resp)))
	}
	return ccOut(resp)[:24]
}

func TestResumeKeyAndCopy(t *testing.T) {
	e := ccSetup(t, 2500)
	key := e.key(t)
	if string(e.key(t)) != string(key) {
		t.Fatal("der Schluessel muss je Handle stabil sein")
	}
	// zwei Bloecke, der zweite an anderer Stelle im Ziel
	resp := e.c.handleIoctl(ccMsg(fsctlSrvCopyChunkWrite, e.dstID, ccIn(key, [3]uint64{0, 0, 1000}, [3]uint64{1000, 1500, 1500}), 64), e.h)
	if ccStatus(resp) != 0 {
		t.Fatalf("Status %x", ccStatus(resp))
	}
	out := ccOut(resp)
	if len(out) != 12 || binary.LittleEndian.Uint32(out[0:4]) != 2 || binary.LittleEndian.Uint32(out[4:8]) != 0 ||
		binary.LittleEndian.Uint32(out[8:12]) != 2500 {
		t.Fatalf("Antwort %v", out)
	}
	got, _ := os.ReadFile(e.dstPath)
	if len(got) != 3000 || string(got[:1000]) != string(e.srcBytes[:1000]) || string(got[1500:]) != string(e.srcBytes[1000:]) {
		t.Fatalf("Zieldatei falsch (%d Byte)", len(got))
	}
	if !e.c.files[e.dstID].written.Load() || !e.c.files[e.srcID].audRead.Load() {
		t.Fatal("Audit-Markierungen fehlen")
	}
}

func TestCopyChunkLimitsAndErrors(t *testing.T) {
	e := ccSetup(t, 100)
	key := e.key(t)
	run := func(id [16]byte, in []byte) uint32 {
		return ccStatus(e.c.handleIoctl(ccMsg(fsctlSrvCopyChunk, id, in, 64), e.h))
	}
	// zu viele Bloecke / Block zu gross / Laenge 0 / keine Bloecke: Parameterfehler mit den Grenzen des Servers
	many := make([][3]uint64, 17)
	for i := range many {
		many[i] = [3]uint64{0, 0, 1}
	}
	for name, in := range map[string][]byte{
		"17 Bloecke":   ccIn(key, many...),
		"zu gross":     ccIn(key, [3]uint64{0, 0, ccMaxChunkSize + 1}),
		"Laenge 0":     ccIn(key, [3]uint64{0, 0, 0}),
		"ohne Bloecke": ccIn(key),
	} {
		resp := e.c.handleIoctl(ccMsg(fsctlSrvCopyChunk, e.dstID, in, 64), e.h)
		out := ccOut(resp)
		if ccStatus(resp) != statusInvalidParameter || len(out) != 12 || binary.LittleEndian.Uint32(out[0:4]) != ccMaxChunks ||
			binary.LittleEndian.Uint32(out[4:8]) != ccMaxChunkSize || binary.LittleEndian.Uint32(out[8:12]) != ccMaxTotal {
			t.Fatalf("%s: Status %x, Grenzen %v", name, ccStatus(resp), out)
		}
	}
	bad := append([]byte{}, key...)
	bad[20] ^= 0xff // Wert einer anderen Verbindung
	if st := run(e.dstID, ccIn(bad, [3]uint64{0, 0, 10})); st != statusObjectNameNotFound {
		t.Fatalf("fremder Schluessel: %x", st)
	}
	if st := run(e.dstID, ccIn(key[:20], [3]uint64{0, 0, 10})); st == 0 {
		t.Fatal("zu kurzer Schluessel")
	}
	if st := run([16]byte{9}, ccIn(key, [3]uint64{0, 0, 10})); st != statusInvalidHandle {
		t.Fatalf("unbekanntes Ziel: %x", st)
	}
	if st := run(e.dstID, ccIn(key, [3]uint64{500, 0, 10})); st != statusEndOfFile {
		t.Fatalf("hinter dem Dateiende: %x", st)
	}
	// Quelle kuerzer als der Block: teilweise kopiert, Rest meldet ChunkBytesWritten
	resp := e.c.handleIoctl(ccMsg(fsctlSrvCopyChunk, e.dstID, ccIn(key, [3]uint64{40, 0, 100}), 64), e.h)
	out := ccOut(resp)
	if ccStatus(resp) != 0 || binary.LittleEndian.Uint32(out[0:4]) != 0 || binary.LittleEndian.Uint32(out[4:8]) != 60 ||
		binary.LittleEndian.Uint32(out[8:12]) != 60 {
		t.Fatalf("Teilblock: Status %x, %v", ccStatus(resp), out)
	}
	// Ausgabepuffer zu klein
	if st := ccStatus(e.c.handleIoctl(ccMsg(fsctlSrvCopyChunk, e.dstID, ccIn(key, [3]uint64{0, 0, 10}), 8), e.h)); st != statusBufferTooSmall {
		t.Fatalf("Puffer: %x", st)
	}
	// ohne Anmeldung
	e2 := parsedHeader{cmd: cmdIoctl, messageID: 1, sessionID: 7}
	if st := ccStatus(e.c.handleIoctl(ccMsg(fsctlSrvCopyChunk, e.dstID, ccIn(key, [3]uint64{0, 0, 10}), 64), e2)); st != statusAccessDenied {
		t.Fatalf("nicht angemeldet: %x", st)
	}
}
