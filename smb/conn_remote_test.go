package smb

// conn_remote_test.go: real-network verification against an actually deployed cs-team instance
// (not the in-process TestFileRoundTrip). Skipped unless CS_SMB_REMOTE_ADDR is set, since it needs
// a live server and a real account with an already-populated NTHash (triggered via a normal login
// against that running instance, see auth.OnPlain/smb.CredMgr). Reuses every wire-format helper from
// conn_test.go (same package) - only the dial target and credentials differ.
//
// Run like:
//   CS_SMB_REMOTE_ADDR=192.168.2.203:1445 CS_SMB_REMOTE_USER=smbtest CS_SMB_REMOTE_PASS=TestPass123x \
//     go test ./smb -run TestFileRoundTripRemote -v

import (
	"encoding/binary"
	"net"
	"os"
	"testing"
	"time"

	"cs-team/osacct"
)

func dialRemoteServer(t *testing.T, addr string) *testClient {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(15 * time.Second))
	return &testClient{t: t, conn: c}
}

func TestFileRoundTripRemote(t *testing.T) {
	addr := os.Getenv("CS_SMB_REMOTE_ADDR")
	if addr == "" {
		t.Skip("CS_SMB_REMOTE_ADDR not set")
	}
	user := os.Getenv("CS_SMB_REMOTE_USER")
	password := os.Getenv("CS_SMB_REMOTE_PASS")
	share := os.Getenv("CS_SMB_REMOTE_SHARE")
	if share == "" {
		share = "share"
	}
	const domain = ""
	ntHashHex := osacct.NTHash(password)

	c := dialRemoteServer(t, addr)

	negBody := make([]byte, 38)
	binary.LittleEndian.PutUint16(negBody[0:2], 36)
	binary.LittleEndian.PutUint16(negBody[2:4], 1)
	binary.LittleEndian.PutUint16(negBody[36:38], 0x0210)
	negReq := append(header(cmdNegotiate, 0, c.nextMsgID(), 0, 0), negBody...)
	if resp := c.send(negReq); respStatus(resp) != statusSuccess {
		t.Fatalf("negotiate status = %#x", respStatus(resp))
	}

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

	ntResponse := ntlmv2Response(ntHashHex, serverChallenge, user, domain)
	authMsg := buildAuthenticate(user, domain, ntResponse)
	clientResp := derTLV(0xa1, derTLV(0x30, derTLV(0xa2, derTLV(0x04, authMsg))))
	resp = c.send(reqSessionSetup(c.nextMsgID(), sessionID, clientResp))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("sessionsetup leg2 status = %#x, want success (NTHash for %q not set yet on server?)", respStatus(resp), user)
	}

	resp = c.send(reqTreeConnect(c.nextMsgID(), sessionID, `\\`+addr+`\`+share))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("treeconnect status = %#x", respStatus(resp))
	}
	treeID := respTreeID(resp)

	fname := "cs-team-smb-remote-check.txt"
	payload := []byte("remote round-trip from TestFileRoundTripRemote\n")

	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, fname, 5 /* OVERWRITE_IF */, false))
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

	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, fname, 1 /* OPEN */, false))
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
	readLen := binary.LittleEndian.Uint32(resp[68:72])
	off := resp[66]
	got := resp[int(off) : int(off)+int(readLen)]
	if string(got) != string(payload) {
		t.Fatalf("read data = %q, want %q", got, payload)
	}

	resp = c.send(reqClose(c.nextMsgID(), treeID, sessionID, fileID2))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("close(file2) status = %#x", respStatus(resp))
	}

	t.Logf("remote round trip ok against %s share %q as %q", addr, share, user)
}
