package smb

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// RFC 4493, Abschnitt 4: AES-128-CMAC Testvektoren
func TestCMACRFC4493(t *testing.T) {
	key, _ := hex.DecodeString("2b7e151628aed2a6abf7158809cf4f3c")
	msg, _ := hex.DecodeString("6bc1bee22e409f96e93d7e117393172a" +
		"ae2d8a571e03ac9c9eb76fac45af8e51" +
		"30c81c46a35ce411e5fbc1191a0a52ef" +
		"f69f2445df4f9b17ad2b417be66c3710")
	cases := []struct {
		n    int
		want string
	}{
		{0, "bb1d6929e95937287fa37d129b756746"},
		{16, "070a16b46b4d4144f79bdd9dd04a287c"},
		{40, "dfa66747de9ae63030ca32611497c827"},
		{64, "51f0bebf7e3b9d92fc49741779363cfe"},
	}
	for _, c := range cases {
		got := cmac(key, msg[:c.n])
		if hex.EncodeToString(got[:]) != c.want {
			t.Errorf("cmac len %d: got %x want %s", c.n, got, c.want)
		}
	}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 16)
	m := append(header(cmdTreeConnect, statusSuccess, 7, 99, 0), make([]byte, 16)...)
	signMsg(m, key)
	if binary.LittleEndian.Uint32(m[16:20])&flagsSigned == 0 {
		t.Fatal("SIGNED flag fehlt")
	}
	if !verifyMsg(m, key) {
		t.Fatal("eigene Signatur nicht verifiziert")
	}
	m[70] ^= 1
	if verifyMsg(m, key) {
		t.Fatal("manipulierte Nachricht verifiziert")
	}
}

func TestNegotiate311(t *testing.T) {
	s := &Server{}
	cn := &conn{}
	req := header(cmdNegotiate, statusSuccess, 0, 0, 0)
	body := make([]byte, 36+6)
	binary.LittleEndian.PutUint16(body[0:2], 36)
	binary.LittleEndian.PutUint16(body[2:4], 3)
	binary.LittleEndian.PutUint16(body[36:], 0x0202)
	binary.LittleEndian.PutUint16(body[38:], 0x0210)
	binary.LittleEndian.PutUint16(body[40:], dialect311)
	req = append(req, body...)
	resp := s.dispatch(cn, req)
	b := resp[64:]
	if d := binary.LittleEndian.Uint16(b[4:6]); d != dialect311 {
		t.Fatalf("dialect %04x", d)
	}
	if cn.dialect != dialect311 || cn.preauth == ([64]byte{}) {
		t.Fatal("conn-Zustand nicht gesetzt")
	}
	if n := binary.LittleEndian.Uint16(b[6:8]); n != 2 {
		t.Fatalf("context count %d", n)
	}
	off := int(binary.LittleEndian.Uint32(b[60:64]))
	if off%8 != 0 || off >= len(resp) {
		t.Fatalf("context offset %d", off)
	}
	if typ := binary.LittleEndian.Uint16(resp[off:]); typ != ctxPreauth {
		t.Fatalf("erster Kontext %d", typ)
	}
	// ohne 3.1.1 im Angebot bleibt es bei 2.1
	binary.LittleEndian.PutUint16(req[64+2:], 2)
	cn2 := &conn{}
	resp = s.dispatch(cn2, req)
	if d := binary.LittleEndian.Uint16(resp[64+4:]); d != dialect210 || cn2.dialect != dialect210 {
		t.Fatalf("fallback dialect %04x", d)
	}
}

func TestSecurityModeNoSigning(t *testing.T) {
	for _, x := range []struct {
		off  bool
		mode uint16
	}{{false, 0x0003}, {true, 0x0001}} {
		s := &Server{NoSigning: x.off}
		req := header(cmdNegotiate, statusSuccess, 0, 0, 0)
		body := make([]byte, 36+2)
		binary.LittleEndian.PutUint16(body[0:2], 36)
		binary.LittleEndian.PutUint16(body[2:4], 1)
		binary.LittleEndian.PutUint16(body[36:], dialect311)
		resp := s.dispatch(&conn{s: s}, append(req, body...))
		if m := binary.LittleEndian.Uint16(resp[64+2:]); m != x.mode {
			t.Fatalf("NoSigning=%v: SecurityMode %04x", x.off, m)
		}
	}
}
// GCM-Testvektor (McGrew/Viega, Test Case 1): Schluessel 0, Nonce 0, kein Klartext, keine AAD -> Tag
func TestGMACKnownAnswer(t *testing.T) {
	got := gmac(make([]byte, 16), [12]byte{}, nil)
	if want := "58e2fccefa7e3061367f1d57a4e7455a"; hex.EncodeToString(got[:]) != want {
		t.Fatalf("gmac: got %x want %s", got, want)
	}
}

func TestSignVerifyGMAC(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 16)
	mk := func(cmd uint16, mid uint64) []byte {
		return append(header(cmd, statusSuccess, mid, 99, 0), make([]byte, 40)...)
	}
	m := mk(cmdTreeConnect, 7)
	signMsgAlg(m, key, signAESGMAC, false) // Anfrage des Clients
	if binary.LittleEndian.Uint32(m[16:20])&flagsSigned == 0 {
		t.Fatal("SIGNED flag fehlt")
	}
	if !verifyMsgAlg(m, key, signAESGMAC, false) {
		t.Fatal("eigene Signatur nicht verifiziert")
	}
	if verifyMsgAlg(m, key, signAESGMAC, true) {
		t.Fatal("Rollenbit (Client/Server) fliesst nicht in die Signatur ein")
	}
	if verifyMsgAlg(m, key, signAESCMAC, false) {
		t.Fatal("GMAC-Signatur gilt als CMAC")
	}
	m[70] ^= 1
	if verifyMsgAlg(m, key, signAESGMAC, false) {
		t.Fatal("manipulierte Nachricht verifiziert")
	}
	m[70] ^= 1
	binary.LittleEndian.PutUint64(m[24:32], 8) // andere MessageId: andere Nonce
	if verifyMsgAlg(m, key, signAESGMAC, false) {
		t.Fatal("MessageId fliesst nicht in die Nonce ein")
	}
	// Signatur im Rahmen wird beim Pruefen nicht veraendert
	m2 := mk(cmdRead, 9)
	signMsgAlg(m2, key, signAESGMAC, true)
	before := append([]byte(nil), m2...)
	verifyMsgAlg(m2, key, signAESGMAC, true)
	if !bytes.Equal(before, m2) {
		t.Fatal("verifyMsgAlg veraendert die Nachricht")
	}
	// CANCEL-Request: Bit 1 der Nonce
	c1, c2 := mk(cmdCancel, 5), mk(cmdEcho, 5)
	if gmacNonce(c1, false) == gmacNonce(c2, false) {
		t.Fatal("CANCEL-Bit fehlt in der Nonce")
	}
	if n := gmacNonce(c2, true); n[8] != 1 || n[9] != 0 || n[10] != 0 || n[11] != 0 {
		t.Fatalf("Servernonce %x", n)
	}
	if n := gmacNonce(c1, false); n[8] != 2 {
		t.Fatalf("CANCEL-Nonce %x", n)
	}
}

// negotiateSigning: 3.1.1-NEGOTIATE mit Signing-Kontext (Liste algs, nil = ohne Kontext); liefert die
// ausgehandelte Algorithmus-Kennung in der Antwort und den Zustand der Verbindung.
func negotiateSigning(t *testing.T, algs []uint16) (inResp uint16, cn *conn) {
	t.Helper()
	s := &Server{}
	cn = &conn{s: s}
	req := header(cmdNegotiate, statusSuccess, 0, 0, 0)
	body := make([]byte, 36+2)
	binary.LittleEndian.PutUint16(body[0:2], 36)
	binary.LittleEndian.PutUint16(body[2:4], 1)
	binary.LittleEndian.PutUint16(body[36:], dialect311)
	req = append(req, body...)
	if algs != nil {
		req = append(req, make([]byte, (8-len(req)%8)%8)...)
		binary.LittleEndian.PutUint32(req[64+28:], uint32(len(req))) // NegotiateContextOffset
		binary.LittleEndian.PutUint16(req[64+32:], 1)                // NegotiateContextCount
		d := make([]byte, 2+2*len(algs))
		binary.LittleEndian.PutUint16(d[0:2], uint16(len(algs)))
		for i, a := range algs {
			binary.LittleEndian.PutUint16(d[2+2*i:], a)
		}
		ctx := make([]byte, 8)
		binary.LittleEndian.PutUint16(ctx[0:2], ctxSigning)
		binary.LittleEndian.PutUint16(ctx[2:4], uint16(len(d)))
		req = append(req, append(ctx, d...)...)
	}
	resp := s.dispatch(cn, req)
	off := int(binary.LittleEndian.Uint32(resp[64+60:]))
	for i, n := 0, int(binary.LittleEndian.Uint16(resp[64+6:])); i < n; i++ {
		typ, l := binary.LittleEndian.Uint16(resp[off:]), int(binary.LittleEndian.Uint16(resp[off+2:]))
		if typ == ctxSigning {
			if binary.LittleEndian.Uint16(resp[off+8:]) != 1 {
				t.Fatalf("SigningAlgorithmCount %d", binary.LittleEndian.Uint16(resp[off+8:]))
			}
			inResp = binary.LittleEndian.Uint16(resp[off+10:])
		}
		off += 8 + l
		off += (8 - off%8) % 8
	}
	return
}

func TestNegotiateSigningAlgorithm(t *testing.T) {
	for _, c := range []struct {
		name string
		algs []uint16
		off  bool
		want uint16
	}{
		{"GMAC und CMAC angeboten", []uint16{signAESGMAC, signAESCMAC}, false, signAESGMAC},
		{"CMAC vor GMAC angeboten", []uint16{signAESCMAC, signAESGMAC}, false, signAESGMAC},
		{"nur CMAC", []uint16{signAESCMAC}, false, signAESCMAC},
		{"nur HMAC-SHA256", []uint16{0}, false, signAESCMAC},
		{"kein Signing-Kontext", nil, false, signAESCMAC},
		{"GMAC abgeschaltet", []uint16{signAESGMAC, signAESCMAC}, true, signAESCMAC},
	} {
		if c.off {
			t.Setenv("CS_SMB_GMAC", "0")
		} else {
			t.Setenv("CS_SMB_GMAC", "")
		}
		got, cn := negotiateSigning(t, c.algs)
		if got != c.want || uint16(cn.sigAlg.Load()) != c.want {
			t.Errorf("%s: Antwort %d, Verbindung %d, erwartet %d", c.name, got, cn.sigAlg.Load(), c.want)
		}
	}
}
