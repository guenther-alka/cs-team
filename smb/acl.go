// acl.go (2026-12-05, SMB Schritt 3 - siehe csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitte 3+5):
// eigenes, einfaches ACE/ACL-Modell nach NTFS/NFSv4-Vorbild, komplett im Userspace durchgesetzt (wie
// Sambas vfs_acl_xattr-Modul). Wie das Modell auf der Platte landet, ist bewusst nicht Teil dieser
// Datei (siehe AclBackend, aclstore.go) - acl.go kennt nur die Datenstruktur und die Zugriffsregel.
package smb

import "os"

// Rights: eigenes, vereinfachtes Rechte-Bitmaske (nicht die volle NTFS-Zugriffsmaske - die Abbildung
// auf echte FILE_*-Bits macht sd.go beim Kodieren/Dekodieren fuers Explorer-Wire-Format).
type Rights uint32

const (
	RightRead Rights = 1 << iota
	RightWrite
	RightDelete
	RightChangeACL     // WRITE_DAC: Berechtigungen aendern
	RightTakeOwnership // WRITE_OWNER
	RightDeleteChild   // FILE_DELETE_CHILD (0.77.0): Inhalt eines Ordners loeschen, auch ohne DELETE am Objekt
	RightWriteAttr     // FILE_WRITE_ATTRIBUTES (0.77.1): Zeiten/Attribute setzen
)

// AceType: Allow oder Deny (Reihenfolge in Acl.Aces entscheidet, siehe Allowed()).
type AceType int

const (
	Allow AceType = iota
	Deny
)

// AceFlags: Vererbungsverhalten, Bits wie NTFS (siehe sd.go fuer die Wire-Werte).
type AceFlags int

const (
	FlagObjectInherit AceFlags = 1 << iota
	FlagContainerInherit
	FlagNoPropagate
	FlagInheritOnly
	FlagInherited
)

// Ace: ein Eintrag. Subject ist ein SID-String (siehe sid.go), nicht der Kontoname direkt - das
// haelt die ACL stabil gegenueber Umbenennungen (gleiches Prinzip wie Account.Uid in auth/ids.go).
type Ace struct {
	Type    AceType
	Subject string // SID, z.B. "S-1-5-21-...-10005"
	Rights  Rights
	Flags   AceFlags
	// Mask (0.76.7): die NTFS-Zugriffsmaske genau so, wie Windows sie gesetzt hat - wird unveraendert
	// zurueckgegeben, damit Explorer nach "Uebernehmen" dieselben Haekchen sieht. Rights wird daraus
	// abgeleitet und ist allein fuer die Durchsetzung massgeblich. 0 = nicht gesetzt (alte Eintraege,
	// Ersatz-ACL): Maske dann aus Rights berechnet.
	Mask uint32 `json:",omitempty"`
}

// Acl: Owner/Group sind SID-Strings, Protected unterbindet Vererbung von oben (Explorer: "Include
// inheritable permissions from this object's parent" abgewaehlt).
type Acl struct {
	Owner     string
	Group     string
	Protected bool
	Aces      []Ace
}

// Allowed: first-match-deny-wins, in der gespeicherten Reihenfolge (so arbeitet Windows auch) - siehe
// Konzept Abschnitt 3. want ist eine Bitmaske aus mehreren Rights; sobald ein treffendes Deny
// irgendeines angefragten Bits verbietet, ist die ganze Anfrage abgelehnt. Allow-Treffer streichen
// die jeweils gewaehrten Bits aus want; am Ende muss want vollstaendig auf 0 reduziert sein.
func (a Acl) Allowed(subject string, subjects []string, want Rights) bool {
	for _, ace := range a.Aces {
		if ace.Flags&FlagInheritOnly != 0 {
			continue // gilt nur fuer Unterobjekte (inherit.go), nicht fuer dieses Objekt
		}
		if !subjectMatches(ace.Subject, subject, subjects) {
			continue
		}
		if ace.Type == Deny {
			if want&ace.Rights != 0 {
				return false
			}
			continue
		}
		want &^= ace.Rights
	}
	return want == 0
}

// subjectMatches: ace.Subject ist entweder die SID des Kontos selbst oder die SID einer seiner
// (bereits vollstaendig aufgeloesten, siehe sid.go UserToken) Gruppen.
func subjectMatches(aceSubject, userSID string, groupSIDs []string) bool {
	if aceSubject == userSID {
		return true
	}
	for _, g := range groupSIDs {
		if aceSubject == g {
			return true
		}
	}
	return false
}

// defaultACLFromMode: Ersatz-ACL aus den POSIX-Bits, solange fuer eine Datei noch keine eigene
// Explorer-ACL gespeichert wurde (Konzept Abschnitt 5) - ownerSID/groupSID kommen vom Aufrufer
// (Datei-Owner-Uid/Gid sind auf diesem Server ohnehin immer der Prozessbenutzer, siehe conn.go
// Kommentar zu os.Lstat; "everyoneSID" ist die wohlbekannte Well-Known-SID S-1-1-0).
const everyoneSID = "S-1-1-0"

func defaultACLFromMode(fi os.FileInfo, ownerSID, groupSID string) Acl {
	mode := fi.Mode().Perm()
	acl := Acl{Owner: ownerSID, Group: groupSID}
	var fl AceFlags
	if fi.IsDir() {
		fl = FlagObjectInherit | FlagContainerInherit // 0.77.0: Ordner-Ersatz-ACL vererbbar wie NTFS
	}
	add := func(subject string, bits uint32) {
		var r Rights
		if bits&0o4 != 0 {
			r |= RightRead
		}
		if bits&0o2 != 0 {
			r |= RightWrite | RightWriteAttr | RightDelete
		}
		if r == 0 {
			return
		}
		acl.Aces = append(acl.Aces, Ace{Type: Allow, Subject: subject, Rights: r, Flags: fl})
	}
	add(ownerSID, uint32(mode>>6)&0o7)
	add(groupSID, uint32(mode>>3)&0o7)
	add(everyoneSID, uint32(mode)&0o7)
	// Owner darf ACL/Besitz immer aendern (entspricht WRITE_DAC/WRITE_OWNER fuer den Eigentuemer) -
	// im selben Eintrag wie seine Lese-/Schreibrechte (0.76.7; zwei Eintraege fuer dieselbe SID zeigte
	// Explorer als "Spezielle Berechtigungen" und schrieb sie so zurueck).
	ownerExtra := RightChangeACL | RightTakeOwnership | RightDeleteChild
	for i := range acl.Aces {
		if acl.Aces[i].Subject == ownerSID {
			acl.Aces[i].Rights |= ownerExtra
			return acl
		}
	}
	acl.Aces = append(acl.Aces, Ace{Type: Allow, Subject: ownerSID, Rights: ownerExtra, Flags: fl})
	return acl
}
