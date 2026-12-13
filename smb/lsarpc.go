// lsarpc.go (2026-12-05, Konzept Abschnitt 4b): die drei einzigen LSARPC-Operationen, die Explorers
// "Select Users or Groups"-Dialog und der Security-Tab-Namen-aufloeser tatsaechlich benutzen -
// LsarOpenPolicy2 (Opnum 44), LsarLookupNames (Opnum 14), LsarLookupSids (Opnum 15) - sowie LsarClose
// (Opnum 0, trivial, aber praktisch jeder wohlerzogene RPC-Client ruft sie zum Schluss auf). Kein
// SAMR, keine Domaenen-Vertrauensstellung, keine Aufzaehlung ("RID cycling") - siehe Haertungs-
// Abschnitt 10e im Konzept: dieser Stub loest ausschliesslich SIDs/Namen auf, die der Aufrufer schon
// mitbringt, nichts zaehlt alle Konten/Gruppen auf.
package smb

import (
	"context"
	"crypto/rand"
	"strings"
	"time"
)

// pipeState: Zustand einer offenen \PIPE\lsarpc-Instanz (eine je Create, siehe conn.go
// handleCreate/openFile.pipe). bound = Bind-PDU bereits verarbeitet (siehe dcerpc.go). out = die
// naechste Read()-Antwort, vom letzten Write() erzeugt. handle/handleOpen: die (einzige) von
// LsarOpenPolicy2 ausgegebene Policy-Handle-Instanz dieser Pipe - LookupNames/LookupSids pruefen sie,
// LsarClose loescht sie wieder.
type pipeState struct {
	srvsvc     bool // \PIPE\srvsvc statt lsarpc (srvsvc.go)
	mds        bool // \PIPE\mdssvc: Spotlight (mdssvc.go)
	svc        bool // \PIPE\svcctl (svcctl.go, 0.83.5)
	wks        bool // \PIPE\wkssvc (wkssvc.go, 0.83.5)
	samr       bool // \PIPE\samr (samr.go, 0.83.5)
	samrH      map[[20]byte]samrHandle
	dssetup    bool // Bind auf DSSETUP (dssetup.go, 0.83.4): "Hinzufuegen..." im Sicherheitsdialog
	mdsH       map[[20]byte]*mdsCtx
	blobInline bool // mdssvc_cmd: Blob ohne Zeiger-Kennung (so hat der Client die Anfrage geschickt)
	maxRecv    int  // max_recv_frag aus dem Bind: groesste Antwort-PDU
	bound      bool
	out        []byte
	handle     [20]byte
	handleOpen bool
}

const (
	lsaOpClose           = 0
	lsaOpOpenPolicy      = 6 // aeltere Variante: Samba-Clients (smbcacls, rpcclient)
	lsaOpOpenPolicy2     = 44
	lsaOpLookupNames     = 14
	lsaOpLookupSids      = 15
	lsaOpQueryInfoPolicy = 7 // LsarQueryInformationPolicy: Windows-Sicherheitsdialog fragt damit Domaenen-Zugehoerigkeit ab
)

// SID_NAME_USE (MS-DTYP 2.4.2.3 / MS-LSAT 2.2.13).
const (
	sidTypeUser    uint32 = 1
	sidTypeGroup   uint32 = 2
	sidTypeUnknown uint32 = 8
)

const (
	ntStatusSuccess       uint32 = 0x00000000
	ntStatusSomeNotMapped uint32 = 0x00000107 // STATUS_SOME_NOT_MAPPED (Warnung, kein Fehler - High-Bit=0)
	ntStatusNoneMapped    uint32 = 0xC0000073 // STATUS_NONE_MAPPED
)

// lsarpcCall: wird von dcerpc.go fuer jede Request-PDU gerufen. ok=false heisst "unbekannter/kaputter
// Opnum" (fuehrt zu einer Fault-PDU, siehe dcerpc.go) - ein erfolgreich bearbeiteter Aufruf liefert
// immer ok=true, auch wenn der fachliche NTSTATUS-Rueckgabewert selbst einen Fehler traegt (z.B.
// STATUS_NONE_MAPPED) - das ist RPC-seitig trotzdem eine gueltige Response-PDU.
func lsarpcCall(c *conn, sess *session, pipe *pipeState, opnum uint16, stub []byte) ([]byte, bool) {
	switch opnum {
	case lsaOpOpenPolicy:
		// SystemName/ObjectAttributes/DesiredAccess werden nicht gebraucht, daher nicht geparst
		return newPolicyHandle(pipe), true
	case lsaOpOpenPolicy2:
		return lsarOpenPolicy2(pipe, stub)
	case lsaOpClose:
		return lsarClose(pipe, stub)
	case lsaOpLookupNames:
		return lsarLookupNames(c, pipe, stub)
	case lsaOpLookupSids:
		return lsarLookupSids(c, pipe, stub)
	case lsaOpQueryInfoPolicy:
		return lsarQueryInfoPolicy(c, pipe, stub)
	}
	return nil, false
}

func parseObjectAttributes(d *ndrDec) bool {
	if _, ok := d.u32(); !ok { // Length
		return false
	}
	rootDir, ok := d.u32()
	if !ok || rootDir != 0 { // RootDirectory: in der Praxis immer NULL, siehe Dateikommentar oben
		return false
	}
	objName, ok := d.u32()
	if !ok || objName != 0 { // ObjectName: dito
		return false
	}
	if _, ok := d.u32(); !ok { // Attributes
		return false
	}
	secDesc, ok := d.u32()
	if !ok || secDesc != 0 { // SecurityDescriptor: dito
		return false
	}
	sqos, ok := d.u32()
	if !ok {
		return false
	}
	if sqos != 0 {
		// SECURITY_QUALITY_OF_SERVICE: Length(4) ImpersonationLevel(2, NDR enum16!) ContextTrackingMode(1)
		// EffectiveOnly(1) = 8 Byte (Trace Windows 11 gegen .203: Length=12 ist die C-Strukturgroesse,
		// auf dem Draht sind es 8; mit skip(12) lief DesiredAccess ueber das Ende -> Fault, RPC 1717).
		if !d.skip(8) {
			return false
		}
	}
	return true
}

func lsarOpenPolicy2(pipe *pipeState, stub []byte) ([]byte, bool) {
	d := &ndrDec{b: stub}
	ref, ok := d.u32() // SystemName: unique pointer
	if !ok {
		return nil, false
	}
	if ref != 0 {
		if _, ok := d.deferredUTF16(); !ok { // Inhalt ungenutzt - wird ohnehin ignoriert (lokale LSA, kein Servername noetig)
			return nil, false
		}
	}
	if !parseObjectAttributes(d) {
		return nil, false
	}
	if _, ok := d.u32(); !ok { // DesiredAccess: ungenutzt, dieser Stub kennt keine RechteprÃ¼fung auf dem Policy-Handle selbst
		return nil, false
	}

	return newPolicyHandle(pipe), true
}

// newPolicyHandle: Antwort-Stub von LsarOpenPolicy und LsarOpenPolicy2 (identisch)
func newPolicyHandle(pipe *pipeState) []byte {
	var h [20]byte
	rand.Read(h[4:]) // Attributes(4) bleibt 0; die 16 Byte UUID machen das Handle fuer diese Pipe-Instanz eindeutig
	pipe.handle, pipe.handleOpen = h, true

	var e ndrEnc
	e.raw(h[:])
	e.u32(ntStatusSuccess)
	return e.b
}

func lsarClose(pipe *pipeState, stub []byte) ([]byte, bool) {
	d := &ndrDec{b: stub}
	if _, ok := d.bytes(20); !ok { // PolicyHandle (Festgroesse, kein Zeiger - direkt eingebettet)
		return nil, false
	}
	pipe.handleOpen = false
	var e ndrEnc
	e.raw(make([]byte, 20)) // genullte Handle, wie von echten LSA-Servern gemeldet
	e.u32(ntStatusSuccess)
	return e.b, true
}

// checkPolicyHandle: alle drei Lookup-Operationen verlangen ein zuvor geoeffnetes Policy-Handle -
// ohne IPC$-TreeConnect (das schon vollstaendige NTLMv2-Authentifizierung voraussetzt, siehe conn.go
// handleTreeConnect) und ohne LsarOpenPolicy2 kommt hier niemand hin.
func checkPolicyHandle(pipe *pipeState, d *ndrDec) bool {
	hb, ok := d.bytes(20)
	if !ok || !pipe.handleOpen {
		return false
	}
	return string(hb) == string(pipe.handle[:])
}

// domainTrustInfo: die einzige Domaene, die dieser Stub kennt (Konzept Abschnitt 2: keine
// Domaenen-Vertrauensstellung, eine einzige, selbst erzeugte Domaenen-SID) - Grundlage fuer
// LSAPR_REFERENCED_DOMAIN_LIST in beiden Lookup-Antworten.
func (c *conn) domainTrustInfo(ctx context.Context) (name, sid string, ok bool) {
	sid, err := DomainSID(ctx, c.s.Store)
	if err != nil {
		return "", "", false
	}
	return computerName(), sid, true // wie SAMR/echter Standalone-Server: lokale Konten gehoeren zur Domaene "Rechnername" - derselbe Name wie in buildChallenge (ntlm.go) - eine Instanz, eine "Domaene"
}

// encodeReferencedDomainList: LSAPR_REFERENCED_DOMAIN_LIST mit genau einem Eintrag (siehe
// domainTrustInfo). Immer non-NULL zurueckgegeben, auch wenn am Ende kein Name aufgeloest werden
// konnte - Windows-Clients erwarten die Domaenenliste unabhaengig vom Mapping-Erfolg einzelner
// Eintraege.
func (e *ndrEnc) referencedDomainList(domainName, domainSID string) error {
	sidBytes, err := encodeSID(domainSID)
	if err != nil {
		return err
	}
	e.u32(0x00020000) // ReferencedDomains-Referent (immer gesetzt, siehe Funktionskommentar)
	e.u32(1)          // Entries
	e.u32(0x00020004) // Domains-Zeiger-Referent
	e.u32(1)          // MaxEntries (MS-LSAT 2.2.12 - fehlte bis 05.12., Windows: RPC 1783 bad stub data)
	e.u32(1)          // conformant-array max_count (ein LSAPR_TRUST_INFORMATION-Eintrag)
	e.u16(uint16(len(domainName) * 2))
	e.u16(uint16(len(domainName) * 2))
	e.u32(0x00020008) // Name.Buffer-Referent
	e.u32(0x0002000c) // Sid-Referent
	e.utf16String(domainName)
	e.u32(uint32((len(sidBytes) - 8) / 4)) // NDR-vorgezogener max_count der RPC_SID (= SubAuthorityCount)
	e.raw(sidBytes)
	return nil
}

func lsarLookupNames(c *conn, pipe *pipeState, stub []byte) ([]byte, bool) {
	if c.s.LookupName == nil {
		return nil, false
	}
	d := &ndrDec{b: stub}
	if !checkPolicyHandle(pipe, d) {
		return nil, false
	}
	count, ok := d.u32()
	if !ok || count > 1000 { // Haertung (Konzept Abschnitt 10d): Obergrenze wie bei QueryInfo/SetInfo
		return nil, false
	}
	maxCount, ok := d.u32() // Names: conformant-array, Top-Level-Ref-Zeiger - keine eigene Referent-ID
	if !ok || maxCount != count {
		return nil, false
	}
	fixed := make([]ndrUnicodeStringFixed, count)
	for i := range fixed {
		f, ok := d.unicodeStringFixed()
		if !ok {
			return nil, false
		}
		fixed[i] = f
	}
	names := make([]string, count)
	for i, f := range fixed {
		if f.bufRef == 0 {
			continue
		}
		s, ok := d.deferredUTF16()
		if !ok {
			return nil, false
		}
		if n := int(f.length) / 2; n <= len(s) {
			s = s[:n]
		}
		names[i] = s
	}

	ctx := context.Background()
	domainName, domainSID, ok := c.domainTrustInfo(ctx)
	if !ok {
		return nil, false
	}

	type resolved struct {
		id      int
		isGroup bool
		found   bool
	}
	res := make([]resolved, count)
	mapped := uint32(0)
	for i, n := range names {
		id, isGroup, found := c.s.LookupName(ctx, stripAccountDomain(n))
		res[i] = resolved{id, isGroup, found}
		if found {
			mapped++
		}
	}

	var e ndrEnc
	if err := e.referencedDomainList(domainName, domainSID); err != nil {
		return nil, false
	}
	e.u32(count) // TranslatedSids.Entries (eingebettet, kein eigener Referent - Top-Level-Ref)
	if count > 0 {
		e.u32(0x00030000) // Sids-Zeiger-Referent
		e.u32(count)      // conformant-array max_count
		for _, r := range res {
			if r.found {
				use := sidTypeUser
				if r.isGroup {
					use = sidTypeGroup
				}
				rid := r.id
				if r.isGroup {
					rid += groupRIDBase // eigener RID-Bereich fuer Gruppen (sid.go GroupSID)
				}
				e.u32(use)
				e.u32(uint32(rid))
				e.u32(0) // DomainIndex: unsere einzige Domaene, siehe domainTrustInfo
			} else {
				e.u32(sidTypeUnknown)
				e.u32(0)
				e.u32(0xffffffff) // DomainIndex -1: "kein zugehoeriges Domaenen-Element" (MS-LSAT 2.2.14)
			}
		}
	} else {
		e.u32(0) // Sids-Zeiger: NULL, wenn Entries=0 (MS-LSAT 2.2.15)
	}
	e.u32(mapped)
	status := ntStatusSuccess
	switch {
	case count > 0 && mapped == 0:
		status = ntStatusNoneMapped
	case mapped < count:
		status = ntStatusSomeNotMapped
	}
	e.u32(status)
	return e.b, true
}

func lsarLookupSids(c *conn, pipe *pipeState, stub []byte) ([]byte, bool) {
	if c.s.LookupID == nil {
		return nil, false
	}
	d := &ndrDec{b: stub}
	if !checkPolicyHandle(pipe, d) {
		return nil, false
	}
	entries, ok := d.u32() // LSAPR_SID_ENUM_BUFFER.Entries
	if !ok || entries > 1000 {
		return nil, false
	}
	sidInfoRef, ok := d.u32() // LSAPR_SID_ENUM_BUFFER.SidInfo: Zeiger auf ein Array von SID-Zeigern
	if !ok {
		return nil, false
	}
	sids := make([]string, entries)
	if sidInfoRef != 0 {
		maxCount, ok := d.u32()
		if !ok || maxCount != entries {
			return nil, false
		}
		refs := make([]uint32, entries)
		for i := range refs {
			r, ok := d.u32()
			if !ok {
				return nil, false
			}
			refs[i] = r
		}
		for i, r := range refs {
			if r == 0 {
				continue
			}
			subCount, ok := d.u32() // NDR-vorgezogener max_count der RPC_SID
			if !ok {
				return nil, false
			}
			fixed, ok := d.bytes(8) // Revision(1) SubAuthorityCount(1) IdentifierAuthority(6)
			if !ok {
				return nil, false
			}
			subs, ok := d.bytes(int(subCount) * 4)
			if !ok {
				return nil, false
			}
			raw := append(append([]byte{}, fixed...), subs...)
			sid, _, err := decodeSID(raw)
			if err != nil {
				return nil, false
			}
			sids[i] = sid
		}
	}
	// TranslatedNames (Eingabe, [in,out]): in der Praxis immer leer mitgeschickt (Entries=0, Names-
	// Zeiger NULL) - siehe Dateikommentar zu LsarLookupNames' analogem Eingabefeld. Andere Werte
	// lehnt dieser minimale Stub bewusst ab (fail-closed), statt sie zu interpretieren.
	tnEntries, ok := d.u32()
	if !ok || tnEntries != 0 {
		return nil, false
	}
	tnNamesRef, ok := d.u32()
	if !ok || tnNamesRef != 0 {
		return nil, false
	}

	ctx := context.Background()
	domainSID, err := DomainSID(ctx, c.s.Store)
	if err != nil {
		return nil, false
	}
	domainName := computerName()

	type resolved struct {
		name    string
		isGroup bool
		found   bool
	}
	res := make([]resolved, entries)
	mapped := uint32(0)
	for i, sid := range sids {
		rid, ok := domainRelativeID(sid, domainSID)
		if !ok {
			continue
		}
		id, isGroup := ridToID(rid)
		name, found := c.s.LookupID(ctx, id, isGroup)
		res[i] = resolved{name, isGroup, found}
		if found {
			mapped++
		}
	}

	var e ndrEnc
	if err := e.referencedDomainList(domainName, domainSID); err != nil {
		return nil, false
	}
	e.u32(entries) // TranslatedNames.Entries
	if entries > 0 {
		e.u32(0x00040000)
		e.u32(entries)
		type fixedName struct {
			use     uint32
			name    string
			haveBuf bool
		}
		fns := make([]fixedName, entries)
		for i, r := range res {
			if r.found {
				use := sidTypeUser
				if r.isGroup {
					use = sidTypeGroup
				}
				fns[i] = fixedName{uint32(use), r.name, true}
			} else {
				fns[i] = fixedName{sidTypeUnknown, "", false}
			}
		}
		for i, f := range fns {
			e.u32(f.use)
			e.u16(uint16(len(f.name) * 2))
			e.u16(uint16(len(f.name) * 2))
			if f.haveBuf {
				e.u32(0x00050000 + uint32(i)*4)
			} else {
				e.u32(0)
			}
			if res[i].found {
				e.u32(0) // DomainIndex: unsere einzige Domaene
			} else {
				e.u32(0xffffffff) // DomainIndex -1: nicht aufgeloest (MS-LSAT 2.2.19)
			}
		}
		for _, f := range fns {
			if f.haveBuf {
				e.utf16String(f.name)
			}
		}
	} else {
		e.u32(0)
	}
	e.u32(mapped)
	status := ntStatusSuccess
	switch {
	case entries > 0 && mapped == 0:
		status = ntStatusNoneMapped
	case mapped < entries:
		status = ntStatusSomeNotMapped
	}
	e.u32(status)
	return e.b, true
}

// domainRelativeID: prueft, ob sid zu unserer eigenen Domaenen-SID gehoert, und liefert die
// relative Kennung (Uid/Gid, siehe sid.go UserSID/GroupSID) - ein SID aus einer anderen/fremden
// Domaene (kommt bei diesem Stub praktisch nicht vor, da keine Vertrauensstellung existiert) liefert
// ok=false statt geraten zu werden.
func domainRelativeID(sid, domainSID string) (int, bool) {
	if len(sid) <= len(domainSID)+1 || sid[:len(domainSID)] != domainSID || sid[len(domainSID)] != '-' {
		return 0, false
	}
	rest := sid[len(domainSID)+1:]
	n := 0
	for _, r := range rest {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// lsarQueryInfoPolicy (Opnum 7, 0.83.5): PolicyPrimaryDomainInformation (3) = Arbeitsgruppe ohne SID
// (eigenstaendiger Server, nicht Mitglied einer Domaene) und PolicyAccountDomainInformation (5) =
// eigene Domaenen-SID. Ohne diese Antwort bricht "Hinzufuegen..." im Windows-Sicherheitsdialog mit
// "kann nicht feststellen, ob der Computer einer Domaene angehoert" ab.
func lsarQueryInfoPolicy(c *conn, pipe *pipeState, stub []byte) ([]byte, bool) {
	d := &ndrDec{b: stub}
	if !checkPolicyHandle(pipe, d) {
		return nil, false
	}
	level, ok := d.u16()
	if !ok {
		return nil, false
	}
	var e ndrEnc
	if level != 3 && level != 5 {
		e.u32(0)
		e.u32(0xC0000003) // STATUS_INVALID_INFO_CLASS
		return e.b, true
	}
	name := computerName() // wie wkssvc: kein Domaenenname, den Windows erst per Zeitueberschreitung verwirft
	var sidBytes []byte
	if level == 5 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		dn, dsid, ok := c.domainTrustInfo(ctx)
		if !ok {
			e.u32(0)
			e.u32(0xC00000DA) // STATUS_INVALID_SERVER_STATE
			return e.b, true
		}
		sb, err := encodeSID(dsid)
		if err != nil {
			e.u32(0)
			e.u32(0xC00000DA)
			return e.b, true
		}
		name, sidBytes = dn, sb
	}
	e.u32(0x00020000)
	e.u16(uint16(level))
	e.align(4)
	e.u16(uint16(len(name) * 2))
	e.u16(uint16(len(name) * 2))
	e.u32(0x00020004)
	if sidBytes != nil {
		e.u32(0x00020008)
	} else {
		e.u32(0)
	}
	e.utf16String(name)
	if sidBytes != nil {
		e.u32(uint32((len(sidBytes) - 8) / 4))
		e.raw(sidBytes)
	}
	e.u32(ntStatusSuccess)
	return e.b, true
}

// stripAccountDomain: Windows fragt nach "RECHNER\konto" oder "ARBEITSGRUPPE\konto" bzw. ".\konto";
// aufgeloest wird nur der Kontoname (0.83.5).
func stripAccountDomain(n string) string {
	if i := strings.LastIndexByte(n, '\\'); i >= 0 {
		d := n[:i]
		if d == "." || strings.EqualFold(d, computerName()) || strings.EqualFold(d, workgroup()) {
			return n[i+1:]
		}
	}
	return n
}