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

// inheritAces: was ein Kind (Datei oder Ordner) aus der wirksamen ACL des Elternordners erbt
// (MS-DTYP 2.4.4.1 / Windows-Vererbungsregeln):
//   - Datei: alle Eintraege mit OBJECT_INHERIT, ohne Vererbungsbits
//   - Ordner: CONTAINER_INHERIT -> wirksam, vererbt weiter (ausser NO_PROPAGATE: dann ohne Bits);
//     nur OBJECT_INHERIT -> INHERIT_ONLY|OBJECT_INHERIT (gilt erst fuer Dateien darunter),
//     bei NO_PROPAGATE gar nicht.
func inheritAces(parent []Ace, childIsDir bool) []Ace {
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
		out = append(out, n)
	}
	return out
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
	stored, has := b.Lookup(rel)
	key := normACLKey(rel)
	if key == "" {
		if has {
			return stored, nil
		}
		return defaultACLFromMode(fi, ownerSID, groupSID), nil
	}
	parent, err := resolveACL(b, root, parentKey(key), ownerSID, groupSID)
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
		acl.Aces = append(acl.Aces, inheritAces(parent.Aces, fi.IsDir())...)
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
