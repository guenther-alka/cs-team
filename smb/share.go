package smb

// share.go: Freigabemodi beim Oeffnen (DesiredAccess/ShareAccess, MS-FSA 2.1.5.1.2 "Check
// Sharing Access"), 2026-12-05. Office erkennt "wird gerade von X bearbeitet" daran, dass ein
// zweites Oeffnen mit Schreibzugriff mit STATUS_SHARING_VIOLATION abgelehnt wird - nicht ueber
// Byte-Range-Sperren. Gilt serverweit (alle Verbindungen), nur fuer Dateien, nicht fuer
// Verzeichnisse. Reine Attribut-Zugriffe (READ_ATTRIBUTES, SYNCHRONIZE, READ_CONTROL ...) kollidieren
// nie, wie bei NTFS.

import (
	"runtime"
	"strings"
	"sync"
)

const (
	statusSharingViolation uint32 = 0xC0000043

	shareRead   uint32 = 1
	shareWrite  uint32 = 2
	shareDelete uint32 = 4

	accRead   uint32 = 1 // FILE_READ_DATA | FILE_EXECUTE
	accWrite  uint32 = 2 // FILE_WRITE_DATA | FILE_APPEND_DATA
	accDelete uint32 = 4 // DELETE
)

// accessClass: DesiredAccess auf die drei fuer Freigabemodi relevanten Klassen abbilden.
func accessClass(a uint32) uint32 {
	var r uint32
	if a&(0x10000000|0x02000000) != 0 { // GENERIC_ALL, MAXIMUM_ALLOWED
		return accRead | accWrite | accDelete
	}
	if a&(0x00000001|0x00000020|0x80000000|0x20000000) != 0 { // READ_DATA, EXECUTE, GENERIC_READ/EXECUTE
		r |= accRead
	}
	if a&(0x00000002|0x00000004|0x40000000) != 0 { // WRITE_DATA, APPEND_DATA, GENERIC_WRITE
		r |= accWrite
	}
	if a&0x00010000 != 0 { // DELETE
		r |= accDelete
	}
	return r
}

type shareEnt struct {
	key    string
	access uint32 // accRead|accWrite|accDelete
	share  uint32 // shareRead|shareWrite|shareDelete
}

type shareTable struct {
	mu sync.Mutex
	m  map[*openFile]*shareEnt
}

func shareKey(p string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p) // Wirt ohne Gross/Kleinschreibung
	}
	return p
}

// compatible: kann ein neues Oeffnen (access/share) neben einem bestehenden bestehen?
func compatible(e *shareEnt, access, share uint32) bool {
	if access&accRead != 0 && e.share&shareRead == 0 ||
		access&accWrite != 0 && e.share&shareWrite == 0 ||
		access&accDelete != 0 && e.share&shareDelete == 0 {
		return false
	}
	if e.access&accRead != 0 && share&shareRead == 0 ||
		e.access&accWrite != 0 && share&shareWrite == 0 ||
		e.access&accDelete != 0 && share&shareDelete == 0 {
		return false
	}
	return true
}

// add: Pruefen und Eintragen in einem Schritt (kein Fenster zwischen zwei Verbindungen). Oeffnen
// ohne Daten-/Loeschzugriff kollidiert nie und wird bei spaeteren Pruefungen uebersprungen
// (e.access == 0), wie bei NTFS.
func (t *shareTable) add(owner *openFile, p string, access, share uint32) bool {
	acc := accessClass(access)
	k := shareKey(p)
	t.mu.Lock()
	defer t.mu.Unlock()
	if acc != 0 {
		for _, e := range t.m {
			if e.key == k && e.access != 0 && !compatible(e, acc, share&7) {
				return false
			}
		}
	}
	t.m[owner] = &shareEnt{key: k, access: acc, share: share & 7}
	return true
}

// otherWriters: haelt ein anderes Handle den Pfad mit Schreibzugriff offen? (Lease-Vergabe, leases.go)
func (t *shareTable) otherWriters(owner *openFile, p string) bool {
	k := shareKey(p)
	t.mu.Lock()
	defer t.mu.Unlock()
	for o, e := range t.m {
		if o != owner && e.key == k && e.access&accWrite != 0 {
			return true
		}
	}
	return false
}

func (t *shareTable) release(owner *openFile) {
	t.mu.Lock()
	delete(t.m, owner)
	t.mu.Unlock()
}

// rename: Eintrag folgt dem Handle auf den neuen Pfad.
func (t *shareTable) rename(owner *openFile, p string) {
	t.mu.Lock()
	if e := t.m[owner]; e != nil {
		e.key = shareKey(p)
	}
	t.mu.Unlock()
}
