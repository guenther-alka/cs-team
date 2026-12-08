package smb

// lsarpc_test.go (2026-12-05, Konzept Abschnitt 4b, SMB Schritt 4): Rundlauf-Test fuer den
// LSARPC-Minimalstub - wie conn_test.go/secinfo_test.go ein von Hand gebauter SMB2-Client, der
// TreeConnect(IPC$) -> Create(lsarpc) -> Bind -> LsarOpenPolicy2 -> LsarLookupNames ->
// LsarLookupSids -> LsarClose durchlaeuft. Da dieser Test im selben Package wie ndr.go/dcerpc.go/
// lsarpc.go liegt (White-Box, wie die uebrigen *_test.go-Dateien), werden die NDR-Stub-Nutzdaten
// direkt mit ndrEnc/ndrDec gebaut/gelesen - eine zweite, unabhaengige NDR-Implementierung nur fuer
// den Test waere Codeverdopplung ohne echten zusaetzlichen Pruefwert (die Wire-Rahmen selbst -
// DCE/RPC-Kopf, Bind/Bind_ack, Request/Response - werden dagegen bewusst von Hand gebaut/geprueft,
// damit dcerpc.go als Ganzes durchlaufen wird).
import (
	"context"
	"encoding/binary"
	"testing"

	"cs-team/osacct"
	"cs-team/store"
)

// lsarpcTestIfUUID: beliebige Interface-UUID (hier die echte MS-LSAT-UUID
// 12345778-1234-abcd-ef00-0123456789ab) - buildBindAck prueft sie ohnehin nicht (siehe dcerpc.go),
// diese Pipe bedient sowieso nur lsarpc.
var lsarpcTestIfUUID = [16]byte{0x78, 0x57, 0x34, 0x12, 0x34, 0x12, 0xcd, 0xab, 0xef, 0x00, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab}

func buildBindPDU(callID uint32) []byte {
	var body []byte
	put16 := func(v uint16) {
		var t [2]byte
		binary.LittleEndian.PutUint16(t[:], v)
		body = append(body, t[:]...)
	}
	put32 := func(v uint32) {
		var t [4]byte
		binary.LittleEndian.PutUint32(t[:], v)
		body = append(body, t[:]...)
	}
	put16(4280)               // max_xmit_frag
	put16(4280)               // max_recv_frag
	put32(0)                  // assoc_group_id
	body = append(body, 1, 0) // n_context_elem=1, reserved
	put16(0)                  // reserved2
	put16(0)                  // context_id=0
	body = append(body, 1, 0) // n_transfer_syn=1, reserved
	body = append(body, lsarpcTestIfUUID[:]...)
	put32(0) // abstract_syntax version
	body = append(body, ndrTransferUUID[:]...)
	put32(ndrTransferVers)
	return append(rpcCommonHdr(rpcPTypeBind, callID, 16+len(body)), body...)
}

// parseBindAckAccepted: Spiegelbild von buildBindAck (dcerpc.go) fuer genau ein vorgeschlagenes
// Kontextelement - liefert, ob es angenommen wurde (result=acceptance=0).
func parseBindAckAccepted(resp []byte) bool {
	h, ok := parseRPCHdr(resp)
	if !ok || h.ptype != rpcPTypeBindAck {
		return false
	}
	b := resp[h.bodyOff:]
	if len(b) < 10 {
		return false
	}
	secLen := int(binary.LittleEndian.Uint16(b[8:10]))
	pos := 10 + secLen
	if r := pos % 4; r != 0 {
		pos += 4 - r
	}
	if len(b) < pos+4 {
		return false
	}
	nResults := b[pos]
	pos += 4
	if nResults == 0 || len(b) < pos+2 {
		return false
	}
	return binary.LittleEndian.Uint16(b[pos:pos+2]) == 0
}

func buildRequestPDU(callID uint32, opnum uint16, stub []byte) []byte {
	body := make([]byte, 8+len(stub))
	binary.LittleEndian.PutUint32(body[0:4], uint32(len(stub))) // alloc_hint
	binary.LittleEndian.PutUint16(body[6:8], opnum)
	copy(body[8:], stub)
	return append(rpcCommonHdr(rpcPTypeRequest, callID, 16+len(body)), body...)
}

func parseResponseStub(resp []byte) ([]byte, bool) {
	h, ok := parseRPCHdr(resp)
	if !ok || h.ptype != rpcPTypeResponse {
		return nil, false
	}
	b := resp[h.bodyOff:]
	if len(b) < 8 {
		return nil, false
	}
	return b[8:], true
}

func buildLookupNamesStub(handle [20]byte, names []string) []byte {
	var e ndrEnc
	e.raw(handle[:])
	e.u32(uint32(len(names))) // Count
	e.u32(uint32(len(names))) // Names: conformant-array max_count (Top-Level-Ref, kein Referent)
	for _, n := range names {
		u := utf16le(n)
		e.u16(uint16(len(u))) // Length
		e.u16(uint16(len(u))) // MaximumLength
		e.u32(1)              // Buffer-Referent (nicht-NULL)
	}
	for _, n := range names {
		e.utf16String(n)
	}
	return e.b
}

func buildLookupSidsStub(handle [20]byte, sids []string) []byte {
	var e ndrEnc
	e.raw(handle[:])
	e.u32(uint32(len(sids))) // LSAPR_SID_ENUM_BUFFER.Entries
	e.u32(1)                 // SidInfo-Referent (nicht-NULL)
	e.u32(uint32(len(sids))) // conformant-array max_count
	for i := range sids {
		e.u32(uint32(0x00010000 + i)) // je-SID-Zeiger-Referent, eindeutig und nicht-NULL
	}
	for _, s := range sids {
		b, err := encodeSID(s)
		if err != nil {
			panic(err)
		}
		e.u32(uint32((len(b) - 8) / 4)) // NDR-vorgezogener max_count (SubAuthorityCount)
		e.raw(b[:8])                    // Revision/SubAuthorityCount/IdentifierAuthority
		e.raw(b[8:])                    // SubAuthority[]
	}
	e.u32(0) // TranslatedNames.Entries = 0 (Eingabe immer leer, siehe lsarpc.go)
	e.u32(0) // TranslatedNames.Names-Zeiger = NULL
	return e.b
}

// decodeDomainList: Spiegelbild von (*ndrEnc).referencedDomainList (lsarpc.go) - beide
// Lookup-Antworten beginnen damit.
func decodeDomainList(t *testing.T, d *ndrDec) (domainName, domainSID string) {
	t.Helper()
	must := func(ok bool, what string) {
		t.Helper()
		if !ok {
			t.Fatalf("decodeDomainList: %s", what)
		}
	}
	_, ok := d.u32()
	must(ok, "ReferencedDomains referent")
	entries, ok := d.u32()
	must(ok, "Entries")
	if entries != 1 {
		t.Fatalf("decodeDomainList: Entries = %d, want 1", entries)
	}
	_, ok = d.u32()
	must(ok, "Domains ptr referent")
	maxEntries, ok := d.u32()
	must(ok && maxEntries >= 1, "MaxEntries")
	_, ok = d.u32()
	must(ok, "Domains max_count")
	_, ok = d.u16()
	must(ok, "Name.Length")
	_, ok = d.u16()
	must(ok, "Name.MaximumLength")
	_, ok = d.u32()
	must(ok, "Name.Buffer referent")
	_, ok = d.u32()
	must(ok, "Sid referent")
	name, ok := d.deferredUTF16()
	must(ok, "domain name")
	subCount, ok := d.u32()
	must(ok, "SID sub-authority count")
	fixed, ok := d.bytes(8)
	must(ok, "SID fixed part")
	subs, ok := d.bytes(int(subCount) * 4)
	must(ok, "SID sub-authorities")
	sid, _, err := decodeSID(append(append([]byte{}, fixed...), subs...))
	if err != nil {
		t.Fatalf("decodeDomainList: decodeSID: %v", err)
	}
	return name, sid
}

// TestLSARPCRoundTrip: siehe Paketkommentar oben - der volle Weg durch Baustufe 4.
func TestLSARPCRoundTrip(t *testing.T) {
	const user = "alice"
	const domain = ""
	const password = "Secret1!"
	const uid = 10005
	ntHashHex := osacct.NTHash(password)

	st := store.NewMem()
	srv := NewServer()
	srv.ShareName = "share"
	srv.ShareRoot = t.TempDir()
	srv.Store = st
	srv.NTHashOf = func(_ context.Context, name string) (string, bool) {
		if name != user {
			return "", false
		}
		return ntHashHex, true
	}
	srv.LookupName = func(_ context.Context, name string) (int, bool, bool) {
		if name != user {
			return 0, false, false
		}
		return uid, false, true
	}
	srv.LookupID = func(_ context.Context, id int, group bool) (string, bool) {
		if id != uid || group {
			return "", false
		}
		return user, true
	}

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

	// TreeConnect auf IPC$ - muss shareTypePipe melden (siehe conn.go handleTreeConnect).
	resp = c.send(reqTreeConnect(c.nextMsgID(), sessionID, `\\127.0.0.1\IPC$`))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("treeconnect(IPC$) status = %#x", respStatus(resp))
	}
	if shareType := resp[66]; shareType != shareTypePipe {
		t.Fatalf("treeconnect(IPC$) ShareType = %#x, want shareTypePipe", shareType)
	}
	treeID := respTreeID(resp)

	// Create \PIPE\lsarpc.
	resp = c.send(reqCreate(c.nextMsgID(), treeID, sessionID, "lsarpc", 1, false))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("create(lsarpc) status = %#x", respStatus(resp))
	}
	var pipeID [16]byte
	copy(pipeID[:], resp[128:144])

	writeThenRead := func(label string, data []byte) []byte {
		t.Helper()
		resp := c.send(reqWrite(c.nextMsgID(), treeID, sessionID, pipeID, 0, data))
		if respStatus(resp) != statusSuccess {
			t.Fatalf("write(%s) status = %#x", label, respStatus(resp))
		}
		resp = c.send(reqRead(c.nextMsgID(), treeID, sessionID, pipeID, 65536, 0))
		if respStatus(resp) != statusSuccess {
			t.Fatalf("read(%s response) status = %#x", label, respStatus(resp))
		}
		n := binary.LittleEndian.Uint32(resp[68:72])
		return resp[80 : 80+int(n)]
	}

	// Bind.
	bindAck := writeThenRead("bind", buildBindPDU(1))
	if !parseBindAckAccepted(bindAck) {
		t.Fatal("bind_ack: context not accepted")
	}

	// LsarOpenPolicy2.
	var openReq ndrEnc
	openReq.u32(0) // SystemName = NULL
	openReq.u32(0) // ObjectAttributes.Length
	openReq.u32(0) // RootDirectory
	openReq.u32(0) // ObjectName
	openReq.u32(0) // Attributes
	openReq.u32(0) // SecurityDescriptor
	openReq.u32(0) // SecurityQualityOfService = NULL
	openReq.u32(0) // DesiredAccess
	openPDU := writeThenRead("openpolicy2", buildRequestPDU(2, lsaOpOpenPolicy2, openReq.b))
	openStub, ok := parseResponseStub(openPDU)
	if !ok {
		t.Fatal("openpolicy2: could not parse response PDU")
	}
	d := &ndrDec{b: openStub}
	handleBytes, ok := d.bytes(20)
	if !ok {
		t.Fatal("openpolicy2: could not read policy handle")
	}
	var policyHandle [20]byte
	copy(policyHandle[:], handleBytes)
	openStatus, ok := d.u32()
	if !ok || openStatus != ntStatusSuccess {
		t.Fatalf("openpolicy2 status = %#x, want success", openStatus)
	}

	// LsarLookupNames("alice") -> erwartet uid als RelativeId, DomainIndex=0, SidTypeUser.
	namesPDU := writeThenRead("lookupnames", buildRequestPDU(3, lsaOpLookupNames, buildLookupNamesStub(policyHandle, []string{user})))
	namesStub, ok := parseResponseStub(namesPDU)
	if !ok {
		t.Fatal("lookupnames: could not parse response PDU")
	}
	d = &ndrDec{b: namesStub}
	gotDomainName, gotDomainSID := decodeDomainList(t, d)
	if gotDomainName != computerName() {
		t.Fatalf("lookupnames: domain name = %q, want %q", gotDomainName, computerName())
	}
	if gotDomainSID != domainSID {
		t.Fatalf("lookupnames: domain SID = %q, want %q", gotDomainSID, domainSID)
	}
	tsEntries, ok := d.u32()
	if !ok || tsEntries != 1 {
		t.Fatalf("lookupnames: TranslatedSids.Entries = %d, want 1", tsEntries)
	}
	if _, ok := d.u32(); !ok { // Sids ptr referent
		t.Fatal("lookupnames: Sids ptr referent")
	}
	if _, ok := d.u32(); !ok { // conformant-array max_count
		t.Fatal("lookupnames: Sids max_count")
	}
	use, ok1 := d.u32()
	relID, ok2 := d.u32()
	domIdx, ok3 := d.u32()
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("lookupnames: could not read LSA_TRANSLATED_SID")
	}
	if use != sidTypeUser || relID != uid || domIdx != 0 {
		t.Fatalf("lookupnames: translated SID = {Use:%d RelativeId:%d DomainIndex:%d}, want {%d %d 0}", use, relID, domIdx, sidTypeUser, uint32(uid))
	}
	namesMapped, ok := d.u32()
	if !ok || namesMapped != 1 {
		t.Fatalf("lookupnames: MappedCount = %d, want 1", namesMapped)
	}
	namesStatus, ok := d.u32()
	if !ok || namesStatus != ntStatusSuccess {
		t.Fatalf("lookupnames status = %#x, want success", namesStatus)
	}

	// LsarLookupSids(userSID) -> erwartet "alice" zurueck.
	sidsPDU := writeThenRead("lookupsids", buildRequestPDU(4, lsaOpLookupSids, buildLookupSidsStub(policyHandle, []string{userSID})))
	sidsStub, ok := parseResponseStub(sidsPDU)
	if !ok {
		t.Fatal("lookupsids: could not parse response PDU")
	}
	d = &ndrDec{b: sidsStub}
	decodeDomainList(t, d) // bereits oben geprueft - hier nur ueberspringen
	tnEntries, ok := d.u32()
	if !ok || tnEntries != 1 {
		t.Fatalf("lookupsids: TranslatedNames.Entries = %d, want 1", tnEntries)
	}
	if _, ok := d.u32(); !ok { // Names ptr referent
		t.Fatal("lookupsids: Names ptr referent")
	}
	if _, ok := d.u32(); !ok { // conformant-array max_count
		t.Fatal("lookupsids: Names max_count")
	}
	use2, ok1 := d.u32()
	nameLen, ok2 := d.u16()
	if _, ok := d.u16(); !ok { // MaximumLength
		t.Fatal("lookupsids: Name.MaximumLength")
	}
	bufRef, ok3 := d.u32()
	gotDomIdx, ok4 := d.u32()
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatal("lookupsids: could not read LSAPR_TRANSLATED_NAME fixed part")
	}
	if use2 != sidTypeUser || gotDomIdx != 0 {
		t.Fatalf("lookupsids: translated name fixed = {Use:%d DomainIndex:%d}, want {%d 0}", use2, gotDomIdx, sidTypeUser)
	}
	if bufRef == 0 {
		t.Fatal("lookupsids: expected non-null name buffer")
	}
	gotName, ok := d.deferredUTF16()
	if !ok {
		t.Fatal("lookupsids: could not read translated name buffer")
	}
	if n := int(nameLen) / 2; n <= len(gotName) {
		gotName = gotName[:n]
	}
	if gotName != user {
		t.Fatalf("lookupsids: translated name = %q, want %q", gotName, user)
	}
	sidsMapped, ok := d.u32()
	if !ok || sidsMapped != 1 {
		t.Fatalf("lookupsids: MappedCount = %d, want 1", sidsMapped)
	}
	sidsStatus, ok := d.u32()
	if !ok || sidsStatus != ntStatusSuccess {
		t.Fatalf("lookupsids status = %#x, want success", sidsStatus)
	}

	// LsarClose.
	closePDU := writeThenRead("close", buildRequestPDU(5, lsaOpClose, policyHandle[:]))
	closeStub, ok := parseResponseStub(closePDU)
	if !ok {
		t.Fatal("close: could not parse response PDU")
	}
	d = &ndrDec{b: closeStub}
	if _, ok := d.bytes(20); !ok {
		t.Fatal("close: could not read zeroed handle")
	}
	closeStatus, ok := d.u32()
	if !ok || closeStatus != ntStatusSuccess {
		t.Fatalf("close status = %#x, want success", closeStatus)
	}

	resp = c.send(reqClose(c.nextMsgID(), treeID, sessionID, pipeID))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("close(pipe) status = %#x", respStatus(resp))
	}
}
