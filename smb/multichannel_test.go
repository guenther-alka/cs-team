package smb

import (
	"net"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// bindFixture: Zustandstraeger p mit zwei Sitzungen (5 alice, 6 bob), Kanal-Verbindung c2 mit Zwischensitzung fuer 5
type bindFixture struct {
	s       *Server
	p, c2   *conn
	sc      *session
	pre2    [64]byte
	origKey []byte
	newKey  []byte
}

func newBindFixture(t *testing.T) *bindFixture {
	t.Helper()
	f := &bindFixture{s: NewServer()}
	f.p, f.c2 = newConn(f.s), newConn(f.s)
	f.p.dialect, f.c2.dialect = dialect311, dialect311
	f.origKey, f.newKey = bytes.Repeat([]byte{7}, 16), bytes.Repeat([]byte{9}, 16)
	var pre1 [64]byte
	pre1[0] = 1
	f.p.sessions[5] = &session{authenticated: true, user: "alice", sessionKey: f.origKey, signingKey: signingKey311(f.origKey, pre1)}
	f.p.sessions[6] = &session{authenticated: true, user: "bob", signingKey: bytes.Repeat([]byte{3}, 16)}
	f.s.chRegister(5, f.p)
	f.s.chRegister(6, f.p)
	f.pre2[0] = 2
	f.sc = &session{authenticated: true, user: "ALICE", sessionKey: f.newKey, signingKey: signingKey311(f.newKey, f.pre2), bindTo: f.p}
	f.c2.sessions[5] = f.sc
	return f
}

func bindMsgs() (h parsedHeader, req, resp []byte) {
	h = parsedHeader{messageID: 3, sessionID: 5}
	req = append(header(cmdSessionSetup, 0, 3, 0, 5), make([]byte, 24)...)
	resp = append(header(cmdSessionSetup, statusSuccess, 3, 0, 5), make([]byte, 8)...)
	return
}

func TestBindChannel(t *testing.T) {
	f := newBindFixture(t)
	h, req, resp := bindMsgs()
	signMsg(req, f.p.sessions[5].signingKey) // die Bindungs-Anfrage traegt die Signatur der bestehenden Sitzung
	out := f.c2.finishBind(req, resp, h, f.sc, f.p, [64]byte{}, f.pre2)
	if respStatus(out) != statusSuccess {
		t.Fatalf("status 0x%x", respStatus(out))
	}
	if f.c2.prim.Load() != f.p || f.p.grp.Load() != 2 {
		t.Fatal("channel not attached")
	}
	if _, ok := f.c2.sessions[5]; ok {
		t.Fatal("scratch session remains")
	}
	if want := signingKey311(f.newKey, f.pre2); !bytes.Equal(f.c2.signKey(5), want) {
		t.Fatal("channel key not used for signing")
	}
	if f.c2.signKey(6) != nil || f.c2.encrypted(6) {
		t.Fatal("unbound session visible on the channel")
	}
	if _, ok := f.c2.authed(6); ok {
		t.Fatal("unbound session usable on the channel")
	}
	if _, ok := f.c2.authed(5); !ok {
		t.Fatal("bound session not usable")
	}
	if !bytes.Equal(f.p.signKey(5), f.p.sessions[5].signingKey) { // Erstverbindung behaelt den Sitzungsschluessel
		t.Fatal("primary key changed")
	}
}

func TestBindChannelRefused(t *testing.T) {
	f := newBindFixture(t)
	h, req, resp := bindMsgs()
	signMsg(req, bytes.Repeat([]byte{1}, 16)) // falscher Schluessel
	if st := respStatus(f.c2.finishBind(req, resp, h, f.sc, f.p, [64]byte{}, f.pre2)); st != statusAccessDenied {
		t.Fatalf("bad signature: 0x%x", st)
	}
	if f.c2.prim.Load() != nil || f.p.grp.Load() != 1 || len(f.c2.sessions) != 0 {
		t.Fatal("failed bind left state behind")
	}
	f = newBindFixture(t)
	f.sc.user = "mallory" // anderer Benutzer
	h, req, resp = bindMsgs()
	signMsg(req, f.p.sessions[5].signingKey)
	if st := respStatus(f.c2.finishBind(req, resp, h, f.sc, f.p, [64]byte{}, f.pre2)); st != statusAccessDenied {
		t.Fatalf("other user: 0x%x", st)
	}
	f = newBindFixture(t)
	h, req, resp = bindMsgs() // unsigniert
	if st := respStatus(f.c2.finishBind(req, resp, h, f.sc, f.p, [64]byte{}, f.pre2)); st != statusAccessDenied {
		t.Fatalf("unsigned: 0x%x", st)
	}
}

func TestBindCheck(t *testing.T) {
	f := newBindFixture(t)
	f.c2.sessions = map[uint64]*session{}
	if p, st := f.c2.bindCheck(5); p != f.p || st != 0 {
		t.Fatalf("expected to bind: 0x%x", st)
	}
	if _, st := f.c2.bindCheck(99); st != statusUserSessionDeleted {
		t.Fatalf("unknown session: 0x%x", st)
	}
	if _, st := f.p.bindCheck(5); st != statusRequestNotAccepted { // nicht an die eigene Verbindung
		t.Fatalf("own connection: 0x%x", st)
	}
	f.c2.cipher = 1 // anderer Cipher als die Sitzung
	if _, st := f.c2.bindCheck(5); st != statusRequestNotAccepted {
		t.Fatalf("cipher mismatch: 0x%x", st)
	}
	f.c2.cipher = 0
	f.s.Multichannel = false
	if _, st := f.c2.bindCheck(5); st != statusNotSupported {
		t.Fatalf("switched off: 0x%x", st)
	}
}

// Der Zustand lebt, bis der letzte Kanal weg ist: erst dann werden Handles geschlossen und Sitzungen ausgetragen.
func TestBindChannelLifecycle(t *testing.T) {
	f := newBindFixture(t)
	h, req, resp := bindMsgs()
	signMsg(req, f.p.sessions[5].signingKey)
	f.c2.finishBind(req, resp, h, f.sc, f.p, [64]byte{}, f.pre2)
	fp := filepath.Join(t.TempDir(), "x")
	fh, err := os.Create(fp)
	if err != nil {
		t.Fatal(err)
	}
	id := f.p.newFileID()
	f.p.files[id] = &openFile{path: fp, relPath: "x", f: fh, sess: f.p.sessions[5]}
	f.c2.closeAll() // Kanal faellt weg: Sitzung bleibt
	if len(f.p.files) != 1 || f.s.chLookup(5) != f.p {
		t.Fatal("state dropped while a channel remains")
	}
	f.p.closeAll()
	if len(f.p.files) != 0 || f.s.chLookup(5) != nil || f.s.chLookup(6) != nil {
		t.Fatal("state kept after the last channel")
	}
}

// Die Erstverbindung faellt zuerst weg, der Kanal haelt die Sitzung
func TestBindChannelPrimaryFirst(t *testing.T) {
	f := newBindFixture(t)
	h, req, resp := bindMsgs()
	signMsg(req, f.p.sessions[5].signingKey)
	f.c2.finishBind(req, resp, h, f.sc, f.p, [64]byte{}, f.pre2)
	f.p.closeAll()
	if _, ok := f.c2.authed(5); !ok || f.s.chLookup(5) != f.p {
		t.Fatal("session lost with the first connection")
	}
	f.c2.closeAll()
	if f.s.chLookup(5) != nil {
		t.Fatal("session kept after the last channel")
	}
	if f.p.grp.Load() != 0 {
		t.Fatalf("grp %d", f.p.grp.Load())
	}
}

func TestNetInterfaceInfo(t *testing.T) {
	b := netInterfaceInfo(nil)
	if len(b) == 0 {
		t.Skip("no usable interface")
	}
	if len(b)%152 != 0 {
		t.Fatalf("len %d", len(b))
	}
	for off := 0; off < len(b); off += 152 {
		next := binary.LittleEndian.Uint32(b[off:])
		if last := off+152 == len(b); (last && next != 0) || (!last && next != 152) {
			t.Fatalf("entry at %d: Next %d", off, next)
		}
		fam := binary.LittleEndian.Uint16(b[off+24:])
		if fam != 0x0002 && fam != 0x0017 {
			t.Fatalf("family 0x%x", fam)
		}
		if binary.LittleEndian.Uint64(b[off+16:]) == 0 {
			t.Fatal("link speed 0")
		}
	}
}

func TestInterfaceRDMAFlag(t *testing.T) {
	for _, on := range []bool{false, true} {
		b := netInterfaceInfo(func(net.IP) bool { return on })
		for off := 0; off+152 <= len(b); off += 152 {
			want := uint32(1)
			if on {
				want = 3
			}
			if c := binary.LittleEndian.Uint32(b[off+8:]); c != want {
				t.Fatalf("rdma=%v: capability %d", on, c)
			}
		}
	}
}