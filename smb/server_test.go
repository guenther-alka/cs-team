package smb

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

// TestNegotiate: minimaler Draht-Test - verbindet sich wie ein echter SMB2-Client, schickt eine
// Negotiate-Anfrage mit Direct-TCP-Rahmung und prueft Kopf und Rumpf der Antwort (MS-SMB2 2.2.4).
// Beweist die Framing- und Negotiate-Ausbaustufe; SessionSetup/TreeConnect/... folgen spaeter (siehe
// server.go-Paketkommentar) und werden hier bewusst noch nicht getestet.
func TestNegotiate(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srv := NewServer()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		srv.handleConn(c)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))

	// Anfrage: 64-Byte-Kopf (Command=Negotiate, MessageId=1) + minimaler Negotiate-Rumpf (36 Byte fest
	// + 1 Dialect = 2 Byte). Der Rumpfinhalt ist dem Server in dieser Ausbaustufe egal (er antwortet
	// unabhaengig vom Inhalt), die Rahmung und der Kopf muessen aber stimmen.
	req := header(cmdNegotiate, 0, 1, 0, 0)
	body := make([]byte, 38)
	binary.LittleEndian.PutUint16(body[0:2], 36) // StructureSize
	binary.LittleEndian.PutUint16(body[2:4], 1)  // DialectCount
	binary.LittleEndian.PutUint16(body[36:38], 0x0210)
	req = append(req, body...)

	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(req)))
	if _, err := conn.Write(lenBuf[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(req); err != nil {
		t.Fatal(err)
	}

	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		t.Fatal("read length:", err)
	}
	n := binary.BigEndian.Uint32(lenBuf[:]) & 0x00FFFFFF
	resp := make([]byte, n)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatal("read body:", err)
	}
	if len(resp) < 64+64 {
		t.Fatalf("response length = %d, want >= 128 (64 header + 64 negotiate body + SPNEGO hint)", len(resp))
	}
	// Sicherheitspuffer = SPNEGO-Hinweis "nur NTLMSSP" direkt hinter dem festen Rumpf
	if off, l := binary.LittleEndian.Uint16(resp[64+56:64+58]), binary.LittleEndian.Uint16(resp[64+58:64+60]); off != 128 || int(off)+int(l) != len(resp) || resp[128] != 0x60 {
		t.Fatalf("security buffer off=%d len=%d total=%d", off, l, len(resp))
	}
	if mech, ok := parseNegTokenInit(resp[128:]); !ok || mech != nil {
		t.Fatalf("hint not parseable as NegTokenInit without mechToken")
	}
	if string(resp[0:4]) != "\xFESMB" {
		t.Fatalf("protocol id = %x", resp[0:4])
	}
	if cmd := binary.LittleEndian.Uint16(resp[12:14]); cmd != cmdNegotiate {
		t.Fatalf("command = %#x, want Negotiate", cmd)
	}
	if status := binary.LittleEndian.Uint32(resp[8:12]); status != statusSuccess {
		t.Fatalf("status = %#x, want success", status)
	}
	if flags := binary.LittleEndian.Uint32(resp[16:20]); flags&flagsServerToRedir == 0 {
		t.Fatalf("flags = %#x, missing SERVER_TO_REDIR", flags)
	}
	nbody := resp[64:]
	if ss := binary.LittleEndian.Uint16(nbody[0:2]); ss != 65 {
		t.Fatalf("negotiate StructureSize = %d, want 65", ss)
	}
	if dr := binary.LittleEndian.Uint16(nbody[4:6]); dr != 0x0210 {
		t.Fatalf("dialect revision = %#x, want 0x0210", dr)
	}
}

// TestUnsupportedCommand: ein wirklich noch nicht umgesetztes Kommando (hier Ioctl, 0x000b - siehe
// proto.go-Kommentar) muss sauber mit statusNotSupported beantwortet werden, nicht mit einer
// haengenden Verbindung oder falschen Daten. TreeConnect/Create/... sind seit dieser Ausbaustufe
// implementiert (siehe conn.go) und damit kein Beispiel fuer "unsupported" mehr.
func TestUnsupportedCommand(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srv := NewServer()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		srv.handleConn(c)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))

	req := header(0x000b, 0, 7, 11, 22) // Ioctl, beliebige MessageId/TreeId/SessionId zum Spiegeln pruefen
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(req)))
	conn.Write(lenBuf[:])
	conn.Write(req)

	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		t.Fatal(err)
	}
	n := binary.BigEndian.Uint32(lenBuf[:]) & 0x00FFFFFF
	resp := make([]byte, n)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatal(err)
	}
	if status := binary.LittleEndian.Uint32(resp[8:12]); status != statusNotSupported {
		t.Fatalf("status = %#x, want statusNotSupported", status)
	}
	if treeID := binary.LittleEndian.Uint32(resp[36:40]); treeID != 11 {
		t.Fatalf("tree id not mirrored: %d", treeID)
	}
	if sessID := binary.LittleEndian.Uint64(resp[40:48]); sessID != 22 {
		t.Fatalf("session id not mirrored: %d", sessID)
	}
}
