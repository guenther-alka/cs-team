package smb

// aclscan.go (0.84.0): Auswertung der gespeicherten ACLs (ACL pro Benutzer, verwaiste ACLs). Nur lesend.

import (
	"errors"
	"strconv"
	"strings"
)

var errAclUnknown = errors.New("unknown ACL file")

// AclDump: Kopie aller gespeicherten ACLs einer ACL-Datei (aus dem Speicher des Servers, also einschliesslich noch
// nicht geschriebener Aenderungen) und ob die Schluessel klein geschrieben sind (Freigabe ohne Gross-/Kleinschreibung).
func AclDump(path string) (map[string]Acl, bool, error) {
	aclRegMu.Lock()
	st := aclReg[path]
	aclRegMu.Unlock()
	if st == nil {
		return nil, false, errAclUnknown
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.ensureLoaded(); err != nil {
		return nil, false, err
	}
	out := make(map[string]Acl, len(st.m))
	for k, v := range st.m {
		out[k] = v
	}
	return out, st.fold, nil
}

// RightsText: lesbare Liste der Rechte einer ACE
func RightsText(r Rights) string {
	names := []struct {
		r Rights
		n string
	}{{RightRead, "read"}, {RightWrite, "write"}, {RightDelete, "delete"}, {RightChangeACL, "acl"},
		{RightTakeOwnership, "owner"}, {RightDeleteChild, "delete-child"}, {RightWriteAttr, "attr"}}
	var l []string
	for _, x := range names {
		if r&x.r != 0 {
			l = append(l, x.n)
		}
	}
	if len(l) == 0 {
		return "-"
	}
	return strings.Join(l, ",")
}

// SIDAccount: gehoert die SID zur eigenen Domaene (domainSID-RID), ist es ein Konto (id, group)?
func SIDAccount(domainSID, sid string) (id int, group bool, ok bool) {
	if !strings.HasPrefix(sid, domainSID+"-") {
		return 0, false, false
	}
	rid, err := strconv.Atoi(sid[len(domainSID)+1:])
	if err != nil || rid < 0 {
		return 0, false, false
	}
	id, group = ridToID(rid)
	return id, group, true
}

// SIDOf: SID eines Kontos (user: Uid, sonst Gid)
func SIDOf(domainSID string, id int, group bool) string {
	if group {
		return GroupSID(domainSID, id)
	}
	return UserSID(domainSID, id)
}

// EveryoneSID: Well-Known-SID "Jeder"
const EveryoneSID = everyoneSID

// AclCleanup (0.84.0): ueberfluessige Eintraege einer bekannten ACL-Datei zaehlen (dry) oder entfernen. Die
// wirksamen Rechte aendern sich dadurch nicht; vor dem Entfernen wird der Stand als <datei>.pre-cleanup gesichert.
func AclCleanup(path string, dry bool) (total, redundant int, err error) {
	aclRegMu.Lock()
	st := aclReg[path]
	aclRegMu.Unlock()
	if st == nil {
		return 0, 0, errAclUnknown
	}
	return st.cleanup(dry)
}
