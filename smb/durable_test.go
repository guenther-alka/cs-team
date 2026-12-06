package smb

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// createWithCtx: Create-Request mit angehaengten Create-Contexts (Kette wie beim Mac)
func createWithCtx(name string, list []ctxOut) []byte {
	msg := reqCreate(1, 1, 1, name, 5, false)
	chain := withCreateCtxs(make([]byte, createRespFixed), list)[createRespFixed:]
	for len(msg)%8 != 0 {
		msg = append(msg, 0)
	}
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset:], uint32(len(msg)))
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset+4:], uint32(len(chain)))
	return append(msg, chain...)
}

func respCtx(resp []byte, name string) []byte {
	b := resp[64:]
	off, n := int(binary.LittleEndian.Uint32(b[80:84])), int(binary.LittleEndian.Uint32(b[84:88]))
	if n == 0 || off+n > len(resp) {
		return nil
	}
	fake := make([]byte, 64+56)
	binary.LittleEndian.PutUint32(fake[64+createCtxOffset:], 64+56)
	binary.LittleEndian.PutUint32(fake[64+createCtxOffset+4:], uint32(n))
	d, _ := createCtx(append(fake, resp[off:off+n]...), name)
	return d
}

// TestDurableReconnect: Verbindung reisst ab -> Handle bleibt (Freigabemodus, Datei), derselbe Benutzer nimmt es
// mit DH2C auf neuer Verbindung wieder auf (gleiche FileId, Schreibposition/Inhalt erhalten); fremder Benutzer
// und falsche Freigabe nicht; nach Ablauf ist es freigegeben.
func TestDurableReconnect(t *testing.T) {
	root := t.TempDir()
	srv := NewServer()
	srv.SetMac(true, "Xserve", true)
	sh := &Share{Name: "tm", Root: root, Mode: ShareGuest, TM: true}
	mk := func(sid uint64, user string) *conn {
		c := newConn(srv)
		c.sessions[sid] = &session{authenticated: true, user: user}
		c.trees[1] = &tree{root: root, sh: sh}
		return c
	}
	hdr := func(sid uint64) parsedHeader {
		return parsedHeader{cmd: cmdCreate, messageID: 1, treeID: 1, sessionID: sid}
	}
	guid := make([]byte, 16)
	copy(guid, "0123456789abcdef")
	rq := make([]byte, 52)
	copy(rq, "leasekey-0123456")
	binary.LittleEndian.PutUint32(rq[16:20], 3)
	dh := make([]byte, 32)
	binary.LittleEndian.PutUint32(dh[0:4], 5000)
	copy(dh[16:], guid)

	c1 := mk(1, "alice")
	resp := c1.handleCreate(createWithCtx("band", []ctxOut{{"DH2Q", dh}, {"RqLs", rq}}), hdr(1))
	if st := binary.LittleEndian.Uint32(resp[8:12]); st != statusSuccess {
		t.Fatalf("create: %08x", st)
	}
	if d := respCtx(resp, "DH2Q"); len(d) != 8 || binary.LittleEndian.Uint32(d[0:4]) != 5000 {
		t.Fatalf("DH2Q reply: % x", d)
	}
	var id [16]byte
	copy(id[:], resp[64+64:64+80])
	of, ok := c1.openOf(id)
	if !ok || !of.durable {
		t.Fatalf("handle not durable: %v", ok)
	}
	of.f.WriteString("hello")
	c1.closeAll() // Verbindung weg: Handle wird geparkt, Datei bleibt offen
	if _, err := of.f.WriteString(" world"); err != nil {
		t.Fatal("parked handle closed:", err)
	}

	dc := make([]byte, 36)
	copy(dc[0:16], id[:])
	copy(dc[16:32], guid)
	rec := func(c *conn, sid uint64) []byte {
		return c.handleCreate(createWithCtx("", []ctxOut{{"DH2C", dc}, {"RqLs", rq}}), hdr(sid))
	}
	if st := binary.LittleEndian.Uint32(rec(mk(2, "bob"), 2)[8:12]); st != statusObjectNameNotFound {
		t.Fatalf("fremder Benutzer: %08x", st)
	}
	c2 := mk(3, "alice")
	resp = rec(c2, 3)
	if st := binary.LittleEndian.Uint32(resp[8:12]); st != statusSuccess {
		t.Fatalf("reconnect: %08x", st)
	}
	var id2 [16]byte
	copy(id2[:], resp[64+64:64+80])
	if id2 != id {
		t.Fatalf("FileId changed: % x -> % x", id, id2)
	}
	if of2, ok := c2.openOf(id); !ok || of2 != of {
		t.Fatal("handle not restored")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "band")); string(got) != "hello world" {
		t.Fatalf("content %q", got)
	}
	if st := binary.LittleEndian.Uint32(rec(mk(4, "alice"), 4)[8:12]); st != statusObjectNameNotFound {
		t.Fatalf("zweite Uebernahme: %08x", st)
	}

	// Ablauf: Handle wird nach der gewaehrten Zeit freigegeben
	c2.closeAll()
	srv.dur.mu.Lock()
	for _, e := range srv.dur.m {
		e.timer.Reset(10 * time.Millisecond)
	}
	srv.dur.mu.Unlock()
	time.Sleep(200 * time.Millisecond)
	if _, err := of.f.WriteString("x"); err == nil {
		t.Fatal("expired handle still open")
	}
	srv.dur.mu.Lock()
	n := len(srv.dur.m)
	srv.dur.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d parked after expiry", n)
	}
	srv.closeDurables()
}

// TestDurableSteal: meldet sich der Mac neu, bevor der Server die tote Verbindung bemerkt, wird das Handle von
// der alten (noch laufenden) Verbindung geloest.
func TestDurableSteal(t *testing.T) {
	root := t.TempDir()
	srv := NewServer()
	srv.SetMac(true, "Xserve", true)
	sh := &Share{Name: "tm", Root: root, Mode: ShareGuest, TM: true}
	mk := func(sid uint64) *conn {
		c := newConn(srv)
		c.sessions[sid] = &session{authenticated: true, user: "alice"}
		c.trees[1] = &tree{root: root, sh: sh}
		srv.liveAdd(c)
		return c
	}
	hdr := func(sid uint64) parsedHeader {
		return parsedHeader{cmd: cmdCreate, messageID: 1, treeID: 1, sessionID: sid}
	}
	dh := make([]byte, 32)
	copy(dh[16:], "steal-guid-12345")
	rq := make([]byte, 52)
	binary.LittleEndian.PutUint32(rq[16:20], 3)
	c1 := mk(1)
	resp := c1.handleCreate(createWithCtx("band", []ctxOut{{"DH2Q", dh}, {"RqLs", rq}}), hdr(1))
	var id [16]byte
	copy(id[:], resp[64+64:64+80])
	dc := make([]byte, 36)
	copy(dc[0:16], id[:])
	copy(dc[16:32], dh[16:])
	c2 := mk(2)
	resp = c2.handleCreate(createWithCtx("", []ctxOut{{"DH2C", dc}}), hdr(2))
	if st := binary.LittleEndian.Uint32(resp[8:12]); st != statusSuccess {
		t.Fatalf("steal: %08x", st)
	}
	if _, ok := c1.openOf(id); ok {
		t.Fatal("alte Verbindung hat das Handle noch")
	}
	if _, ok := c2.openOf(id); !ok {
		t.Fatal("neue Verbindung hat das Handle nicht")
	}
	c1.closeAll() // alte Verbindung endet spaeter: darf das uebernommene Handle nicht schliessen
	if of, _ := c2.openOf(id); of.f == nil {
		t.Fatal("handle closed")
	}
	if _, err := os.Stat(filepath.Join(root, "band")); err != nil {
		t.Fatal(err)
	}
	c2.closeAll()
	srv.closeDurables()
}
