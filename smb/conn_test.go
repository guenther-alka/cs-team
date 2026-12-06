package smb

// conn_test.go: Rundlauf-Test fuer Baustufe 2 (siehe csweb-gui/data/howto.ai/cs-team-smb.info,
// "Sensible build order" Punkt 2) - ein von Hand gebauter SMB2-Client (kein echter Explorer/Windows-
// Client noetig) durchlaeuft Negotiate -> SessionSetup (NTLMv2 ueber SPNEGO, 2 Runden) -> TreeConnect
// -> Create(Verzeichnis) -> QueryDirectory -> Create(Datei, neu) -> Write -> Close -> Create(Datei,
// vorhanden) -> Read -> Close gegen ein echtes temporaeres Verzeichnis. Baut die Anfragen bewusst von
// Hand aus den MS-SMB2/MS-NLMP-Feldlayouts (dieselben, die proto_ops.go/ntlm.go/spnego.go auf der
// Serverseite dekodieren) statt eine fremde SMB-Client-Bibliothek einzubinden (KISS).

import (
	"context"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // Teil der NTLMv2-Pruefformel (MS-NLMP), kein eigener Sicherheitsentwurf
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cs-team/osacct"
)

// --- Testclient: kleine Helfer, die Anfragen von Hand nach MS-SMB2/MS-NLMP bauen/lesen ---

type testClient struct {
	t     *testing.T
	conn  net.Conn
	msgID uint64
}

func dialTestServer(t *testing.T, srv *Server) *testClient {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		srv.handleConn(c)
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(10 * time.Second))
	return &testClient{t: t, conn: c}
}

func (c *testClient) send(body []byte) []byte {
	c.t.Helper()
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(body)))
	if _, err := c.conn.Write(lenBuf[:]); err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.conn.Write(body); err != nil {
		c.t.Fatal(err)
	}
	if _, err := io.ReadFull(c.conn, lenBuf[:]); err != nil {
		c.t.Fatal("read length:", err)
	}
	n := binary.BigEndian.Uint32(lenBuf[:]) & 0x00FFFFFF
	resp := make([]byte, n)
	if _, err := io.ReadFull(c.conn, resp); err != nil {
		c.t.Fatal("read body:", err)
	}
	return resp
}

func (c *testClient) nextMsgID() uint64 {
	c.msgID++
	return c.msgID
}

func respStatus(resp []byte) uint32    { return binary.LittleEndian.Uint32(resp[8:12]) }
func respTreeID(resp []byte) uint32    { return binary.LittleEndian.Uint32(resp[36:40]) }
func respSessionID(resp []byte) uint64 { return binary.LittleEndian.Uint64(resp[40:48]) }

// --- SessionSetup (NTLMv2/SPNEGO), Client-Seite ---

// negTokenInitEmpty: das erste SessionSetup-Leg braucht keinen eingebetteten NTLM-NEGOTIATE-Block
// (parseNegTokenInit toleriert ein leeres mechToken, siehe spnego.go) - das spart hier den Aufbau
// einer eigenen NTLMSSP-NEGOTIATE-Nachricht.
func negTokenInitEmpty() []byte {
	oidTLV := derTLV(0x06, oidSPNEGO)
	emptySeq := derTLV(0x30, nil)
	negTokenInit := derTLV(0xa0, emptySeq)
	content := append(append([]byte{}, oidTLV...), negTokenInit...)
	return derTLV(0x60, content)
}

// buildAuthenticate: minimale NTLMSSP-AUTHENTICATE-Nachricht (MS-NLMP 2.2.1.3) - nur die drei Felder,
// die parseAuthenticate (ntlm.go) tatsaechlich liest (NtChallengeResponse/DomainName/UserName);
// Workstation/SessionKey/Version/MIC werden vom Server nicht ausgewertet und bleiben weg.
func buildAuthenticate(user, domain string, ntResponse []byte) []byte {
	domB := utf16le(domain)
	userB := utf16le(user)
	fixed := make([]byte, 44)
	copy(fixed[0:8], ntlmSig)
	binary.LittleEndian.PutUint32(fixed[8:12], 3) // MessageType = AUTHENTICATE

	off := uint32(44)
	binary.LittleEndian.PutUint16(fixed[20:22], uint16(len(ntResponse)))
	binary.LittleEndian.PutUint16(fixed[22:24], uint16(len(ntResponse)))
	binary.LittleEndian.PutUint32(fixed[24:28], off)
	off += uint32(len(ntResponse))

	binary.LittleEndian.PutUint16(fixed[28:30], uint16(len(domB)))
	binary.LittleEndian.PutUint16(fixed[30:32], uint16(len(domB)))
	binary.LittleEndian.PutUint32(fixed[32:36], off)
	off += uint32(len(domB))

	binary.LittleEndian.PutUint16(fixed[36:38], uint16(len(userB)))
	binary.LittleEndian.PutUint16(fixed[38:40], uint16(len(userB)))
	binary.LittleEndian.PutUint32(fixed[40:44], off)

	out := append(fixed, ntResponse...)
	out = append(out, domB...)
	out = append(out, userB...)
	return out
}

// ntlmv2Response: Client-Seite von verifyNTLMv2 (ntlm.go) - baut NTProofStr + einen (fuer diesen Test
// beliebigen) "temp"-Anhang. Der Server rechnet temp nie nach (er benutzt ihn nur als HMAC-Eingabe,
// siehe ntlm.go-Kommentar zu verifyNTLMv2), daher genuegt hier ein fester Platzhalter statt der
// vollen AV_PAIR-Struktur.
func ntlmv2Response(ntHashHex string, serverChallenge [8]byte, user, domain string) []byte {
	ntHash, err := hex.DecodeString(ntHashHex)
	if err != nil || len(ntHash) != 16 {
		panic("bad test NT hash")
	}
	temp := []byte("conn_test-temp-blob")
	h2 := ntlmv2Hash(ntHash, user, domain)
	mac := hmac.New(md5.New, h2)
	mac.Write(serverChallenge[:])
	mac.Write(temp)
	proofStr := mac.Sum(nil)
	return append(append([]byte{}, proofStr...), temp...)
}

// --- Request-Builder: Spiegelbild der parse*-Funktionen in proto_ops.go ---

func reqSessionSetup(messageID uint64, sessionID uint64, secBuf []byte) []byte {
	b := make([]byte, 24+len(secBuf))
	binary.LittleEndian.PutUint16(b[0:2], 25) // StructureSize (kosmetisch, nicht geprueft)
	binary.LittleEndian.PutUint16(b[12:14], uint16(64+24))
	binary.LittleEndian.PutUint16(b[14:16], uint16(len(secBuf)))
	copy(b[24:], secBuf)
	return append(header(cmdSessionSetup, 0, messageID, 0, sessionID), b...)
}

func reqTreeConnect(messageID uint64, sessionID uint64, path string) []byte {
	p := utf16le(path)
	b := make([]byte, 8+len(p))
	binary.LittleEndian.PutUint16(b[0:2], 9)
	binary.LittleEndian.PutUint16(b[4:6], uint16(64+8))
	binary.LittleEndian.PutUint16(b[6:8], uint16(len(p)))
	copy(b[8:], p)
	return append(header(cmdTreeConnect, 0, messageID, 0, sessionID), b...)
}

func reqCreate(messageID uint64, treeID uint32, sessionID uint64, name string, disposition uint32, wantDir bool) []byte {
	nb := utf16le(name)
	b := make([]byte, 56+len(nb))
	binary.LittleEndian.PutUint16(b[0:2], 57)
	binary.LittleEndian.PutUint32(b[36:40], disposition)
	if wantDir {
		binary.LittleEndian.PutUint32(b[40:44], 0x00000001) // FILE_DIRECTORY_FILE
	}
	if len(nb) > 0 {
		binary.LittleEndian.PutUint16(b[44:46], uint16(64+56))
		binary.LittleEndian.PutUint16(b[46:48], uint16(len(nb)))
		copy(b[56:], nb)
	}
	return append(header(cmdCreate, 0, messageID, treeID, sessionID), b...)
}

func reqClose(messageID uint64, treeID uint32, sessionID uint64, fileID [16]byte) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint16(b[0:2], 24)
	copy(b[8:24], fileID[:])
	return append(header(cmdClose, 0, messageID, treeID, sessionID), b...)
}

func reqRead(messageID uint64, treeID uint32, sessionID uint64, fileID [16]byte, length uint32, offset uint64) []byte {
	b := make([]byte, 48)
	binary.LittleEndian.PutUint16(b[0:2], 49)
	binary.LittleEndian.PutUint32(b[4:8], length)
	binary.LittleEndian.PutUint64(b[8:16], offset)
	copy(b[16:32], fileID[:])
	return append(header(cmdRead, 0, messageID, treeID, sessionID), b...)
}

func reqWrite(messageID uint64, treeID uint32, sessionID uint64, fileID [16]byte, offset uint64, data []byte) []byte {
	b := make([]byte, 48+len(data))
	binary.LittleEndian.PutUint16(b[0:2], 49)
	binary.LittleEndian.PutUint16(b[2:4], uint16(64+48))
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	binary.LittleEndian.PutUint64(b[8:16], offset)
	copy(b[16:32], fileID[:])
	copy(b[48:], data)
	return append(header(cmdWrite, 0, messageID, treeID, sessionID), b...)
}

func reqQueryDir(messageID uint64, treeID uint32, sessionID uint64, fileID [16]byte) []byte {
	b := make([]byte, 32)
	binary.LittleEndian.PutUint16(b[0:2], 33)
	b[2] = 0x0c // FileInformationClass = FileNamesInformation (fileNamesInfo, siehe proto_ops.go)
	copy(b[8:24], fileID[:])
	binary.LittleEndian.PutUint32(b[28:32], 65536) // OutputBufferLength
	return append(header(cmdQueryDirectory, 0, messageID, treeID, sessionID), b...)
}

// decodeFileNames: liest die FileNamesInformation-Eintraege (siehe fileNamesInfo, proto_ops.go).
func decodeFileNames(data []byte) []string {
	var names []string
	for len(data) >= 12 {
		next := binary.LittleEndian.Uint32(data[0:4])
		nameLen := binary.LittleEndian.Uint32(data[8:12])
		names = append(names, utf16leDecode(data[12:12+nameLen]))
		if next == 0 {
			break
		}
		data = data[next:]
	}
	return names
}

func contains(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// TestFileRoundTrip: siehe Paketkommentar oben - der volle Weg durch Baustufe 2.
func TestFileRoundTrip(t *testing.T) {
	const user = "alice"
	const domain = ""
	const password = "Secret1!"
	ntHashHex := osacct.NTHash(password)

	shareRoot := t.TempDir()
	srv := NewServer()
	srv.ShareName = "share"
	srv.ShareRoot = shareRoot
	srv.NTHashOf = func(_ context.Context, name string) (string, bool) {
		if name != user {
			return "", false
		}
		return ntHashHex, true
	}

	c := dialTestServer(t, srv)

	// Negotiate (wie TestNegotiate) - Inhalt ist dem Server in dieser Ausbaustufe egal.
	negBody := make([]byte, 38)
	binary.LittleEndian.PutUint16(negBody[0:2], 36)
	binary.LittleEndian.PutUint16(negBody[2:4], 1)
	binary.LittleEndian.PutUint16(negBody[36:38], 0x0210)
	negReq := append(header(cmdNegotiate, 0, c.nextMsgID(), 0, 0), negBody...)
	if resp := c.send(negReq); respStatus(resp) != statusSuccess {
		t.Fatalf("negotiate status = %#x", respStatus(resp))
	}

	// SessionSetup Leg 1: leeres NegTokenInit -> CHALLENGE erwartet.
	resp := c.send(reqSessionSetup(c.nextMsgID(), 0, negTokenInitEmpty()))
	if respStatus(resp) != statusMoreProcessingReq {
		t.Fatalf("sessionsetup leg1 status = %#x, want statusMoreProcessingReq", respStatus(resp))
	}
	sessionID := respSessionID(resp)
	secLen := binary.LittleEndian.Uint16(resp[70:72])
	secBuf := resp[72 : 72+int(secLen)]
	challengeMsg, ok := parseNegTokenResp(secBuf)
	if !ok {
		t.Fatal("leg1: could not parse NegTokenResp")
	}
	if len(challengeMsg) < 32 {
		t.Fatalf("challenge message too short: %d", len(challengeMsg))
	}
	var serverChallenge [8]byte
	copy(serverChallenge[:], challengeMsg[24:32])

	// SessionSetup Leg 2: AUTHENTICATE mit gueltiger NTLMv2-Antwort.
	ntResponse := ntlmv2Response(ntHashHex, serverChallenge, user, domain)
	authMsg := buildAuthenticate(user, domain, ntResponse)
	clientResp := derTLV(0xa1, derTLV(0x30, derTLV(0xa2, derTLV(0x04, authMsg))))
	resp = c.send(reqSessionSetup(c.nextMsgID(), sessionID, clientResp))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("sessionsetup leg2 status = %#x, want success", respStatus(resp))
	}
	if respSessionID(resp) != sessionID {
		t.Fatalf("session id changed: %d -> %d", sessionID, respSessionID(resp))
	}

	// TreeConnect auf die einzige Freigabe.
	resp = c.send(reqTreeConnect(c.nextMsgID(), sessionID, `\\127.0.0.1\share`))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("treeconnect status = %#x", respStatus(resp))
	}
	treeID := respTreeID(resp)

	// Create: Freigabe-Wurzel als Verzeichnis oeffnen (existiert bereits - ShareRoot).
	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, "", 1 /* OPEN */, true))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("create(dir) status = %#x", respStatus(resp))
	}
	var dirID [16]byte
	copy(dirID[:], resp[128:144])

	// QueryDirectory: "." und ".." muessen da sein (frisches, leeres Verzeichnis).
	resp = c.send(reqQueryDir(c.nextMsgID(), treeID, sessionID, dirID))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("querydirectory status = %#x", respStatus(resp))
	}
	dataLen := binary.LittleEndian.Uint32(resp[68:72])
	names := decodeFileNames(resp[72 : 72+int(dataLen)])
	if !contains(names, ".") || !contains(names, "..") {
		t.Fatalf("querydirectory names = %v, want . and ..", names)
	}

	resp = c.send(reqClose(c.nextMsgID(), treeID, sessionID, dirID))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("close(dir) status = %#x", respStatus(resp))
	}

	// Create: neue Datei anlegen (OVERWRITE_IF=5), schreiben, schliessen.
	payload := []byte("hello from TestFileRoundTrip\n")
	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, "test.txt", 5, false))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("create(file, new) status = %#x", respStatus(resp))
	}
	var fileID [16]byte
	copy(fileID[:], resp[128:144])

	resp = c.send(reqWrite(c.nextMsgID(), treeID, sessionID, fileID, 0, payload))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("write status = %#x", respStatus(resp))
	}
	if n := binary.LittleEndian.Uint32(resp[68:72]); n != uint32(len(payload)) {
		t.Fatalf("write count = %d, want %d", n, len(payload))
	}

	resp = c.send(reqClose(c.nextMsgID(), treeID, sessionID, fileID))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("close(file) status = %#x", respStatus(resp))
	}

	// Create: dieselbe Datei erneut oeffnen (OPEN=1), Groesse pruefen, lesen, vergleichen.
	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, "test.txt", 1, false))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("create(file, open) status = %#x", respStatus(resp))
	}
	var fileID2 [16]byte
	copy(fileID2[:], resp[128:144])
	if eof := binary.LittleEndian.Uint64(resp[112:120]); eof != uint64(len(payload)) {
		t.Fatalf("EndOfFile = %d, want %d", eof, len(payload))
	}

	resp = c.send(reqRead(c.nextMsgID(), treeID, sessionID, fileID2, uint32(len(payload)), 0))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("read status = %#x", respStatus(resp))
	}
	if off := resp[66]; off != 80 {
		t.Fatalf("read DataOffset = %d, want 80", off)
	}
	readLen := binary.LittleEndian.Uint32(resp[68:72])
	got := resp[80 : 80+int(readLen)]
	if string(got) != string(payload) {
		t.Fatalf("read data = %q, want %q", got, payload)
	}

	resp = c.send(reqClose(c.nextMsgID(), treeID, sessionID, fileID2))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("close(file2) status = %#x", respStatus(resp))
	}

	// Gegenprobe ausserhalb des Protokolls: die Datei liegt wirklich im echten Dateisystem.
	on, err := os.ReadFile(filepath.Join(shareRoot, "test.txt"))
	if err != nil || string(on) != string(payload) {
		t.Fatalf("filesystem content = %q, %v; want %q", on, err, payload)
	}
}

// TestEmptyNTHash: macOS meldet "guest" mit leerem Passwort an (SessionSetup: Rueckfall nur fuer das Konto guest).
func TestEmptyNTHash(t *testing.T) {
	if emptyNTHash != osacct.NTHash("") {
		t.Fatalf("emptyNTHash = %s, want %s", emptyNTHash, osacct.NTHash(""))
	}
}
