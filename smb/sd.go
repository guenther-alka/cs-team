// sd.go (2026-12-05, SMB Schritt 3 - siehe csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 4a):
// MS-DTYP Security-Descriptor-Binaerformat (self-relative), fuer SMB2 QUERY_INFO/SET_INFO mit
// InfoType=SECURITY. EncodeSD/DecodeSD wandeln das eigene Acl-Modell (acl.go) 1:1 in dieses
// Wire-Format um und zurueck, OHNE die ACE-Reihenfolge neu zu sortieren - Windows schreibt beim
// Speichern bereits in kanonischer Reihenfolge (Deny vor Allow); ein eigenes Umsortieren wuerde die
// Deny-Semantik gegenueber dem, was Explorer anzeigt, verfaelschen (siehe Konzept Abschnitt 3,
// Hinweis "Important: Windows writes ACEs in canonical order").
//
// Rechte-Abbildung Rights <-> NTFS-Zugriffsmaske: bewusst keine Nachbildung von Windows' exakten
// "Vollzugriff/Aendern/Lesen und Ausfuehren"-Checkbox-Kombinationen (das ist reine Komfort-
// Darstellung in Explorer, keine Sicherheitsfrage) - nur die Einzelrechte selbst sind exakt die
// echten FILE_GENERIC_*/DELETE/WRITE_DAC/WRITE_OWNER-Bits. Eine nicht erkannte Maske zeigt Explorer
// als "Special permissions" an statt eines vorgefertigten Haekchens - funktional korrekt, nur
// optisch weniger huebsch; siehe KISS-Projektphilosophie.
package smb

import (
	"encoding/binary"
	"fmt"
)

const (
	maskFileGenericRead  uint32 = 0x00120089
	maskFileGenericWrite uint32 = 0x00120116
	maskDelete           uint32 = 0x00010000
	maskReadControl      uint32 = 0x00020000
	maskWriteDAC         uint32 = 0x00040000
	maskWriteOwner       uint32 = 0x00080000

	maskReadData    uint32 = 0x00000001 // FILE_READ_DATA / FILE_LIST_DIRECTORY
	maskWriteData   uint32 = 0x00000002 // FILE_WRITE_DATA / FILE_ADD_FILE
	maskAppendData  uint32 = 0x00000004 // FILE_APPEND_DATA / FILE_ADD_SUBDIRECTORY
	maskDeleteChild uint32 = 0x00000040 // FILE_DELETE_CHILD
	maskWriteAttr   uint32 = 0x00000100 // FILE_WRITE_ATTRIBUTES
	maskFullControl uint32 = 0x001F01FF // Explorer "Vollzugriff"
	maskGenericExec uint32 = 0x001200A0 // FILE_GENERIC_EXECUTE

	genericAll     uint32 = 0x10000000
	genericExecute uint32 = 0x20000000
	genericWrite   uint32 = 0x40000000
	genericRead    uint32 = 0x80000000
)

// mapGeneric: GENERIC_*-Bits auf die dateispezifischen Rechte abbilden (MS-DTYP 2.4.3, Datei-Mapping).
func mapGeneric(m uint32) uint32 {
	if m&genericAll != 0 {
		m |= maskFullControl
	}
	if m&genericRead != 0 {
		m |= maskFileGenericRead
	}
	if m&genericWrite != 0 {
		m |= maskFileGenericWrite
	}
	if m&genericExecute != 0 {
		m |= maskGenericExec
	}
	return m &^ (genericAll | genericRead | genericWrite | genericExecute)
}

func rightsToMask(r Rights) uint32 {
	if r&allRights == allRights {
		return maskFullControl // sonst fehlen Execute/DeleteChild und Explorer zeigt kein "Vollzugriff"
	}
	if r&allRights == allRights&^(RightChangeACL|RightTakeOwnership) {
		return 0x1301bf // exactly Windows "Modify" (incl. traverse, without DELETE_CHILD): Explorer ticks "Modify" (guest shares, Everyone)
	}
	var m uint32 = maskReadControl // READ_CONTROL: immer gewaehrt, sonst zeigt Explorer "kann ACL nicht lesen"
	if r&RightRead != 0 {
		m |= maskFileGenericRead
	}
	if r&RightWrite != 0 {
		m |= maskFileGenericWrite &^ maskWriteAttr // eigenes Recht seit 0.77.1
	}
	if r&RightWriteAttr != 0 {
		m |= maskWriteAttr
	}
	if r&RightDelete != 0 {
		m |= maskDelete
	}
	if r&RightChangeACL != 0 {
		m |= maskWriteDAC
	}
	if r&RightTakeOwnership != 0 {
		m |= maskWriteOwner
	}
	if r&RightDeleteChild != 0 {
		m |= maskDeleteChild
	}
	return m
}

// maskToRights: Durchsetzungsrechte aus den Einzelbits (0.76.7). Vorher wurde die komplette
// FILE_GENERIC_WRITE-Maske samt READ_CONTROL verlangt - Explorers "Schreiben" (0x100116) enthaelt
// READ_CONTROL nicht und ging verloren, ein solches Deny wirkte also gar nicht.
func maskToRights(m uint32) Rights {
	m = mapGeneric(m)
	var r Rights
	if m&maskReadData != 0 {
		r |= RightRead
	}
	if m&(maskWriteData|maskAppendData) != 0 {
		r |= RightWrite
	}
	if m&maskDelete != 0 {
		r |= RightDelete
	}
	if m&maskWriteDAC != 0 {
		r |= RightChangeACL
	}
	if m&maskWriteOwner != 0 {
		r |= RightTakeOwnership
	}
	if m&maskDeleteChild != 0 {
		r |= RightDeleteChild
	}
	if m&maskWriteAttr != 0 {
		r |= RightWriteAttr
	}
	return r
}

const (
	aceTypeAllow = 0
	aceTypeDeny  = 1
)

// encodeAce: AceType(1) AceFlags(1) AceSize(2) Mask(4) SID(variable) - MS-DTYP 2.4.4.
func encodeAce(a Ace) ([]byte, error) {
	sidBytes, err := encodeSID(a.Subject)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 8+len(sidBytes))
	if a.Type == Deny {
		out[0] = aceTypeDeny
	} else {
		out[0] = aceTypeAllow
	}
	out[1] = byte(a.Flags)
	binary.LittleEndian.PutUint16(out[2:4], uint16(len(out)))
	mask := a.Mask
	if mask == 0 {
		mask = rightsToMask(a.Rights)
	}
	binary.LittleEndian.PutUint32(out[4:8], mask)
	copy(out[8:], sidBytes)
	return out, nil
}

// decodeAce liest ein ACE und gibt die verbrauchte Laenge zurueck (AceSize - laut Spezifikation
// massgeblich, nicht aus der SID-Laenge selbst hergeleitet, falls ein Client Padding anhaengt).
func decodeAce(b []byte) (Ace, int, error) {
	if len(b) < 8 {
		return Ace{}, 0, fmt.Errorf("ACE buffer too short: %d", len(b))
	}
	aceType := b[0]
	flags := b[1]
	size := int(binary.LittleEndian.Uint16(b[2:4]))
	mask := binary.LittleEndian.Uint32(b[4:8])
	if size < 8 || len(b) < size {
		return Ace{}, 0, fmt.Errorf("bad ACE size %d", size)
	}
	sid, _, err := decodeSID(b[8:size])
	if err != nil {
		return Ace{}, 0, err
	}
	t := Allow
	if aceType == aceTypeDeny {
		t = Deny
	}
	return Ace{Type: t, Subject: sid, Rights: maskToRights(mask), Flags: AceFlags(flags), Mask: mask}, size, nil
}

// encodeAcl: AclRevision(1)=2 Sbz1(1)=0 AclSize(2) AceCount(2) Sbz2(2)=0, danach die ACEs
// (MS-DTYP 2.4.5, ACL_REVISION=0x02).
func encodeAcl(aces []Ace) ([]byte, error) {
	header := make([]byte, 8)
	header[0] = 2 // AclRevision
	var body []byte
	for _, a := range aces {
		eb, err := encodeAce(a)
		if err != nil {
			return nil, err
		}
		body = append(body, eb...)
	}
	binary.LittleEndian.PutUint16(header[2:4], uint16(8+len(body)))
	binary.LittleEndian.PutUint16(header[4:6], uint16(len(aces)))
	return append(header, body...), nil
}

// decodeAcl liest AclRevision/Sbz1/AclSize/AceCount/Sbz2, danach genau AceCount ACEs nacheinander
// (jede Laenge aus der ACE selbst, siehe decodeAce) - NIE umsortiert (Konzept Abschnitt 3).
func decodeAcl(b []byte) ([]Ace, error) {
	if len(b) < 8 {
		return nil, fmt.Errorf("ACL buffer too short: %d", len(b))
	}
	count := int(binary.LittleEndian.Uint16(b[4:6]))
	aces := make([]Ace, 0, count)
	off := 8
	for i := 0; i < count; i++ {
		if off >= len(b) {
			return nil, fmt.Errorf("ACL truncated: expected %d ACEs, got %d", count, i)
		}
		ace, n, err := decodeAce(b[off:])
		if err != nil {
			return nil, err
		}
		aces = append(aces, ace)
		off += n
	}
	return aces, nil
}

const (
	sdSelfRelative  = 0x8000
	sdDaclPresent   = 0x0004
	sdDaclProtected = 0x1000
	sdDaclAutoInh   = 0x0400 // SE_DACL_AUTO_INHERITED: Explorer zeigt geerbte Eintraege mit Herkunft (0.77.0)
)

// EncodeSD wandelt das eigene Acl-Modell in einen MS-DTYP Security Descriptor (self-relative,
// 2.4.6) um - Aufbau: 20-Byte-Kopf, dann Owner-SID, Group-SID, DACL (keine SACL, kein Auditing).
func EncodeSD(acl Acl) ([]byte, error) {
	ownerB, err := encodeSID(acl.Owner)
	if err != nil {
		return nil, fmt.Errorf("owner SID: %w", err)
	}
	groupB, err := encodeSID(acl.Group)
	if err != nil {
		return nil, fmt.Errorf("group SID: %w", err)
	}
	daclB, err := encodeAcl(acl.Aces)
	if err != nil {
		return nil, fmt.Errorf("dacl: %w", err)
	}
	offOwner := 20
	offGroup := offOwner + len(ownerB)
	offDacl := offGroup + len(groupB)

	out := make([]byte, offDacl+len(daclB))
	out[0] = 1 // Revision
	control := uint16(sdSelfRelative | sdDaclPresent | sdDaclAutoInh)
	if acl.Protected {
		control |= sdDaclProtected
	}
	binary.LittleEndian.PutUint16(out[2:4], control)
	binary.LittleEndian.PutUint32(out[4:8], uint32(offOwner))
	binary.LittleEndian.PutUint32(out[8:12], uint32(offGroup))
	binary.LittleEndian.PutUint32(out[12:16], 0) // OffsetSacl: keine SACL
	binary.LittleEndian.PutUint32(out[16:20], uint32(offDacl))
	copy(out[offOwner:], ownerB)
	copy(out[offGroup:], groupB)
	copy(out[offDacl:], daclB)
	return out, nil
}

// DecodeSD liest einen self-relative Security Descriptor zurueck in das eigene Acl-Modell. Eine
// fehlende DACL (SE_DACL_PRESENT nicht gesetzt oder OffsetDacl==0) ergibt eine Acl ohne Aces (nicht
// Deny-all) - der Aufrufer faellt in dem Fall auf defaultACLFromMode zurueck, nicht DecodeSD selbst.
func DecodeSD(b []byte) (Acl, error) {
	if len(b) < 20 {
		return Acl{}, fmt.Errorf("security descriptor too short: %d", len(b))
	}
	control := binary.LittleEndian.Uint16(b[2:4])
	offOwner := binary.LittleEndian.Uint32(b[4:8])
	offGroup := binary.LittleEndian.Uint32(b[8:12])
	offDacl := binary.LittleEndian.Uint32(b[16:20])
	// wire-kontrolliert: ausserhalb des Puffers oder im Kopf -> Fehler statt Panic (Doku 10d)
	for _, o := range []uint32{offOwner, offGroup, offDacl} {
		if o != 0 && (o < 20 || uint64(o) >= uint64(len(b))) {
			return Acl{}, fmt.Errorf("security descriptor offset %d out of range (%d)", o, len(b))
		}
	}

	var acl Acl
	acl.Protected = control&sdDaclProtected != 0
	if offOwner > 0 {
		sid, _, err := decodeSID(b[offOwner:])
		if err != nil {
			return Acl{}, fmt.Errorf("owner SID: %w", err)
		}
		acl.Owner = sid
	}
	if offGroup > 0 {
		sid, _, err := decodeSID(b[offGroup:])
		if err != nil {
			return Acl{}, fmt.Errorf("group SID: %w", err)
		}
		acl.Group = sid
	}
	if control&sdDaclPresent != 0 && offDacl > 0 {
		aces, err := decodeAcl(b[offDacl:])
		if err != nil {
			return Acl{}, fmt.Errorf("dacl: %w", err)
		}
		acl.Aces = aces
	}
	return acl, nil
}
