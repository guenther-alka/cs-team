package smb

// locks.go: Byte-Range-Sperren (MS-SMB2 2.2.26, 3.3.5.14) - serverweit ueber alle Verbindungen und
// Benutzer, je Datei (echter Pfad). Wie unter NTFS verbindlich: Read/Write in einen Bereich, den ein
// anderes Handle exklusiv gesperrt hat (Write auch: geteilt gesperrt), liefert
// STATUS_FILE_LOCK_CONFLICT. Office, Datenbanken (Access, SQLite ueber SMB) und Buchhaltungsprogramme
// verlassen sich darauf, wenn mehrere Benutzer dieselbe Datei offen haben.
//
// Eine Sperre, die nicht sofort gewaehrt werden kann, liefert mit FAIL_IMMEDIATELY (Normalfall bei
// Office) oder bei mehreren Elementen STATUS_LOCK_NOT_GRANTED; ein einzelnes Element ohne
// FAIL_IMMEDIATELY wartet asynchron bis zur Freigabe (lockwait.go, 0.77.5). Ein Handle kollidiert nur
// mit Sperren anderer Handles.

import (
	"encoding/binary"
	"sync"
)

const (
	lockShared          = 0x01
	lockExclusive       = 0x02
	lockUnlock          = 0x04
	lockFailImmediately = 0x10

	statusFileLockConflict uint32 = 0xC0000054
	statusLockNotGranted   uint32 = 0xC0000055
	statusRangeNotLocked   uint32 = 0xC000007E

	maxLocksPerRequest = 64
	maxLocksTotal      = 100000 // alle Byte-Range-Sperren des Servers (Speicherschutz)
)

type brl struct {
	owner *openFile
	off   uint64
	end   uint64 // exklusiv; off == end: Laenge 0, kollidiert nie
	excl  bool
}

type lockTable struct {
	mu      sync.Mutex
	m       map[string][]brl
	n       int // Anzahl Sperren in m
	waiters []*lockWaiter // wartende Sperranfragen (lockwait.go)
}

func lockEnd(off, n uint64) uint64 {
	if off+n < off { // Ueberlauf: bis zum Ende des Adressraums
		return ^uint64(0)
	}
	return off + n
}

func (l brl) overlaps(off, end uint64) bool {
	return l.off < l.end && off < end && l.off < end && off < l.end
}

// conflict: kollidiert ein Zugriff von owner auf [off,end) mit einer fremden Sperre?
func (t *lockTable) conflict(path string, owner *openFile, off, end uint64, write bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.m[path] {
		if l.owner != owner && l.overlaps(off, end) && (l.excl || write) {
			return true
		}
	}
	return false
}

func (t *lockTable) lock(path string, owner *openFile, off, end uint64, excl bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lockLocked(path, owner, off, end, excl)
}

func (t *lockTable) unlock(path string, owner *openFile, off, end uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	ls := t.m[path]
	for i, l := range ls {
		if l.owner == owner && l.off == off && l.end == end {
			t.n--
			ls = append(ls[:i], ls[i+1:]...)
			if len(ls) == 0 {
				delete(t.m, path)
			} else {
				t.m[path] = ls
			}
			return true
		}
	}
	return false
}

// releaseOwner: alle Sperren eines Handles freigeben (Close, Verbindungsende). Sucht ueber alle Pfade,
// weil die Datei seit dem Sperren umbenannt worden sein kann.
func (t *lockTable) releaseOwner(owner *openFile) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for path, ls := range t.m {
		keep := ls[:0]
		for _, l := range ls {
			if l.owner != owner {
				keep = append(keep, l)
			} else {
				t.n--
			}
		}
		if len(keep) == 0 {
			delete(t.m, path)
		} else {
			t.m[path] = keep
		}
	}
}

// ioConflict: Read/Write-Pruefung gegen fremde Sperren (handleRead/handleWrite).
func (c *conn) ioConflict(of *openFile, off uint64, n uint32, write bool) bool {
	if n == 0 {
		return false
	}
	c.s.notifier() // initialisiert locks
	return c.s.locks.conflict(of.path, of, off, lockEnd(off, uint64(n)), write)
}

func (c *conn) handleLock(msg []byte, h parsedHeader) []byte {
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdLock, statusAccessDenied, h)
	}
	if len(msg) < 64+24 {
		return fail(cmdLock, statusInvalidParameter, h)
	}
	b := msg[64:]
	var id [16]byte
	copy(id[:], b[8:24])
	of, ok := c.openOfS(id, h.sessionID)
	if !ok || of.isPipe {
		return fail(cmdLock, statusInvalidHandle, h)
	}
	n := int(binary.LittleEndian.Uint16(b[2:4]))
	if n < 1 || n > maxLocksPerRequest || len(b) < 24+24*n {
		return fail(cmdLock, statusInvalidParameter, h)
	}
	c.s.notifier() // initialisiert locks
	t := c.s.locks
	type el struct {
		off, end uint64
		flags    uint32
	}
	els := make([]el, n)
	for i := range els {
		e := b[24+24*i:]
		off := binary.LittleEndian.Uint64(e[0:8])
		els[i] = el{off, lockEnd(off, binary.LittleEndian.Uint64(e[8:16])), binary.LittleEndian.Uint32(e[16:20])}
	}
	if els[0].flags&lockUnlock != 0 {
		for _, e := range els { // Entsperren: alle Elemente muessen UNLOCK sein (MS-SMB2 3.3.5.14)
			if e.flags&lockUnlock == 0 {
				return fail(cmdLock, statusInvalidParameter, h)
			}
			if !t.unlock(of.path, of, e.off, e.end) {
				c.s.wakeLocks() // fruehere Elemente sind schon frei
				return fail(cmdLock, statusRangeNotLocked, h)
			}
		}
		c.s.wakeLocks()
		return append(header(cmdLock, statusSuccess, h.messageID, h.treeID, h.sessionID), smallBody()...)
	}
	for i, e := range els {
		excl := e.flags&lockExclusive != 0
		if e.flags&lockUnlock != 0 || excl == (e.flags&lockShared != 0) {
			for _, r := range els[:i] { // genau eins von SHARED/EXCLUSIVE, kein UNLOCK gemischt
				t.unlock(of.path, of, r.off, r.end)
			}
			return fail(cmdLock, statusInvalidParameter, h)
		}
		if n == 1 && e.flags&lockFailImmediately == 0 { // einzelnes Element ohne FAIL_IMMEDIATELY: warten
			p := &pendingReq{asyncID: c.s.notifier().next.Add(1), msgID: h.messageID, sessID: h.sessionID}
			granted, queued := t.lockOrWait(&lockWaiter{cn: c, owner: of, path: of.path, off: e.off, end: e.end, excl: excl, p: p})
			if granted {
				break
			}
			if !queued {
				return fail(cmdLock, statusInsufficientResources, h)
			}
			return pendingResp(cmdLock, h, p.asyncID)
		}
		if !t.lock(of.path, of, e.off, e.end, excl) {
			for _, r := range els[:i] { // alles oder nichts
				t.unlock(of.path, of, r.off, r.end)
			}
			return fail(cmdLock, statusLockNotGranted, h)
		}
	}
	return append(header(cmdLock, statusSuccess, h.messageID, h.treeID, h.sessionID), smallBody()...)
}
