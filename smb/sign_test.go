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
