package smb

// access.go (0.76.9): gespeicherte ACLs beim Dateizugriff durchsetzen, nach NTFS-Vorbild. Beim Create
// wird der angeforderte Zugriff (DesiredAccess) gegen die ACL des Objekts geprueft, beim Anlegen eines
// neuen Objekts das Schreibrecht (FILE_ADD_FILE/ADD_SUBDIRECTORY) auf den Elternordner; die gewaehrten
// Rechte merkt sich das Handle, Read/Write/QueryDirectory/Umbenennen/Loeschen/Groesse aendern pruefen
// dagegen. Vorher wurden ACLs nur angezeigt und beim Rechte-Aendern geprueft.

import (
	"context"
	"log"
	"os"
	"path/filepath"
)

const (
	accMaximumAllowed uint32 = 0x02000000
	allRights                = RightRead | RightWrite | RightDelete | RightChangeACL | RightTakeOwnership | RightDeleteChild | RightWriteAttr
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
	for _, b := range []Rights{RightRead, RightWrite, RightDelete, RightChangeACL, RightTakeOwnership, RightDeleteChild, RightWriteAttr} {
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
func (c *conn) aclAt(ctx context.Context, sh *Share, sess *session, p, rel string) (acl Acl, user string, groups []string, ok bool) {
	if sh.acl() == nil {
		return Acl{}, "", nil, false
	}
	pfi, err := os.Stat(p)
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
	// p kann ein Pfad in einem Snapshot sein (Vorgaengerversion): die Datei muss live nicht mehr da sein,
	// deshalb Art des Objekts aus p, nicht aus dem Livepfad (sonst "Zugriff verweigert" bei geloeschten Dateien)
	ownerDef, groupDef := user, groupSID
	if c.s.RootOwner != nil {
		if o, g, found := c.s.RootOwner(sh.Root); found {
			ownerDef, groupDef = o, g
		}
	}
	acl, err = resolveACLDir(sh.acl(), sh.Root, rel, ownerDef, groupDef, pfi.IsDir()) // inkl. Vererbung (inherit.go)
	if err != nil {
		return Acl{}, "", nil, false
	}
	return acl, user, groups, true
}

// deleteViaParent: wie NTFS Loeschen/Umbenennen auch mit FILE_DELETE_CHILD am Elternordner (0.77.0).
// Abweichung zur Sicherheit: ein ausdrueckliches Deny "Loeschen" am Objekt gewinnt (NTFS liesse
// DELETE_CHILD auch dann loeschen). acl/user/groups: wirksame ACL des Objekts und Token.
func (c *conn) deleteViaParent(ctx context.Context, sh *Share, sess *session, acl Acl, user string, groups []string, p, rel string) bool {
	if rel == "" || deniesAny(acl, user, groups, RightDelete) {
		return false
	}
	pacl, pu, pg, ok := c.aclAt(ctx, sh, sess, filepath.Dir(p), parentRel(rel))
	return ok && effectiveRights(pacl, pu, pg)&RightDeleteChild != 0
}

// renameAccess (0.77.1): Umbenennen/Verschieben nach dst (newRel) - wie NTFS braucht das
// Schreibrecht (ADD_FILE/ADD_SUBDIRECTORY) am Zielordner, und ein ersetztes vorhandenes Ziel muss
// geloescht werden duerfen (DELETE am Ziel oder DELETE_CHILD an dessen Ordner). DELETE an der Quelle
// prueft der Aufrufer ueber das Handle.
func (c *conn) renameAccess(of *openFile, dst, newRel string, replacing bool) bool {
	if !of.aclChecked || of.sh.acl() == nil {
		return true
	}
	if of.sess == nil {
		return false
	}
	ctx := context.Background()
	pacl, user, groups, ok := c.aclAt(ctx, of.sh, of.sess, filepath.Dir(dst), parentRel(newRel))
	if !ok || effectiveRights(pacl, user, groups)&RightWrite == 0 {
		return false
	}
	if !replacing {
		return true
	}
	tacl, user, groups, ok := c.aclAt(ctx, of.sh, of.sess, dst, newRel)
	if !ok {
		return false
	}
	return effectiveRights(tacl, user, groups)&RightDelete != 0 || c.deleteViaParent(ctx, of.sh, of.sess, tacl, user, groups, dst, newRel)
}

// recordCreator (0.77.2): wie NTFS wird der Anleger Besitzer eines neuen Objekts, seine erste Gruppe
// dessen Gruppe. Gespeichert wird nur, wenn das vom Geerbten (Besitzer/Gruppe des Elternordners)
// abweicht - die ACL-Datei waechst nicht mit jeder Datei des Ordnerbesitzers. Ein alter Eintrag am
// selben Namen (an SMB vorbei geloescht) wird dabei ersetzt.
func (c *conn) recordCreator(sh *Share, sess *session, p, rel string) {
	b := sh.acl()
	if b == nil || sess == nil {
		return
	}
	ctx := context.Background()
	pacl, user, groups, ok := c.aclAt(ctx, sh, sess, filepath.Dir(p), parentRel(rel))
	if !ok {
		return
	}
	group := everyoneSID
	if len(groups) > 0 {
		group = groups[0]
	}
	if _, had := b.Lookup(rel); had {
		_ = b.Delete(rel)
	}
	if user == pacl.Owner && group == pacl.Group {
		return
	}
	if err := b.Set(rel, Acl{Owner: user, Group: group}); err != nil && trace {
		log.Printf("smb trace: Besitzer fuer %q nicht gespeichert: %v", rel, err)
	}
}

// isGlobalAdmin (0.77.3): ist der Benutzer der Sitzung aktiver globaler Admin (globaladmins)? Er
// hat damit die Windows-Sonderrechte "Besitz uebernehmen" und "Besitzer beliebig setzen"
// (SeTakeOwnership/SeRestore), aber kein Lese-/Schreibrecht an fremden Dateien.
func (c *conn) isGlobalAdmin(sess *session) bool {
	return sess != nil && c.s.IsAdmin != nil && c.s.IsAdmin(sess.user)
}

// ownerChangeAllowed (0.77.3): darf user den Besitzer von cur auf newOwner setzen? Wie NTFS: ohne
// Sonderrecht nur mit WRITE_OWNER und nur sich selbst als neuen Besitzer (Besitz uebernehmen, nicht
// verschenken). Ein globaler Admin darf jeden Besitzer setzen, auch ohne Eintrag in der ACL.
func ownerChangeAllowed(cur Acl, newOwner, user string, groups []string, admin bool) bool {
	if newOwner == "" || newOwner == cur.Owner || admin {
		return true
	}
	return newOwner == user && cur.Allowed(user, groups, RightTakeOwnership)
}

// deniesAny: verbietet ein wirksamer Deny-Eintrag diesem Benutzer eines der Rechte?
func deniesAny(acl Acl, user string, groups []string, r Rights) bool {
	for _, a := range acl.Aces {
		if a.Type == Deny && a.Flags&FlagInheritOnly == 0 && a.Rights&r != 0 && subjectMatches(a.Subject, user, groups) {
			return true
		}
	}
	return false
}

func parentRel(rel string) string {
	if i := lastIndexByte(rel, '\\'); i >= 0 {
		return rel[:i]
	}
	return ""
}

// createAccess: Zugriffspruefung fuer Create. Liefert die dem Handle gewaehrten Rechte oder
// statusAccessDenied.
func (c *conn) createAccess(sh *Share, sess *session, req createReq, p string, fi os.FileInfo, exists bool) (Rights, bool, uint32) {
	if c.s != nil && c.s.ReadOnly && (sh == nil || sh.Mode != ShareRead) { // HA secondary: ACL as usual, but reading only
		w := maskToRights(req.access&^accMaximumAllowed) &^ (RightRead | RightDeleteChild)
		if !exists || req.delOnClose || w != 0 || !fi.IsDir() && (req.disposition == 0 || req.disposition == 4 || req.disposition == 5) {
			return 0, true, statusAccessDenied
		}
		r, _, st := c.aclAccess(sh, sess, req, p, fi, exists)
		return r & RightRead, true, st
	}
	return c.aclAccess(sh, sess, req, p, fi, exists)
}

// readOnly: the share or the whole server (HA secondary) allows no writing.
func (c *conn) readOnly(sh *Share) bool {
	return c.s != nil && c.s.ReadOnly || sh != nil && sh.Mode == ShareRead
}

func (c *conn) aclAccess(sh *Share, sess *session, req createReq, p string, fi os.FileInfo, exists bool) (Rights, bool, uint32) {
	if sh != nil && sh.Mode == ShareRead { // nur lesen (shares.go)
		w := maskToRights(req.access&^accMaximumAllowed) &^ (RightRead | RightDeleteChild)
		if !exists || req.delOnClose || w != 0 || !fi.IsDir() && (req.disposition == 0 || req.disposition == 4 || req.disposition == 5) {
			return 0, true, statusAccessDenied
		}
		return RightRead, true, statusSuccess
	}
	if sh.acl() == nil { // root/guest: ohne ACL-Pruefung
		return allRights, false, statusSuccess
	}
	ctx := context.Background()
	if !exists {
		pacl, user, groups, ok := c.aclAt(ctx, sh, sess, filepath.Dir(p), parentRel(req.name))
		if !ok || effectiveRights(pacl, user, groups)&RightWrite == 0 {
			return 0, true, statusAccessDenied
		}
		return allRights, true, statusSuccess // neues Objekt: der Anleger wird Besitzer (recordCreator)
	}
	acl, user, groups, ok := c.aclAt(ctx, sh, sess, p, req.name)
	if !ok {
		return 0, true, statusAccessDenied
	}
	eff := effectiveRights(acl, user, groups)
	if user == acl.Owner || c.isGlobalAdmin(sess) {
		// .NET Set-Acl oeffnet auch fuer eine reine DACL-Aenderung mit WRITE_OWNER (0x010E0080). Ein
		// echter Besitzerwechsel wird in handleSetInfo gegen die ACL geprueft - beim Oeffnen darf der
		// Besitzer WRITE_OWNER daher anfordern, sonst sperrt er sich bei "nur Lesen" aus. Der globale
		// Admin darf WRITE_OWNER immer anfordern (Besitz uebernehmen, 0.77.3).
		eff |= RightTakeOwnership
	}
	want := maskToRights(req.access) &^ RightDeleteChild // DELETE_CHILD gilt am Ordner nur fuer dessen Inhalt
	if !fi.IsDir() && (req.disposition == 0 || req.disposition == 4 || req.disposition == 5) {
		want |= RightWrite // Ueberschreiben
	}
	if req.delOnClose {
		want |= RightDelete
	}
	if want&RightDelete != 0 && eff&RightDelete == 0 && c.deleteViaParent(ctx, sh, sess, acl, user, groups, p, req.name) {
		eff |= RightDelete
	}
	if want&^eff != 0 {
		return 0, true, statusAccessDenied
	}
	if req.access&accMaximumAllowed != 0 {
		want |= eff
	}
	return want, true, statusSuccess
}
