package smb

import (
	"encoding/binary"
	"testing"
	"time"
)

// TestLeaseBreak: Client A haelt einen RW-Lease; Client B oeffnet dieselbe Datei und wartet, bis A den Bruch
// bestaetigt. Eigener Schluessel bricht nicht, ein stummer Client wird nach leaseBreakWait uebergangen.
func TestLeaseBreak(t *testing.T) {
	old := leaseBreakWait
	defer func() { leaseBreakWait = old }()
	root := t.TempDir()
	srv := NewServer()
	srv.SetMac(true, "Xserve", true)
	sh := &Share{Name: "tm", Root: root, Mode: ShareGuest, TM: true}
	var got chan []byte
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
	got = make(chan []byte, 8)
	a, b := mk(1, "alice"), mk(2, "bob")
	resp := a.handleCreate(createWithCtx("f", lease("key-A-0123456789", 3)), hdr(1))
	if binary.LittleEndian.Uint32(resp[8:12]) != statusSuccess || resp[64+2] != oplockLease {
		t.Fatalf("create A: %08x oplock %x", binary.LittleEndian.Uint32(resp[8:12]), resp[64+2])
	}
	// eigener Schluessel auf zweitem Handle: kein Bruch, kein Warten
	if st := binary.LittleEndian.Uint32(a.handleCreate(createWithCtx("f", lease("key-A-0123456789", 3)), hdr(1))[8:12]); st != statusSuccess {
		t.Fatalf("zweites Handle A: %08x", st)
	}
	select {
	case m := <-got:
		t.Fatalf("unerwarteter Bruch: % x", m[:20])
	default:
	}

	done := make(chan []byte, 1)
	go func() { done <- b.handleCreate(createWithCtx("f", lease("key-B-0123456789", 3)), hdr(2)) }()
	var m []byte
	select {
	case m = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("kein Lease Break")
	}
	if binary.LittleEndian.Uint16(m[12:14]) != cmdOplockBreak || binary.LittleEndian.Uint64(m[24:32]) != 0xFFFFFFFFFFFFFFFF {
		t.Fatalf("falsche Meldung: cmd %x mid %x", binary.LittleEndian.Uint16(m[12:14]), binary.LittleEndian.Uint64(m[24:32]))
	}
	body := m[64:]
	if len(body) != 44 || binary.LittleEndian.Uint32(body[4:8])&1 == 0 || string(body[8:24]) != "key-A-0123456789" ||
		binary.LittleEndian.Uint32(body[24:28]) != 3 || binary.LittleEndian.Uint32(body[28:32]) != 0 {
		t.Fatalf("Bruch-Body: % x", body)
	}
	select {
	case <-done:
		t.Fatal("B hat nicht auf die Bestaetigung gewartet")
	case <-time.After(150 * time.Millisecond):
	}
	ack := make([]byte, 64+36)
	binary.LittleEndian.PutUint16(ack[64:66], 36)
	copy(ack[64+8:], "key-A-0123456789")
	if r := a.handleOplockBreak(ack, parsedHeader{cmd: cmdOplockBreak, sessionID: 1}); binary.LittleEndian.Uint32(r[8:12]) != statusSuccess {
		t.Fatalf("Ack: %08x", binary.LittleEndian.Uint32(r[8:12]))
	}
	select {
	case r := <-done:
		if st := binary.LittleEndian.Uint32(r[8:12]); st != statusSuccess {
			t.Fatalf("create B: %08x", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("B blieb haengen")
	}

	// stummer Halter (B hat jetzt den Lease, A ist auf NONE): C oeffnet, B antwortet nie
	leaseBreakWait = 150 * time.Millisecond
	c := mk(3, "carol")
	start := time.Now()
	if st := binary.LittleEndian.Uint32(c.handleCreate(createWithCtx("f", nil), hdr(3))[8:12]); st != statusSuccess {
		t.Fatalf("create C: %08x", st)
	}
	if time.Since(start) < 140*time.Millisecond {
		t.Fatal("C wartete nicht auf B")
	}

	// Verbindungsende gibt Wartende frei
	got = make(chan []byte, 8)
	srv2 := NewServer()
	srv2.SetMac(true, "Xserve", true)
	a2, b2 := newConn(srv2), newConn(srv2)
	for i, c := range []*conn{a2, b2} {
		c.sessions[uint64(i+1)] = &session{authenticated: true, user: "u"}
		c.trees[1] = &tree{root: root, sh: sh}
		c.send = func(x []byte) { got <- x }
		t.Cleanup(c.closeAll)
	}
	leaseBreakWait = 5 * time.Second
	a2.handleCreate(createWithCtx("g", lease("key-G-0123456789", 3)), hdr(1))
	d2 := make(chan struct{})
	go func() { b2.handleCreate(createWithCtx("g", nil), hdr(2)); close(d2) }()
	<-got
	a2.closeAll()
	select {
	case <-d2:
	case <-time.After(2 * time.Second):
		t.Fatal("Verbindungsende hat den Wartenden nicht befreit")
	}
}
