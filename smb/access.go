package smb

// access.go (0.76.9): gespeicherte ACLs beim Dateizugriff durchsetzen, nach NTFS-Vorbild. Beim Create
// wird der angeforderte Zugriff (DesiredAccess) gegen die ACL des Objekts geprueft, beim Anlegen eines
// neuen Objekts das Schreibrecht (FILE_ADD_FILE/ADD_SUBDIRECTORY) auf den Elternordner; die gewaehrten
// Rechte merkt sich das Handle, Read/Write/QueryDirectory/Umbenennen/Loeschen/Groesse aendern pruefen
// dagegen. Vorher wurden ACLs nur angezeigt und beim Rechte-Aendern geprueft.

import (
	"context"
	"os"
	"path/filepath"
)

const (
	accMaximumAllowed uint32 = 0x02000000
	allRights                = RightRead | RightWrite | RightDelete | RightChangeACL | RightTakeOwnership
)

// may: darf dieses Handle das? Handles ohne ACL-Pruefung (Pipes, Server ohne AclBackend, interne
// Tests) duerfen alles.
func (of *openFile) may(r Rights) bool {
	return !of.aclChecked || of.granted&r == r
}

// effectiveRights: alle Rechte, die die ACL diesem Benutzer gewaehrt. Der Besitzer hat wie bei NTFS
// immer implizit WRITE_DAC (READ_CONTROL ist ohnehin nie eingeschraenkt).
func effectiveRights(acl Acl, user string, groups []string) Rights {
	var r Rights
	for _, b := range []Rights{RightRead, RightWrite, RightDelete, RightChangeACL, RightTakeOwnership} {
		if acl.Allowed(user, groups, b) {
			r |= b
		}
	}
	if user != "" && user == acl.Owner {
		r |= RightChangeACL
	}
	return r
}

// aclAt: ACL (gespeichert oder Ersatz aus dem Modus) eines Pfads plus Token des Benutzers.
func (c *conn) aclAt(ctx context.Context, sess *session, p, rel string) (acl Acl, user string, groups []string, ok bool) {
	if c.s.Acl == nil {
		return Acl{}, "", nil, false
	}
	fi, err := os.Stat(p)
	if err != nil {
		return Acl{}, "", nil, false
	}
	user, groups, ok = c.userToken(ctx, sess.user)
	if !ok {
		return Acl{}, "", nil, false
	}
	groupSID := everyoneSID
	if len(groups) > 0 {
		groupSID = groups[0]
	}
	acl, err = c.s.Acl.Get(rel, fi, user, groupSID)
	if err != nil {
		return Acl{}, "", nil, false
	}
	return acl, user, groups, true
}

func parentRel(rel string) string {
	if i := lastIndexByte(rel, '\\'); i >= 0 {
		return rel[:i]
	}
	return ""
}

// createAccess: Zugriffspruefung fuer Create. Liefert die dem Handle gewaehrten Rechte oder
// statusAccessDenied.
func (c *conn) createAccess(sess *session, req createReq, p string, fi os.FileInfo, exists bool) (Rights, bool, uint32) {
	if c.s.Acl == nil {
		return allRights, false, statusSuccess
	}
	ctx := context.Background()
	if !exists {
		pacl, user, groups, ok := c.aclAt(ctx, sess, filepath.Dir(p), parentRel(req.name))
		if !ok || effectiveRights(pacl, user, groups)&RightWrite == 0 {
			return 0, true, statusAccessDenied
		}
		return allRights, true, statusSuccess // neues Objekt: Ersatz-ACL macht den Anleger zum Besitzer
	}
	acl, user, groups, ok := c.aclAt(ctx, sess, p, req.name)
	if !ok {
		return 0, true, statusAccessDenied
	}
	eff := effectiveRights(acl, user, groups)
	if user == acl.Owner {
		// .NET Set-Acl oeffnet auch fuer eine reine DACL-Aenderung mit WRITE_OWNER (0x010E0080). Ein
		// echter Besitzerwechsel wird in handleSetInfo gegen die ACL geprueft - beim Oeffnen darf der
		// Besitzer WRITE_OWNER daher anfordern, sonst sperrt er sich bei "nur Lesen" aus.
		eff |= RightTakeOwnership
	}
	want := maskToRights(req.access)
	if !fi.IsDir() && (req.disposition == 0 || req.disposition == 4 || req.disposition == 5) {
		want |= RightWrite // Ueberschreiben
	}
	if req.delOnClose {
		want |= RightDelete
	}
	if want&^eff != 0 {
		return 0, true, statusAccessDenied
	}
	if req.access&accMaximumAllowed != 0 {
		want |= eff
	}
	return want, true, statusSuccess
}
