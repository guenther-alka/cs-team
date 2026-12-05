package smb

import (
	"encoding/binary"
	"testing"
)

// TestCompoundChain: zwei Elemente in einer Nachricht (das zweite verwandt) -> zwei verkettete
// Antworten, erste mit NextCommand auf 8 Byte ausgerichtet, zweite mit RELATED-Flag und dem
// geerbten Fehlerstatus des ersten Elements (MS-SMB2 3.3.5.2.7.2).
func TestCompoundChain(t *testing.T) {
	s := &Server{}
	cn := newConn(s)
	el := func(mid uint64, related bool) []byte {
		m := header(cmdIoctl, statusSuccess, mid, 0, 0)
		binary.LittleEndian.PutUint32(m[16:20], 0) // Anfrage: kein SERVER_TO_REDIR
		if related {
			binary.LittleEndian.PutUint32(m[16:20], flagsRelated)
		}
		body := make([]byte, 56)
		binary.LittleEndian.PutUint16(body[0:2], 57)
		for i := 8; i < 24; i++ {
			body[i] = 0xFF
		}
		return append(m, body...)
	}
	e1 := el(5, false)
	e1 = append(e1, make([]byte, (8-len(e1)%8)%8)...)
	binary.LittleEndian.PutUint32(e1[20:24], uint32(len(e1)))
	msg := append(e1, el(6, true)...)

	out, why := s.processFrame(cn, msg, "test", false)
	if out == nil {
		t.Fatalf("processFrame: %s", why)
	}
	next := int(binary.LittleEndian.Uint32(out[20:24]))
	if next == 0 || next%8 != 0 || next >= len(out) {
		t.Fatalf("NextCommand %d, len %d", next, len(out))
	}
	st1 := binary.LittleEndian.Uint32(out[8:12])
	r2 := out[next:]
	if binary.LittleEndian.Uint64(r2[24:32]) != 6 {
		t.Fatalf("zweite Antwort mid %d", binary.LittleEndian.Uint64(r2[24:32]))
	}
	if binary.LittleEndian.Uint32(r2[16:20])&flagsRelated == 0 {
		t.Fatal("RELATED-Flag fehlt in zweiter Antwort")
	}
	if binary.LittleEndian.Uint32(r2[20:24]) != 0 {
		t.Fatal("letzte Antwort mit NextCommand != 0")
	}
	if st1 == statusSuccess || binary.LittleEndian.Uint32(r2[8:12]) != st1 {
		t.Fatalf("Status %08x / %08x - Fehler muss vererbt werden", st1, binary.LittleEndian.Uint32(r2[8:12]))
	}
}
