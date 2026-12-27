package smb

import (
	"crypto/cipher"
	"encoding/binary"
	"testing"
)

// The server demands neither signing nor encryption (default since 0.89.0); a client that wants them must get them.
func TestEncryptionOnDemand(t *testing.T) {
	c := newConn(&Server{NoSigning: true, RDMAPlain: true})
	s := &session{user: "paula"}
	key := make([]byte, 16)
	s.enc, s.dec = cipherKeys311(key, [64]byte{1})
	c.sessions[0x42] = s
	c.trees[1], c.trees[2] = &tree{}, &tree{}
	resp := func(flags uint32) []byte {
		r := header(cmdRead, statusSuccess, 5, 1, 0x42)
		binary.LittleEndian.PutUint32(r[16:20], flags)
		return append(r, make([]byte, 32)...)
	}
	if c.encrypted(0x42) || c.needEnc(0x42, 1) || !c.rdmaFaster() {
		t.Fatal("encryption demanded before the client uses it")
	}
	if out := c.seal(resp(1), false); out[0] != 0xFE {
		t.Fatal("answer to a plain request encrypted")
	}
	if out := c.seal(resp(1|flagsAsync), false); out[0] != 0xFE {
		t.Fatal("late answer encrypted although the client does not use encryption")
	}
	out := c.seal(resp(1), true)
	if out[0] != 0xFD {
		t.Fatal("answer to an encrypted request is not encrypted")
	}
	if _, _, err := transformOpen(out, func(uint64) cipher.AEAD { return s.enc }); err != nil {
		t.Fatal(err)
	}
	c.noteEnc(0x42, 1)
	if !c.needEnc(0x42, 1) || c.needEnc(0x42, 2) || c.needEnc(0x42, 0) || c.needEnc(0x43, 1) {
		t.Fatal("only the tree used encrypted demands encryption")
	}
	if out := c.seal(resp(1|flagsAsync), false); out[0] != 0xFD {
		t.Fatal("late answer (ChangeNotify) of an encrypted session in the clear")
	}
	if c.rdmaFaster() {
		t.Fatal("SMB Direct offered to a client that encrypts")
	}
	// the server demands it: everything, as before
	s.mustEnc = true
	if !c.encrypted(0x42) || !c.needEnc(0x42, 2) || c.seal(resp(1), false)[0] != 0xFD {
		t.Fatal("Server.Encrypt")
	}
}

// An unencrypted request for a tree that the client uses encrypted ends the connection.
func TestPlainRequestOnEncryptedTree(t *testing.T) {
	srv := &Server{NoSigning: true}
	c := newConn(srv)
	s := &session{user: "paula", authenticated: true}
	s.enc, s.dec = cipherKeys311(make([]byte, 16), [64]byte{1})
	c.sessions[0x42] = s
	c.trees[1] = &tree{}
	req := append(header(cmdFlush, statusSuccess, 5, 1, 0x42), make([]byte, 24)...)
	binary.LittleEndian.PutUint16(req[64:], 24)
	if _, why := srv.processFrame(c, append([]byte(nil), req...), "t", false); why != "" {
		t.Fatal("plain request before: ", why)
	}
	if _, why := srv.processFrame(c, append([]byte(nil), req...), "t", true); why != "" {
		t.Fatal("encrypted request: ", why)
	}
	if _, why := srv.processFrame(c, append([]byte(nil), req...), "t", false); why == "" {
		t.Fatal("plain request accepted on an encrypted tree")
	}
}

// A client that demands signing and signs its requests: an unsigned one does not come from it. macOS 12 demands it but
// signs only the TREE_CONNECT, its unsigned requests stay allowed.
func TestSigningOnDemand(t *testing.T) {
	c := newConn(&Server{NoSigning: true, RDMAPlain: true})
	c.noteSigned(cmdRead) // signs without demanding it
	if !c.unsignedOK() || !c.rdmaFaster() {
		t.Fatal("no demand")
	}
	c.noteSigning(3)
	c.noteSigned(cmdTreeConnect)
	if !c.unsignedOK() || c.rdmaFaster() {
		t.Fatal("demand only")
	}
	c.noteSigned(cmdCreate)
	if c.unsignedOK() {
		t.Fatal("unsigned requests accepted from a client that signs")
	}
}

// Signing required: an unsigned request is refused, the connection stays (MS-SMB2 3.3.5.2.4); a wrong signature ends it.
func TestUnsignedRequestRefused(t *testing.T) {
	srv := &Server{}
	c := newConn(srv)
	c.sessions[0x42] = &session{user: "paula", authenticated: true, signingKey: make([]byte, 16)}
	c.trees[1] = &tree{}
	req := append(header(cmdTreeDisconnect, statusSuccess, 5, 1, 0x42), 4, 0, 0, 0)
	resp, why := srv.processFrame(c, append([]byte(nil), req...), "t", false)
	if why != "" || len(resp) < 64 || binary.LittleEndian.Uint32(resp[8:12]) != statusAccessDenied || c.trees[1] == nil {
		t.Fatalf("unsigned request: %q % x", why, resp)
	}
	binary.LittleEndian.PutUint32(req[16:20], flagsSigned)
	if _, why := srv.processFrame(c, append([]byte(nil), req...), "t", false); why == "" {
		t.Fatal("wrong signature accepted")
	}
}
