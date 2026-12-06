package smb

import (
	"encoding/binary"
	"testing"
	"time"
)

// TestPlainLease (0.80.5): Freigabe ohne macOS/Time Machine - es wird nur Lesen (R) gewaehrt, ein anderer Client
// bricht den Lease ohne Bestaetigung (kein Warten), und neben einem fremden Schreiber gibt es keinen Lease.
func TestPlainLease(t *testing.T) {
	root := t.TempDir()
	srv := NewServer() // kein SetMac
	sh := &Share{Name: "daten", Root: root, Mode: ShareGuest}
	got := make(chan []byte, 8)
	mk := func(sid uint64, user string) *conn {
		c := newConn(srv)
		c.sessions[sid] = &session{authenticated: true, user: user}
		c.trees[1] = &tree{root: root, sh: sh}
		c.send = func(b []byte) { got <- b }
		t.Cleanup(c.closeAll)
		return c
	}
	hdr := func(sid uint64) parsedHeader {
		return parsedHeader{cmd: cmdCreate, messageID: 1, treeID: 1, sessionID: sid}
	}
	lease := func(key string, state uint32) []ctxOut {
		rq := make([]byte, 52)
		copy(rq, key)
		binary.LittleEndian.PutUint32(rq[16:20], state)
		return []ctxOut{{"RqLs", rq}}
	}
	a, b := mk(1, "alice"), mk(2, "bob")
	resp := a.handleCreate(createWithCtx("f", lease("key-A-0123456789", 7)), hdr(1))
	if binary.LittleEndian.Uint32(resp[8:12]) != statusSuccess || resp[64+2] != oplockLease {
		t.Fatalf("create A: %08x oplock %x", binary.LittleEndian.Uint32(resp[8:12]), resp[64+2])
	}
	if st := leaseStateOf(t, resp); st != leaseRead {
		t.Fatalf("gewaehrter Zustand 0x%x, erwartet R (1)", st)
	}
	// B oeffnet: Bruch an A ohne Bestaetigung, B wartet nicht
	done := make(chan []byte, 1)
	go func() { done <- b.handleCreate(createWithCtx("f", lease("key-B-0123456789", 7)), hdr(2)) }()
	select {
	case m := <-got:
		body := m[64:]
		if binary.LittleEndian.Uint16(m[12:14]) != cmdOplockBreak || binary.LittleEndian.Uint32(body[4:8])&1 != 0 ||
			string(body[8:24]) != "key-A-0123456789" || binary.LittleEndian.Uint32(body[24:28]) != leaseRead {
			t.Fatalf("Bruch: % x", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kein Lease Break")
	}
	select {
	case r := <-done:
		if binary.LittleEndian.Uint32(r[8:12]) != statusSuccess {
			t.Fatalf("create B: %08x", binary.LittleEndian.Uint32(r[8:12]))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("B wartete auf eine Bestaetigung, die nicht verlangt wird")
	}
	// Verzeichnis: kein Lease
	dir := createWithCtx("d", lease("key-D-0123456789", 1))
	binary.LittleEndian.PutUint32(dir[64+36:], 0x1) // CreateOptions: FILE_DIRECTORY_FILE
	if r := a.handleCreate(dir, hdr(1)); binary.LittleEndian.Uint32(r[8:12]) == statusSuccess && r[64+2] == oplockLease {
		t.Fatal("Lease auf Verzeichnis gewaehrt")
	}
}

// leaseStateOf: Lease-Zustand aus dem RqLs-Kontext der Create-Antwort
func leaseStateOf(t *testing.T, resp []byte) uint32 {
	t.Helper()
	body := resp[64:]
	off := int(binary.LittleEndian.Uint32(body[80:84]))
	ln := int(binary.LittleEndian.Uint32(body[84:88]))
	if off == 0 || ln == 0 {
		t.Fatal("keine Create-Kontexte in der Antwort")
	}
	ctx := resp[off : off+ln]
	for len(ctx) >= 16 {
		next := int(binary.LittleEndian.Uint32(ctx[0:4]))
		no := int(binary.LittleEndian.Uint16(ctx[4:6]))
		nl := int(binary.LittleEndian.Uint16(ctx[6:8]))
		do := int(binary.LittleEndian.Uint16(ctx[10:12]))
		if string(ctx[no:no+nl]) == "RqLs" {
			return binary.LittleEndian.Uint32(ctx[do+16 : do+20])
		}
		if next == 0 {
			break
		}
		ctx = ctx[next:]
	}
	t.Fatal("kein RqLs in der Antwort")
	return 0
}
