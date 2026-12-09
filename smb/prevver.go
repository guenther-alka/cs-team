package smb

// prevver.go: Vorgaengerversionen (Previous Versions), 0.84.0. Windows-Explorer fragt die Snapshots einer Freigabe mit
// FSCTL_SRV_ENUMERATE_SNAPSHOTS ab (MS-SMB2 2.2.32.2, MS-FSCC 2.3.x) und oeffnet eine alte Version, indem er dem Pfad
// eine Zeitmarke "@GMT-JJJJ.MM.TT-HH.MM.SS" (UTC) voranstellt. Beides wird auf die ZFS-Snapshots abgebildet:
//   <Dataset>/.zfs/snapshot/<Name>/<Pfad der Freigabe im Dataset>/<Rest>
// Nur lesend und nur bei Freigaben mit eingeschalteten Snapshots (Share.Snaps, wie der Ordner .zfs; bei aus ZFS
// uebernommenen Freigaben Vorgabe an). Die Zeitmarke eines
// Snapshots ist die Aenderungszeit seines Ordners unter .zfs/snapshot (bei ZFS = Erstellzeit). Rechte: es gelten die
// aktuellen ACLs der Freigabe fuer den Pfad (die ACL-Datei wird nicht versioniert).

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	fsctlEnumSnapshots uint32 = 0x00144064
	gmtPrefix                 = "@GMT-"
	gmtLayout                 = "2006.01.02-15.04.05"
	// Zugriffsrechte, die auf einer alten Version nie gewaehrt werden (schreiben, loeschen, Rechte aendern)
	snapDenyMask uint32 = 0x2 | 0x4 | 0x10 | 0x40 | 0x10000 | 0x40000 | 0x80000 | 0x40000000 | 0x10000000
)

type snapInfo struct {
	name string
	t    time.Time // UTC, auf Sekunden gerundet
}

// snapBase: Dataset-Wurzel oberhalb von root (Ordner mit .zfs/snapshot) und der Pfad von root darin.
func snapBase(root string) (base, sub string, ok bool) {
	root = filepath.Clean(root)
	p := root
	for i := 0; i < 32; i++ {
		if fi, err := os.Stat(filepath.Join(p, ".zfs", "snapshot")); err == nil && fi.IsDir() {
			rel, err := filepath.Rel(p, root)
			if err != nil {
				return "", "", false
			}
			if rel == "." {
				rel = ""
			}
			return p, rel, true
		}
		up := filepath.Dir(p)
		if up == p {
			break
		}
		p = up
	}
	return "", "", false
}

// listSnaps: Snapshots des Datasets, neueste zuerst.
func listSnaps(base string) []snapInfo {
	dir := filepath.Join(base, ".zfs", "snapshot")
	names, err := readDirNames(dir)
	if err != nil {
		return nil
	}
	var l []snapInfo
	for _, n := range names {
		if n == "." || n == ".." {
			continue
		}
		sp := filepath.Join(dir, n)
		fi, err := os.Stat(sp)
		if err != nil || !fi.IsDir() {
			continue
		}
		if y := fi.ModTime().Year(); y < 1990 || y > time.Now().Year()+1 { // OpenZFS on Windows: ein noch nicht eingehaengter Snapshot meldet Unsinn (1601, 1970, 2185)
			os.ReadDir(sp) // Zugriff haengt ihn ein, danach stimmt die Zeit
			if fi2, err := os.Stat(sp); err == nil {
				fi = fi2
			}
		}
		l = append(l, snapInfo{name: n, t: fi.ModTime().UTC().Truncate(time.Second)})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].t.After(l[j].t) })
	return l
}

func gmtToken(t time.Time) string { return gmtPrefix + t.UTC().Format(gmtLayout) }

// parseGMT: "@GMT-2026.12.09.." -> Zeit (UTC)
func parseGMT(seg string) (time.Time, bool) {
	if len(seg) != len(gmtPrefix)+len(gmtLayout) || !strings.EqualFold(seg[:len(gmtPrefix)], gmtPrefix) {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(gmtLayout, seg[len(gmtPrefix):], time.UTC)
	return t, err == nil
}

// splitGMT: sucht die Zeitmarke in einem SMB-Pfad (an beliebiger Stelle, wie Samba) und liefert den Pfad ohne sie.
func splitGMT(rel string) (time.Time, string, bool) {
	if !strings.Contains(rel, gmtPrefix) && !strings.Contains(strings.ToLower(rel), strings.ToLower(gmtPrefix)) {
		return time.Time{}, rel, false
	}
	segs := strings.Split(rel, `\`)
	for i, s := range segs {
		if t, ok := parseGMT(s); ok {
			rest := append(append([]string{}, segs[:i]...), segs[i+1:]...)
			return t, strings.Join(rest, `\`), true
		}
	}
	return time.Time{}, rel, false
}

// twrpTime: SMB2_CREATE_TIMEWARP_TOKEN (MS-SMB2 2.2.13.2.7): 8 Byte FILETIME (100 ns seit 1601, UTC) -> Zeit.
func twrpTime(d []byte) (time.Time, bool) {
	if len(d) < 8 {
		return time.Time{}, false
	}
	ft := binary.LittleEndian.Uint64(d[:8])
	if ft == 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(ft/10_000_000)-11644473600, 0).UTC(), true
}

// snapFilePath: echter Pfad der Datei rest (ohne Zeitmarke) im Snapshot mit der Zeit tm. ok=false: kein solcher Snapshot
// oder ungueltiger Pfad.
func snapFilePath(root string, tm time.Time, rest string) (string, bool) {
	base, sub, ok := snapBase(root)
	if !ok {
		return "", false
	}
	tm = tm.UTC().Truncate(time.Second)
	for _, s := range listSnaps(base) {
		if s.t.Equal(tm) {
			mnt := filepath.Join(base, ".zfs", "snapshot", s.name)
			os.ReadDir(mnt) // OpenZFS on Windows: Zugriff haengt den Snapshot ein; vorher meldet Stat Unsinn (kein Verzeichnis, Zeit 1601/2185)
			sroot := filepath.Join(mnt, sub)
			return resolvePath(sroot, rest)
		}
	}
	return "", false
}

// handleEnumSnapshots: FSCTL_SRV_ENUMERATE_SNAPSHOTS. Ausgabe: NumberOfSnapShots, NumberOfSnapShotsReturned,
// SnapShotArraySize (je 4 Byte), dann die Zeitmarken als UTF-16, jede mit 0 abgeschlossen, am Ende eine zusaetzliche 0.
// Passt das Feld nicht in MaxOutputResponse, kommt nur der Kopf mit der noetigen Groesse und STATUS_BUFFER_OVERFLOW.
func (c *conn) handleEnumSnapshots(fid [16]byte, maxOut int, h parsedHeader) []byte {
	of, ok := c.openOfS(fid, h.sessionID)
	if !ok || of.isPipe {
		return fail(cmdIoctl, statusInvalidHandle, h)
	}
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdIoctl, statusAccessDenied, h)
	}
	if maxOut < 12 {
		return fail(cmdIoctl, statusBufferTooSmall, h)
	}
	var list []snapInfo
	if of.sh != nil && of.sh.Snaps { // Schalter Snapshots (.zfs) der Freigabe, sonst leere Liste
		if base, _, ok := snapBase(of.sh.Root); ok {
			list = listSnaps(base)
		}
	}
	var u []uint16
	for _, s := range list {
		u = append(u, utf16.Encode([]rune(gmtToken(s.t)))...)
		u = append(u, 0)
	}
	if len(list) > 0 {
		u = append(u, 0)
	}
	size := len(u) * 2
	out := make([]byte, 12)
	binary.LittleEndian.PutUint32(out[0:4], uint32(len(list)))
	binary.LittleEndian.PutUint32(out[8:12], uint32(size))
	st := statusSuccess
	if maxOut <= 16 {
		// erste Abfrage des Windows-Clients (MaxOutputResponse 16): nur Anzahl und noetige Groesse, Status ERFOLG wie bei
		// Samba; mit BUFFER_OVERFLOW fragt der Explorer nicht nach (Trace .203 09.12.26: 210 Snapshots, keine Liste)
	} else if 12+size > maxOut {
		st = statusBufferOverflow // Liste passt nicht: nur der Kopf, NumberOfSnapShotsReturned = 0
	} else {
		binary.LittleEndian.PutUint32(out[4:8], uint32(len(list)))
		for _, w := range u {
			out = append(out, byte(w), byte(w>>8))
		}
	}
	return append(header(cmdIoctl, st, h.messageID, h.treeID, h.sessionID), ioctlBody(fsctlEnumSnapshots, fid, out)...)
}
