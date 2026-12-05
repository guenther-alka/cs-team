package smb

// secinfo_test.go (2026-12-05, SMB Schritt 3): wie conn_test.go, aber fuer QueryInfo/SetInfo mit
// InfoType=SECURITY - ein SetInfo setzt eine eigene ACL ueber den echten Dispatcher, ein QueryInfo
// liest sie zurueck, EncodeSD/DecodeSD werden also einmal vollstaendig durch Create/SessionSetup
// hindurch ausgeuebt, nicht nur isoliert (siehe sd_test.go fuer den reinen Kodier-Test).

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

	"cs-team/osacct"
	"cs-team/store"
)

func reqQueryInfo(messageID uint64, treeID uint32, sessionID uint64, fileID [16]byte, addInfo, outBufLen uint32) []byte {
	b := make([]byte, 40)
	binary.LittleEndian.PutUint16(b[0:2], 41)
	b[2] = infoTypeSecurity
	binary.LittleEndian.PutUint32(b[4:8], outBufLen)
	binary.LittleEndian.PutUint32(b[16:20], addInfo)
	copy(b[24:40], fileID[:])
	return append(header(cmdQueryInfo, 0, messageID, treeID, sessionID), b...)
}

func reqSetInfo(messageID uint64, treeID uint32, sessionID uint64, fileID [16]byte, addInfo uint32, data []byte) []byte {
	b := make([]byte, 32+len(data))
	binary.LittleEndian.PutUint16(b[0:2], 33)
	b[2] = infoTypeSecurity
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	binary.LittleEndian.PutUint16(b[8:10], uint16(64+32))
	binary.LittleEndian.PutUint32(b[12:16], addInfo)
	copy(b[16:32], fileID[:])
	copy(b[32:], data)
	return append(header(cmdSetInfo, 0, messageID, treeID, sessionID), b...)
}

func respSD(resp []byte) []byte {
	n := binary.LittleEndian.Uint32(resp[68:72])
	return resp[72 : 72+int(n)]
}

// TestQueryInfoSetInfoRoundTrip: SessionSetup/TreeConnect/Create wie TestFileRoundTrip, dann SetInfo
// mit einer selbst gebauten ACL, danach QueryInfo - muss dieselbe ACL zurueckgeben (echter Rundlauf
// durch conn.go handleSetInfo/handleQueryInfo, acl.go, sd.go, sid.go, aclstore.go).
func TestQueryInfoSetInfoRoundTrip(t *testing.T) {
	const user = "alice"
	const domain = ""
	const password = "Secret1!"
	ntHashHex := osacct.NTHash(password)
	const uid = 10005

	shareRoot := t.TempDir()
	st := store.NewMem()
	srv := NewServer()
	srv.ShareName = "share"
	srv.ShareRoot = shareRoot
	srv.NTHashOf = func(_ context.Context, name string) (string, bool) {
		if name != user {
			return "", false
		}
		return ntHashHex, true
	}
	srv.Store = st
	srv.UserInfo = func(_ context.Context, name string) (int, []int, bool) {
		if name != user {
			return 0, nil, false
		}
		return uid, []int{20001}, true
	}
	srv.Acl = newJSONAclStore(filepath.Join(t.TempDir(), "acl.json"))

	domainSID, err := DomainSID(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	userSID := UserSID(domainSID, uid)

	c := dialTestServer(t, srv)

	negBody := make([]byte, 38)
	binary.LittleEndian.PutUint16(negBody[0:2], 36)
	binary.LittleEndian.PutUint16(negBody[2:4], 1)
	binary.LittleEndian.PutUint16(negBody[36:38], 0x0210)
	if resp := c.send(append(header(cmdNegotiate, 0, c.nextMsgID(), 0, 0), negBody...)); respStatus(resp) != statusSuccess {
		t.Fatalf("negotiate status = %#x", respStatus(resp))
	}

	resp := c.send(reqSessionSetup(c.nextMsgID(), 0, negTokenInitEmpty()))
	if respStatus(resp) != statusMoreProcessingReq {
		t.Fatalf("sessionsetup leg1 status = %#x", respStatus(resp))
	}
	sessionID := respSessionID(resp)
	secLen := binary.LittleEndian.Uint16(resp[70:72])
	challengeMsg, ok := parseNegTokenResp(resp[72 : 72+int(secLen)])
	if !ok {
		t.Fatal("leg1: could not parse NegTokenResp")
	}
	var serverChallenge [8]byte
	copy(serverChallenge[:], challengeMsg[24:32])

	ntResponse := ntlmv2Response(ntHashHex, serverChallenge, user, domain)
	authMsg := buildAuthenticate(user, domain, ntResponse)
	clientResp := derTLV(0xa1, derTLV(0x30, derTLV(0xa2, derTLV(0x04, authMsg))))
	resp = c.send(reqSessionSetup(c.nextMsgID(), sessionID, clientResp))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("sessionsetup leg2 status = %#x", respStatus(resp))
	}

	resp = c.send(reqTreeConnect(c.nextMsgID(), sessionID, `\\127.0.0.1\share`))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("treeconnect status = %#x", respStatus(resp))
	}
	treeID := respTreeID(resp)

	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, "secured.txt", 5 /* OVERWRITE_IF */, false))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("create status = %#x", respStatus(resp))
	}
	var fileID [16]byte
	copy(fileID[:], resp[128:144])

	// Erstes QueryInfo (noch keine eigene ACL gespeichert): muss die POSIX-Ersatz-ACL liefern und
	// erfolgreich dekodierbar sein.
	resp = c.send(reqQueryInfo(c.nextMsgID(), treeID, sessionID, fileID, secInfoOwner|secInfoGroup|secInfoDacl, 65536))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("queryinfo(default) status = %#x", respStatus(resp))
	}
	defACL, err := DecodeSD(respSD(resp))
	if err != nil {
		t.Fatalf("DecodeSD(default): %v", err)
	}
	if defACL.Owner != userSID {
		t.Fatalf("default ACL owner = %q, want %q (requesting user)", defACL.Owner, userSID)
	}

	// SetInfo: eigene ACL setzen (Protected, nur alice darf lesen/schreiben/ACL aendern).
	want := Acl{
		Owner:     userSID,
		Group:     userSID,
		Protected: true,
		Aces: []Ace{
			{Type: Allow, Subject: userSID, Rights: RightRead | RightWrite | RightDelete | RightChangeACL | RightTakeOwnership},
			{Type: Allow, Subject: everyoneSID, Rights: RightRead},
		},
	}
	sd, err := EncodeSD(want)
	if err != nil {
		t.Fatal(err)
	}
	resp = c.send(reqSetInfo(c.nextMsgID(), treeID, sessionID, fileID, secInfoOwner|secInfoGroup|secInfoDacl, sd))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("setinfo status = %#x", respStatus(resp))
	}

	// QueryInfo zurueck: muss jetzt exakt die gesetzte ACL liefern (aus dem jsonAclStore, nicht mehr
	// die POSIX-Ersatz-ACL).
	resp = c.send(reqQueryInfo(c.nextMsgID(), treeID, sessionID, fileID, secInfoOwner|secInfoGroup|secInfoDacl, 65536))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("queryinfo(after set) status = %#x", respStatus(resp))
	}
	got, err := DecodeSD(respSD(resp))
	if err != nil {
		t.Fatalf("DecodeSD(after set): %v", err)
	}
	if got.Owner != want.Owner || got.Group != want.Group || got.Protected != want.Protected {
		t.Fatalf("round-tripped ACL = %+v, want owner/group/protected of %+v", got, want)
	}
	if len(got.Aces) != len(want.Aces) {
		t.Fatalf("round-tripped Aces = %+v, want %+v", got.Aces, want.Aces)
	}
	for i, w := range want.Aces {
		g := got.Aces[i]
		if g.Type != w.Type || g.Subject != w.Subject || g.Rights != w.Rights {
			t.Fatalf("Ace[%d] = %+v, want %+v", i, g, w)
		}
	}

	resp = c.send(reqClose(c.nextMsgID(), treeID, sessionID, fileID))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("close status = %#x", respStatus(resp))
	}
}
