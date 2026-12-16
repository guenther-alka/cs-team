package smb

// lockwait.go: wartende Byte-Range-Sperren (MS-SMB2 3.3.5.14.2), 0.77.4/0.77.5. Eine Sperranfrage mit
// genau einem Element ohne SMB2_LOCKFLAG_FAIL_IMMEDIATELY, die gerade nicht gewaehrt werden kann, wartet:
// Zwischenantwort STATUS_PENDING mit ASYNC-Kopf (wie ChangeNotify), die Anfrage kommt in die Warteliste
// der Sperrtabelle und wird gewaehrt, sobald fremde Sperren frei werden (Unlock, Close, Verbindungsende).
// CANCEL und Close des wartenden Handles beenden sie mit STATUS_CANCELLED, das Verbindungsende verwirft
// sie ohne Antwort. Mehrere Elemente warten nicht (LOCK_NOT_GRANTED wie bisher). Access und andere
// Datenbanken sperren so ohne Dauerschleife aus Wiederholungen.

import (
	"encoding/binary"
	"log"
)

const maxLockWaitersPerConn = 64 // Haertung: ein Client kann nicht beliebig viele Warteeintraege anlegen

type lockWaiter struct {
	cn    *conn
	owner *openFile
	path  string
	off   uint64
	end   uint64
	excl  bool
	p     *pendingReq
}

// lockLocked: wie lock, Aufrufer haelt t.mu.
func (t *lockTable) lockLocked(path string, owner *openFile, off, end uint64, excl bool) bool {
	for _, l := range t.m[path] {
		if l.owner != owner && l.overlaps(off, end) && (l.excl || excl) {
			return false
		}
	}
	if t.n >= maxLocksTotal {
		return false
	}
	t.m[path] = append(t.m[path], brl{owner: owner, off: off, end: end, excl: excl})
	t.n++
	return true
}

// lockOrWait: sperren oder - atomar, damit keine Freigabe dazwischen verloren geht - in die Warteliste.
func (t *lockTable) lockOrWait(w *lockWaiter) (granted, queued bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lockLocked(w.path, w.owner, w.off, w.end, w.excl) {
		return true, false
	}
	n := 0
	for _, x := range t.waiters {
		if x.cn == w.cn {
			n++
		}
	}
	if n >= maxLockWaitersPerConn {
		return false, false
	}
	t.waiters = append(t.waiters, w)
	return false, true
}

// wake: wartende Sperren gewaehren, die jetzt frei sind (in Reihenfolge des Eintreffens).
func (t *lockTable) wake() []*lockWaiter {
	t.mu.Lock()
	defer t.mu.Unlock()
	var done []*lockWaiter
	keep := t.waiters[:0]
	for _, w := range t.waiters {
		if t.lockLocked(w.path, w.owner, w.off, w.end, w.excl) {
			done = append(done, w)
		} else {
			keep = append(keep, w)
		}
	}
	for i := len(keep); i < len(t.waiters); i++ {
		t.waiters[i] = nil
	}
	t.waiters = keep
	return done
}

// takeWaiters: wartende Sperren, fuer die match true liefert, herausloesen.
func (t *lockTable) takeWaiters(match func(*lockWaiter) bool) []*lockWaiter {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []*lockWaiter
	keep := t.waiters[:0]
	for _, w := range t.waiters {
		if match(w) {
			out = append(out, w)
		} else {
			keep = append(keep, w)
		}
	}
	for i := len(keep); i < len(t.waiters); i++ {
		t.waiters[i] = nil
	}
	t.waiters = keep
	return out
}

// wakeLocks: nach jeder Freigabe aufrufen (Unlock, Close, Verbindungsende) - gewaehrt Wartende und
// schickt ihre abschliessende Antwort.
func (s *Server) wakeLocks() {
	for _, w := range s.locks.wake() {
		w.cn.sendAsyncFinal(cmdLock, w.p, statusSuccess, smallBody())
	}
}

// cancelLockWaiters: CANCEL ueber AsyncId bzw. MessageId beendet die passende wartende Sperre.
func (c *conn) cancelLockWaiters(async bool, aid, mid uint64) {
	for _, w := range c.s.locks.takeWaiters(func(w *lockWaiter) bool {
		return w.cn == c && ((async && w.p.asyncID == aid) || (!async && w.p.msgID == mid))
	}) {
		c.sendAsyncFinal(cmdLock, w.p, statusCancelled, nil)
	}
}

// cancelLockWaitersOf: Close des wartenden Handles beendet seine wartenden Sperren.
func (c *conn) cancelLockWaitersOf(of *openFile) {
	for _, w := range c.s.locks.takeWaiters(func(w *lockWaiter) bool { return w.owner == of }) {
		c.sendAsyncFinal(cmdLock, w.p, statusCancelled, nil)
	}
}

// sendAsyncFinal: abschliessende Antwort einer asynchron wartenden Anfrage (ASYNC-Kopf, signiert,
// keine neuen Kredite). body nil: Fehlerrumpf.
func (c *conn) sendAsyncFinal(cmd uint16, p *pendingReq, status uint32, body []byte) {
	if body == nil {
		body = errorBody()
	}
	resp := append(header(cmd, status, p.msgID, 0, p.sessID), body...)
	binary.LittleEndian.PutUint32(resp[16:20], binary.LittleEndian.Uint32(resp[16:20])|flagsAsync)
	binary.LittleEndian.PutUint64(resp[32:40], p.asyncID)
	binary.LittleEndian.PutUint16(resp[14:16], 0)
	if key := c.signKey(p.sessID); key != nil {
		c.signOut(resp, key)
	}
	if trace {
		log.Printf("smb trace: cmd 0x%04x async=%d mid=%d -> status 0x%08x (async complete)", cmd, p.asyncID, p.msgID, status)
	}
	if c.send != nil {
		c.send(resp)
	}
}

// pendingResp: Zwischenantwort STATUS_PENDING mit ASYNC-Kopf, unsigniert (MS-SMB2 3.3.4.1.1).
func pendingResp(cmd uint16, h parsedHeader, asyncID uint64) []byte {
	resp := append(header(cmd, statusPending, h.messageID, 0, h.sessionID), errorBody()...)
	binary.LittleEndian.PutUint32(resp[16:20], binary.LittleEndian.Uint32(resp[16:20])|flagsAsync)
	binary.LittleEndian.PutUint64(resp[32:40], asyncID)
	return resp
}
