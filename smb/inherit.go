package smb

// inherit.go (0.77.0): ACL-Vererbung nach NTFS-Vorbild, dynamisch berechnet. Gespeichert werden je
// Objekt nur die eigenen (expliziten) Eintraege, das Protected-Kennzeichen ("Vererbung deaktiviert")
// und Besitzer/Gruppe. Die wirksame ACL eines Objekts ist: eigene Eintraege, danach - solange nicht
// Protected - die vererbbaren Eintraege der wirksamen ACL des Elternordners, als geerbt markiert.
// Damit gilt eine ACL auf einem Ordner sofort fuer alles darunter, auch fuer schon vorhandene und fuer
// neu angelegte Dateien; nichts muss beim Anlegen oder Aendern in Unterobjekte kopiert werden.
// Objekte ohne gespeicherten Eintrag erben vollstaendig (Besitzer/Gruppe vom Elternordner). Die
// Freigabewurzel ohne gespeicherten Eintrag bekommt die Ersatz-ACL aus dem Modus, vererbbar (OI|CI).

import (
	"os"
	"path/filepath"
)

// Well-Known-SIDs ERSTELLER-BESITZER / ERSTELLER-GRUPPE (0.77.2): in vererbten Eintraegen Platzhalter
// fuer Besitzer bzw. Gruppe des erbenden Objekts.
const (
	creatorOwnerSID = "S-1-3-0"
	creatorGroupSID = "S-1-3-1"
)

// inheritAces: was ein Kind (Datei oder Ordner) aus der wirksamen ACL des Elternordners erbt
// (MS-DTYP 2.4.4.1 / Windows-Vererbungsregeln):
//   - Datei: alle Eintraege mit OBJECT_INHERIT, ohne Vererbungsbits
//   - Ordner: CONTAINER_INHERIT -> wirksam, vererbt weiter (ausser NO_PROPAGATE: dann ohne Bits);
//     nur OBJECT_INHERIT -> INHERIT_ONLY|OBJECT_INHERIT (gilt erst fuer Dateien darunter),
//     bei NO_PROPAGATE gar nicht.
//
// ERSTELLER-BESITZER/-GRUPPE (0.77.2) wie Windows: wird der Eintrag am Kind wirksam, steht dort ein
// Eintrag fuer den echten Besitzer (owner) bzw. die Gruppe (group) des Kindes ohne Vererbungsbits;
// vererbt er weiter (Ordner), folgt zusaetzlich der Platzhalter als INHERIT_ONLY. Dynamisch berechnet,
// folgt damit auch einem spaeteren Besitzerwechsel.
func inheritAces(parent []Ace, childIsDir bool, owner, group string) []Ace {
	var out []Ace
	for _, a := range parent {
		f := a.Flags
		oi := f&FlagObjectInherit != 0
		ci := f&FlagContainerInherit != 0
		np := f&FlagNoPropagate != 0
		n := a
		switch {
		case !childIsDir:
			if !oi {
				continue
			}
			n.Flags = FlagInherited
		case ci && np:
			n.Flags = FlagInherited
		case ci:
			n.Flags = f&(FlagObjectInherit|FlagContainerInherit) | FlagInherited
		case oi && !np:
			n.Flags = FlagObjectInherit | FlagInheritOnly | FlagInherited
		default:
			continue
		}
		if n.Flags&FlagInheritOnly == 0 && n.Mask&(genericAll|genericRead|genericWrite|genericExecute) != 0 {
			n.Mask = mapGeneric(n.Mask) // wirksam gewordene GENERIC_*-Eintraege dateispezifisch anzeigen
		}
		if sub := creatorSubject(n.Subject, owner, group); sub != "" && n.Flags&FlagInheritOnly == 0 {
			eff := n
			eff.Subject, eff.Flags = sub, FlagInherited
			out = append(out, eff)
			if n.Flags&(FlagObjectInherit|FlagContainerInherit) == 0 {
				continue
			}
			n = a // Platzhalter mit der Originalmaske weitervererben
			n.Flags = f&(FlagObjectInherit|FlagContainerInherit) | FlagInheritOnly | FlagInherited
		}
		out = append(out, n)
	}
	return out
}

// creatorSubject: echter Besitzer/Gruppe fuer einen ERSTELLER-Platzhalter, sonst "".
func creatorSubject(sid, owner, group string) string {
	switch sid {
	case creatorOwnerSID:
		return owner
	case creatorGroupSID:
		return group
	}
	return ""
}

// explicitAces: nur die eigenen Eintraege (beim Speichern aus Explorer: geerbte verwerfen, die
// berechnet resolveACL ohnehin neu).
func explicitAces(aces []Ace) []Ace {
	out := make([]Ace, 0, len(aces))
	for _, a := range aces {
		if a.Flags&FlagInherited == 0 {
			out = append(out, a)
		}
	}
	return out
}

// resolveACL: wirksame ACL von rel (Backslash- oder Slash-getrennt, "" = Freigabewurzel).
// ownerSID/groupSID sind nur der letzte Ersatz fuer die Wurzel ohne gespeicherten Eintrag.
func resolveACL(b AclBackend, root, rel, ownerSID, groupSID string) (Acl, error) {
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(normACLKey(rel))))
	if err != nil {
		return Acl{}, err
	}
	return resolveACLDir(b, root, rel, ownerSID, groupSID, fi.IsDir())
}

// resolveACLDir: wie resolveACL, aber die Art des Objekts (Ordner/Datei) kommt vom Aufrufer. Der Pfad
// muss unter root nicht mehr existieren: bei einer Vorgaengerversion (prevver.go) kann die Datei oder
// der Ordner inzwischen geloescht sein; die uebergeordneten Ebenen sind immer Ordner.
func resolveACLDir(b AclBackend, root, rel, ownerSID, groupSID string, isDir bool) (Acl, error) {
	stored, has := b.Lookup(rel)
	key := normACLKey(rel)
	if key == "" {
		if has {
			return stored, nil
		}
		fi, err := os.Stat(root)
		if err != nil {
			return Acl{}, err
		}
		return defaultACLFromMode(fi, ownerSID, groupSID), nil
	}
	parent, err := resolveACLDir(b, root, parentKey(key), ownerSID, groupSID, true)
	if err != nil {
		return Acl{}, err
	}
	acl := Acl{Owner: parent.Owner, Group: parent.Group}
	if has {
		acl.Protected = stored.Protected
		acl.Aces = explicitAces(stored.Aces)
		if stored.Owner != "" {
			acl.Owner = stored.Owner
		}
		if stored.Group != "" {
			acl.Group = stored.Group
		}
	}
	if !acl.Protected {
		acl.Aces = append(acl.Aces, inheritAces(parent.Aces, isDir, acl.Owner, acl.Group)...)
	}
	return acl, nil
}

func parentKey(key string) string {
	for i := len(key) - 1; i >= 0; i-- {
		if key[i] == '/' {
			return key[:i]
		}
	}
	return ""
}
