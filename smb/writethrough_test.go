package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func wtWriteMsg(id [16]byte, flags uint32, data string) []byte {
	b := make([]byte, 64+48+len(data))
	body := b[64:]
	binary.LittleEndian.PutUint16(body[0:2], 49)
	binary.LittleEndian.PutUint16(body[2:4], 64+48)
	binary.LittleEndian.PutUint32(body[4:8], uint32(len(data)))
	copy(body[16:32], id[:])
	binary.LittleEndian.PutUint32(body[44:48], flags)
	copy(b[64+48:], data)
	return b
}

// Write-through: SMB2_WRITEFLAG_WRITE_THROUGH und FILE_WRITE_THROUGH (Oeffnen) fuehren zu fsync, bevor der Server
// antwortet; ein normales Write nicht (ZFS sync=standard: der Rest folgt mit der Transaktionsgruppe).
func TestWriteThroughSyncs(t *testing.T) {
	syncs := 0
	old := syncFile
	syncFile = func(f *os.File) error { syncs++; return old(f) }
	defer func() { syncFile = old }()

	srv := NewServer()
	c := newConn(srv)
	c.sessions[1] = &session{authenticated: true, user: "me"}
	f, err := os.Create(filepath.Join(t.TempDir(), "f.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	of := &openFile{path: f.Name(), relPath: "f.bin", f: f}
	id := c.newFileID()
	c.files[id] = of
	h := parsedHeader{cmd: cmdWrite, messageID: 1, sessionID: 1}
	status := func(resp []byte) uint32 { return binary.LittleEndian.Uint32(resp[8:12]) }

	if st := status(c.handleWrite(wtWriteMsg(id, 0, "abc"), h)); st != 0 || syncs != 0 {
		t.Fatalf("normales Write: Status %x, %d fsync (erwartet 0)", st, syncs)
	}
	if st := status(c.handleWrite(wtWriteMsg(id, 1, "abc"), h)); st != 0 || syncs != 1 {
		t.Fatalf("Write mit WRITE_THROUGH-Flag: Status %x, %d fsync (erwartet 1)", st, syncs)
	}
	of.writeThru = true // geoeffnet mit FILE_WRITE_THROUGH
	if st := status(c.handleWrite(wtWriteMsg(id, 0, "abc"), h)); st != 0 || syncs != 2 {
		t.Fatalf("Handle mit FILE_WRITE_THROUGH: Status %x, %d fsync (erwartet 2)", st, syncs)
	}
	syncFile = func(*os.File) error { return os.ErrInvalid }
	if st := status(c.handleWrite(wtWriteMsg(id, 1, "abc"), h)); st != statusUnexpectedIOError {
		t.Fatalf("fsync-Fehler muss gemeldet werden: %x", st)
	}
}

func TestParseWriteThroughOptions(t *testing.T) {
	var id [16]byte
	if w, ok := parseWriteReq(wtWriteMsg(id, 1, "x")); !ok || !w.thru {
		t.Fatal("Flag 0x1 = write-through")
	}
	if w, ok := parseWriteReq(wtWriteMsg(id, 2, "x")); !ok || w.thru {
		t.Fatal("Flag 0x2 (unbuffered) ist kein write-through")
	}
	create := func(opts uint32) createReq {
		m := make([]byte, 64+56)
		binary.LittleEndian.PutUint32(m[64+40:64+44], opts)
		r, ok := parseCreateReq(m)
		if !ok {
			t.Fatal("parse")
		}
		return r
	}
	if !create(0x2).writeThru || create(0x1000).writeThru || !create(0x1000).delOnClose {
		t.Fatal("CreateOptions FILE_WRITE_THROUGH = 0x2")
	}
}
