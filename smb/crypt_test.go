package smb

import (
	"bytes"
	"crypto/cipher"
	"encoding/binary"
	"testing"
)

func TestCryptRoundTrip(t *testing.T) {
	var pre [64]byte
	pre[0] = 7
	key := bytes.Repeat([]byte{0x11}, 16)
	srvEnc, srvDec := cipherKeys311(key, pre)
	// Client-Sicht: verschluesselt mit C2S (= srvDec), entschluesselt mit S2C (= srvEnc)
	msg := make([]byte, 100)
	msg[0], msg[1], msg[2], msg[3] = 0xFE, 'S', 'M', 'B'
	binary.LittleEndian.PutUint64(msg[40:48], 0x42)
	fr := transformSeal(srvDec, 1, 0x42, msg)
	if len(fr) != transformLen+len(msg) || fr[0] != 0xFD {
		t.Fatalf("frame len %d", len(fr))
	}
	sid, plain, err := transformOpen(fr, func(uint64) cipher.AEAD { return srvDec })
	if err != nil || sid != 0x42 || !bytes.Equal(plain, msg) {
		t.Fatalf("open: %v sid=%x", err, sid)
	}
	fr[transformLen+5] ^= 1 // manipuliert
	if _, _, err := transformOpen(fr, func(uint64) cipher.AEAD { return srvDec }); err == nil {
		t.Fatal("tampered frame accepted")
	}
	// falsche Richtung darf nicht passen
	fr2 := transformSeal(srvEnc, 2, 0x42, msg)
	if _, _, err := transformOpen(fr2, func(uint64) cipher.AEAD { return srvDec }); err == nil {
		t.Fatal("wrong key accepted")
	}

	// conn.seal: Signatur geloescht, Negotiate/SessionSetup im Klartext
	c := newConn(NewServer())
	s := &session{}
	s.enc, s.dec, s.mustEnc = srvEnc, srvDec, true
	c.sessions[0x42] = s
	r := append([]byte(nil), msg...)
	binary.LittleEndian.PutUint16(r[12:14], cmdRead)
	binary.LittleEndian.PutUint32(r[16:20], flagsSigned|1)
	r[50] = 0xAA
	out := c.seal(r, false)
	_, p, err := transformOpen(out, func(uint64) cipher.AEAD { return srvEnc })
	if err != nil || binary.LittleEndian.Uint32(p[16:20])&flagsSigned != 0 || p[50] != 0 {
		t.Fatalf("seal: %v", err)
	}
	ss := append([]byte(nil), msg...)
	binary.LittleEndian.PutUint16(ss[12:14], cmdSessionSetup)
	if out := c.seal(ss, false); out[0] != 0xFE {
		t.Fatal("session setup response encrypted")
	}
	if out := c.seal(ss, true); out[0] != 0xFD {
		t.Fatal("forced session setup response not encrypted")
	}
}

func TestClientCiphers(t *testing.T) {
	msg := make([]byte, 64+40)
	binary.LittleEndian.PutUint32(msg[64+28:], 64+40)
	binary.LittleEndian.PutUint16(msg[64+32:], 2)
	// Kontext 1: Preauth (6 Byte Daten, auf 8 aufgefuellt), Kontext 2: Encryption {4: GCM256, CCM128, GCM128, CCM256}
	c1 := []byte{1, 0, 6, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0}
	c2 := []byte{2, 0, 10, 0, 0, 0, 0, 0, 4, 0, 4, 0, 1, 0, 2, 0, 3, 0}
	msg = append(append(msg, c1...), c2...)
	cs := clientCiphers(msg)
	if len(cs) != 4 || cs[2] != cipherAES128GCM {
		t.Fatalf("ciphers %v", cs)
	}
}
