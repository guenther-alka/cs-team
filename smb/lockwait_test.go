package smb

import (
	"encoding/binary"
	"path/filepath"
	"testing"
)

// TestLockWait: einzelnes Element ohne FAIL_IMMEDIATELY wartet (PENDING/ASYNC) und wird bei Unlock,
// Close und Verbindungsende des Halters gewaehrt; CANCEL und Close des wartenden Handles -> CANCELLED;
// mit FAIL_IMMEDIATELY oder mehreren Elementen weiter sofort LOCK_NOT_GRANTED.
func TestLockWait(t *testing.T) {
	s := &Server{}
	type peer struct {
		c   *conn
		id  [16]byte
		of  *openFile
		got [][]byte
	}
	mk := func() *peer {
		p := &peer{c: newConn(s)}
		p.c.sessions[1] = &session{authenticated: true}
		p.c.send = func(r []byte) { p.got = append(p.got, r) }
		p.of = &openFile{path: filepath.FromSlash("/share/f.mdb")}
		p.id = p.c.newFileID()
		p.c.files[p.id] = p.of
		return p
	}
	st := func(r []byte) uint32 { return binary.LittleEndian.Uint32(r[8:12]) }
	h := func(mid uint64) parsedHeader { return parsedHeader{cmd: cmdLock, sessionID: 1, messageID: mid} }
	a, b := mk(), mk()

	if r := a.c.handleLock(lockReq(a.id, [3]uint64{0, 10, lockExclusive}), h(1)); st(r) != statusSuccess {
		t.Fatalf("a lock: 0x%08x", st(r))
	}
	if r := b.c.handleLock(lockReq(b.id, [3]uint64{0, 10, lockExclusive | lockFailImmediately}), h(2)); st(r) != statusLockNotGranted {
		t.Fatalf("FAIL_IMMEDIATELY: 0x%08x", st(r))
	}
	if r := b.c.handleLock(lockReq(b.id, [3]uint64{0, 10, lockShared}, [3]uint64{50, 10, lockShared}), h(3)); st(r) != statusLockNotGranted {
		t.Fatalf("mehrere Elemente: 0x%08x", st(r))
	}
	// 1) warten, Unlock des Halters gewaehrt
	r := b.c.handleLock(lockReq(b.id, [3]uint64{5, 10, lockExclusive}), h(4))
	if st(r) != statusPending || binary.LittleEndian.Uint32(r[16:20])&flagsAsync == 0 {
		t.Fatalf("erwartet PENDING/ASYNC: 0x%08x", st(r))
	}
	aid := binary.LittleEndian.Uint64(r[32:40])
	if len(b.got) != 0 {
		t.Fatal("darf vor der Freigabe nicht gewaehrt werden")
	}
	a.c.handleLock(lockReq(a.id, [3]uint64{0, 10, lockUnlock}), h(5))
	if len(b.got) != 1 || st(b.got[0]) != statusSuccess || binary.LittleEndian.Uint64(b.got[0][32:40]) != aid ||
		binary.LittleEndian.Uint64(b.got[0][24:32]) != 4 {
		t.Fatalf("nach Unlock erwartet asynchrone Erfolgsantwort fuer mid 4, got %d", len(b.got))
	}
	if !a.c.ioConflict(a.of, 6, 2, false) {
		t.Fatal("b muss die Sperre jetzt halten")
	}
	// 2) a wartet auf b, CANCEL ueber AsyncId
	r = a.c.handleLock(lockReq(a.id, [3]uint64{0, 20, lockShared}), h(6))
	cancel := make([]byte, 64)
	binary.LittleEndian.PutUint32(cancel[16:20], flagsAsync)
	copy(cancel[32:40], r[32:40])
	a.c.cancel(cancel)
	if len(a.got) != 1 || st(a.got[0]) != statusCancelled {
		t.Fatal("CANCEL muss STATUS_CANCELLED liefern")
	}
	// 3) a wartet erneut, CANCEL ueber MessageId (ohne ASYNC-Flag)
	a.c.handleLock(lockReq(a.id, [3]uint64{0, 20, lockShared}), h(7))
	cancel = make([]byte, 64)
	binary.LittleEndian.PutUint64(cancel[24:32], 7)
	a.c.cancel(cancel)
	if len(a.got) != 2 || st(a.got[1]) != statusCancelled {
		t.Fatal("CANCEL ueber MessageId muss STATUS_CANCELLED liefern")
	}
	// 4) a wartet, Verbindungsende von b gewaehrt
	a.c.handleLock(lockReq(a.id, [3]uint64{0, 20, lockShared}), h(8))
	b.c.closeAll()
	if len(a.got) != 3 || st(a.got[2]) != statusSuccess {
		t.Fatal("Verbindungsende des Halters muss die wartende Sperre gewaehren")
	}
	// 5) c haelt, a wartet, Close des wartenden Handles von a -> CANCELLED, keine Sperre fuer a
	c := mk()
	c.c.handleLock(lockReq(c.id, [3]uint64{100, 10, lockExclusive}), h(9))
	a.c.handleLock(lockReq(a.id, [3]uint64{100, 10, lockExclusive}), h(10))
	closeReq := make([]byte, 64+24)
	binary.LittleEndian.PutUint16(closeReq[64:66], 24)
	copy(closeReq[64+8:64+24], a.id[:])
	a.c.handleClose(closeReq, parsedHeader{cmd: cmdClose, sessionID: 1})
	if len(a.got) != 4 || st(a.got[3]) != statusCancelled {
		t.Fatal("Close des wartenden Handles muss STATUS_CANCELLED liefern")
	}
	if len(s.locks.waiters) != 0 {
		t.Fatalf("Warteliste nicht leer: %d", len(s.locks.waiters))
	}
}
