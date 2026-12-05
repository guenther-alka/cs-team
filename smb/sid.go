// sid.go (2026-12-05, SMB Schritt 3): SID-Berechnung nach Konzept Abschnitt 2 - "SID = cs-teams
// eigene Uid/Gid, kein zweites Identitaetssystem". Die Domaenen-SID wird genau einmal erzeugt und
// im replizierten Speicher abgelegt (store.Update loest den Start-Wettlauf mehrerer HA-Mitglieder
// ueber das vorhandene ETag/If-None-Match-Verfahren auf), danach liefert jedes Mitglied denselben
// Wert - auch nach einem Failover, ohne jede SID-Umschreibung (anders als osacct's entfernter
// SubstTree-Mechanismus, siehe Konzept Abschnitt 2).
package smb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"cs-team/store"
)

const domainSIDKey = "system/smb-domain-sid.json"

var (
	sidMu    sync.Mutex
	sidCache string
)

// everyoneSID siehe acl.go (Well-Known-SID S-1-1-0, dort schon definiert fuer defaultACLFromMode).

// DomainSID liefert die einmalig erzeugte, replizierte Domaenen-SID.
func DomainSID(ctx context.Context, st store.Store) (string, error) {
	sidMu.Lock()
	cached := sidCache
	sidMu.Unlock()
	if cached != "" {
		return cached, nil
	}

	if b, _, err := st.Get(ctx, domainSIDKey); err == nil && len(b) > 0 {
		return cacheSID(string(b)), nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}

	var result string
	err := store.Update(ctx, st, domainSIDKey, func(cur []byte) ([]byte, error) {
		if len(cur) > 0 {
			result = string(cur)
			return cur, nil
		}
		result = genDomainSID()
		return []byte(result), nil
	})
	if err != nil {
		return "", err
	}
	return cacheSID(result), nil
}

func cacheSID(s string) string {
	sidMu.Lock()
	sidCache = s
	sidMu.Unlock()
	return s
}

func genDomainSID() string {
	var b [12]byte
	rand.Read(b[:])
	r1 := binary.LittleEndian.Uint32(b[0:4])
	r2 := binary.LittleEndian.Uint32(b[4:8])
	r3 := binary.LittleEndian.Uint32(b[8:12])
	return fmt.Sprintf("S-1-5-21-%d-%d-%d", r1, r2, r3)
}

// UserSID/GroupSID: reine Formel, kein idmap, kein winbind (Konzept Abschnitt 2). Uid und Gid kommen
// aus getrennten, beide bei 10000 beginnenden Zaehlern (auth/ids.go); damit eine Gruppen-SID nie wie
// eine Benutzer-SID aussieht, liegen Gruppen-RIDs ab groupRIDBase (0.76.5, nach Explorer-Test: Gruppe
// alluser = Gid 10000 erschien als Benutzer root = Uid 10000). Benutzer-SIDs bleiben unveraendert.
const groupRIDBase = 1000000000

func UserSID(domainSID string, uid int) string { return domainSID + "-" + strconv.Itoa(uid) }
func GroupSID(domainSID string, gid int) string {
	return domainSID + "-" + strconv.Itoa(groupRIDBase+gid)
}

// ridToID: RID -> (Uid oder Gid, ist Gruppe).
func ridToID(rid int) (id int, group bool) {
	if rid >= groupRIDBase {
		return rid - groupRIDBase, true
	}
	return rid, false
}

// userToken: SID des angemeldeten Kontos + SIDs aller seiner aufgeloesten Gruppen (Grundlage fuer
// Acl.Allowed, siehe acl.go). c.s.UserInfo ist der von main.go verdrahtete Haken auf
// auth.Auth.SMBToken (gleiches Einspritz-Muster wie c.s.NTHashOf).
func (c *conn) userToken(ctx context.Context, name string) (userSID string, groupSIDs []string, ok bool) {
	if c.s.UserInfo == nil {
		return "", nil, false
	}
	uid, gids, ok := c.s.UserInfo(ctx, name)
	if !ok {
		return "", nil, false
	}
	domainSID, err := DomainSID(ctx, c.s.Store)
	if err != nil {
		return "", nil, false
	}
	groupSIDs = make([]string, len(gids), len(gids)+1)
	for i, g := range gids {
		groupSIDs[i] = GroupSID(domainSID, g)
	}
	// Jeder (S-1-1-0) gehoert zu jedem Token (0.76.9) - sonst greifen "Jeder"-Eintraege nie, weder
	// Allow noch Deny. Am Ende, damit groupSIDs[0] (Ersatz-Gruppe, aclOf) die erste echte Gruppe bleibt.
	groupSIDs = append(groupSIDs, everyoneSID)
	return UserSID(domainSID, uid), groupSIDs, true
}

// --- MS-DTYP SID-Binaerformat (2.4.2): Revision(1) SubAuthorityCount(1)
// IdentifierAuthority(6 Byte big-endian) SubAuthority[](uint32 little-endian je Eintrag) ---

// encodeSID wandelt eine SID-Zeichenkette ("S-1-5-21-r1-r2-r3-uid" oder "S-1-1-0") in das
// MS-DTYP-Binaerformat um.
func encodeSID(sid string) ([]byte, error) {
	parts := strings.Split(sid, "-")
	if len(parts) < 3 || parts[0] != "S" {
		return nil, fmt.Errorf("bad SID %q", sid)
	}
	rev, err := strconv.ParseUint(parts[1], 10, 8)
	if err != nil {
		return nil, err
	}
	auth, err := strconv.ParseUint(parts[2], 10, 48)
	if err != nil {
		return nil, err
	}
	subs := parts[3:]
	out := make([]byte, 8+4*len(subs))
	out[0] = byte(rev)
	out[1] = byte(len(subs))
	for i := 0; i < 6; i++ { // IdentifierAuthority: 48 Bit big-endian in 6 Byte
		out[2+i] = byte(auth >> uint(8*(5-i)))
	}
	for i, s := range subs {
		v, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return nil, err
		}
		binary.LittleEndian.PutUint32(out[8+4*i:], uint32(v))
	}
	return out, nil
}

// decodeSID liest eine SID aus dem MS-DTYP-Binaerformat und gibt zusaetzlich die verbrauchte
// Laenge zurueck (fuer den Aufrufer, der mehrere SIDs hintereinander aus einem groesseren Puffer
// liest, siehe sd.go).
func decodeSID(b []byte) (sid string, n int, err error) {
	if len(b) < 8 {
		return "", 0, fmt.Errorf("SID buffer too short: %d", len(b))
	}
	rev := b[0]
	count := int(b[1])
	var auth uint64
	for i := 0; i < 6; i++ {
		auth = auth<<8 | uint64(b[2+i])
	}
	n = 8 + 4*count
	if len(b) < n {
		return "", 0, fmt.Errorf("SID buffer too short for %d sub-authorities", count)
	}
	s := fmt.Sprintf("S-%d-%d", rev, auth)
	for i := 0; i < count; i++ {
		s += "-" + strconv.FormatUint(uint64(binary.LittleEndian.Uint32(b[8+4*i:])), 10)
	}
	return s, n, nil
}
