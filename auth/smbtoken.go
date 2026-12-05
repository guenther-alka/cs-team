package auth

import (
	"context"
	"strings"
)

// SMBToken (2026-12-05, SMB Mode=internal): liefert die Uid des Kontos und die Gid aller
// aufgeloesten Gruppen (effGroups, siehe groups.go) - Grundlage fuer die SID-Berechnung in
// smb/sid.go (siehe csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 2: "SID = cs-teams
// eigene Uid/Gid"). Unbekannte/gesperrte Konten liefern ok=false.
func (a *Auth) SMBToken(ctx context.Context, name string) (uid int, gids []int, ok bool) {
	u, ok := a.get(ctx, name)
	if !ok || u.Disabled {
		return 0, nil, false
	}
	a.mu.Lock()
	groups := a.groups
	a.mu.Unlock()
	for _, gname := range effGroups(u) {
		if g, ok2 := groups[gname]; ok2 {
			gids = append(gids, g.Gid)
		}
	}
	return u.Uid, gids, true
}

// SMBLookupName (2026-12-05, SMB Schritt 4 - LSARPC-Stub, siehe smb/lsarpc.go LsarLookupNames):
// loest einen Konto- oder Gruppennamen in seine numerische Kennung auf. Kontonamen haben Vorrang vor
// Gruppennamen (bei einem - in der Praxis sehr seltenen - Namensgleichstand zwischen einem Konto und
// einer Gruppe gewinnt das Konto). Gross-/Kleinschreibung wird bei Gruppen ignoriert (Gruppennamen
// sind frei waehlbar, anders als Kontonamen - siehe validName), bei Konten nicht noetig (ohnehin klein).
func (a *Auth) SMBLookupName(ctx context.Context, name string) (id int, isGroup bool, ok bool) {
	if u, ok := a.get(ctx, strings.ToLower(name)); ok && !u.Disabled {
		return u.Uid, false, true
	}
	a.refresh(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	for gname, g := range a.groups {
		if strings.EqualFold(gname, name) {
			return g.Gid, true, true
		}
	}
	return 0, false, false
}

// SMBLookupID: Umkehrung von SMBLookupName - numerische Kennung -> Name. Uid und Gid kommen aus
// getrennten, aber beide bei 10000 beginnenden Zaehlern (ids.go) und koennen deshalb denselben Wert
// tragen; ein Konto wird hier bevorzugt gemeldet (siehe SMBLookupName-Kommentar zum gleichen
// Namensgleichstand-Fall). Bekannte Einschraenkung (CHANGELOG 2026-12-05): bei einer echten Uid/Gid-
// Kollision kann LsarLookupSids daher in seltenen Faellen die Gruppe statt des Kontos melden.
func (a *Auth) SMBLookupID(ctx context.Context, id int) (name string, isGroup bool, ok bool) {
	a.refresh(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	for uname, u := range a.users {
		if u.Uid == id && !u.Disabled {
			return uname, false, true
		}
	}
	for gname, g := range a.groups {
		if g.Gid == id {
			return gname, true, true
		}
	}
	return "", false, false
}
