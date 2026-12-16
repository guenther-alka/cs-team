package smb

// notify.go: ChangeNotify (MS-SMB2 2.2.35/2.2.36, 3.3.5.19; Eintraege MS-FSCC 2.7.1
// FILE_NOTIFY_INFORMATION) - Explorer, VS Code, Sync-Werkzeuge und .NET FileSystemWatcher halten je
// beobachtetem Ordner eine ChangeNotify-Anfrage offen.
//
// Ablauf: die erste ChangeNotify auf einem Ordner-Handle legt eine Beobachtung (watch) an, die bis zum
// Close des Handles lebt und Aenderungen puffert (wie Windows - sonst gingen Aenderungen zwischen zwei
// Anfragen verloren). Liegt schon etwas im Puffer, antwortet der Server sofort; sonst mit einer
// Zwischenantwort (STATUS_PENDING, ASYNC-Kopf mit AsyncId) und spaeter mit der eigentlichen Antwort.
// Passt die Liste nicht in den Client-Puffer (OutputBufferLength) oder lief der eigene Puffer ueber:
// STATUS_NOTIFY_ENUM_DIR ohne Eintraege ("Ordner neu einlesen"). Close des Ordners:
// STATUS_NOTIFY_CLEANUP, CANCEL: STATUS_CANCELLED.
//
// Erkannt werden Aenderungen, die ueber diesen SMB-Server laufen (auch von anderen Verbindungen und
// Benutzern): Anlegen, Ueberschreiben, Schreiben (beim Close), Umbenennen, Loeschen, Zeiten/Groesse.
// Aenderungen an der Freigabe auf anderem Weg (WebDAV, direkt im Dateisystem) sieht er nicht - dafuer
// waere ein Dateisystem-Watcher je Plattform noetig (eigener Schritt, bewusst ohne neue Abhaengigkeit).

import (
	"encoding/binary"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	cmdChangeNotify = 0x000F
	flagsAsync      = 0x00000002 // SMB2_FLAGS_ASYNC_COMMAND

	statusPending               uint32 = 0x00000103
	statusNotifyCleanup         uint32 = 0x0000010B
	statusNotifyEnumDir         uint32 = 0x0000010C
	statusCancelled             uint32 = 0xC0000120
	statusInsufficientResources uint32 = 0xC000009A

	notifyWatchTree = 0x0001 // SMB2_WATCH_TREE

	// FILE_NOTIFY_INFORMATION.Action
	actAdded      = 1
	actRemoved    = 2
	actModified   = 3
	actRenamedOld = 4
	actRenamedNew = 5

	// CompletionFilter (MS-SMB2 2.2.35)
	filtFileName = 0x001
	filtDirName  = 0x002
	filtModify   = 0x004 | 0x008 | 0x010 | 0x040 // Attribute, Groesse, letzter Schreibzugriff, Erstellung

	maxWatchesPerConn = 256  // Haertung: ein Client kann nicht beliebig viele Beobachtungen anlegen
	maxQueuedEvents   = 1000 // danach Ueberlauf -> ENUM_DIR
)

type notifyEvent struct {
	action uint32
	path   string // echter Pfad
	isDir  bool
}

type pendingReq struct {
	asyncID uint64
	msgID   uint64
	sessID  uint64
	outLen  uint32
}

// watch: Beobachtung eines offenen Ordner-Handles (lebt bis zu dessen Close).
type watch struct {
	cn       *conn
	fileID   [16]byte
	dir      string // echter Pfad des beobachteten Ordners
	tree     bool   // WATCH_TREE: auch Unterordner
	filter   uint32
	queue    []notifyEvent
	overflow bool
	pending  *pendingReq
}

type notifyHub struct {
	mu      sync.Mutex
	watches []*watch
	next    atomic.Uint64
}

func (s *Server) notifier() *notifyHub {
	s.extOnce.Do(s.initExt)
	return s.hub
}

func (s *Server) initExt() {
	s.hub = &notifyHub{}
	s.locks = &lockTable{m: map[string][]brl{}}
	s.shares = &shareTable{m: map[*openFile]*shareEnt{}}
}

// relTo: Pfad relativ zum beobachteten Ordner, wenn er in dessen Bereich liegt (direkt darin, mit
// WATCH_TREE auch tiefer); Windows-Trenner fuer die Antwort.
func (w *watch) relTo(p string) (string, bool) {
	parent := filepath.Dir(p)
	if parent != w.dir && !(w.tree && strings.HasPrefix(parent, w.dir+string(filepath.Separator))) {
		return "", false
	}
	rel, err := filepath.Rel(w.dir, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return strings.ReplaceAll(rel, "/", `\`), true
}

func (w *watch) wants(e notifyEvent) bool {
	if e.action == actModified {
		return w.filter&filtModify != 0
	}
	if e.isDir {
		return w.filter&filtDirName != 0
	}
	return w.filter&filtFileName != 0
}

type completion struct {
	w      *watch
	p      *pendingReq
	status uint32
	data   []byte
}

// notify: Aenderungen an alle passenden Beobachtungen verteilen; wartende Anfragen werden beantwortet
// (ausserhalb der Sperre verschickt, damit ein langsamer Client keine anderen Verbindungen aufhaelt).
func (s *Server) notify(evs ...notifyEvent) {
	h := s.notifier()
	var done []completion
	h.mu.Lock()
	for _, w := range h.watches {
		hit := false
		for _, e := range evs {
			if _, ok := w.relTo(e.path); !ok || !w.wants(e) {
				continue
			}
			hit = true
			if len(w.queue) >= maxQueuedEvents {
				w.overflow, w.queue = true, nil
			} else if !w.overflow {
				w.queue = append(w.queue, e)
			}
		}
		if hit && w.pending != nil {
			st, data := w.drain(w.pending.outLen)
			done = append(done, completion{w, w.pending, st, data})
			w.pending = nil
		}
	}
	h.mu.Unlock()
	for _, d := range done {
		d.w.cn.completeAsync(d.p, d.status, d.data)
	}
}

// Bequeme Aufrufer fuer conn.go/fileops.go.
func (s *Server) notifyAdded(p string, isDir bool) { s.notify(notifyEvent{actAdded, p, isDir}) }
func (s *Server) notifyRemoved(p string, isDir bool) {
	s.notify(notifyEvent{actRemoved, p, isDir})
}
func (s *Server) notifyModified(p string, isDir bool) {
	s.notify(notifyEvent{actModified, p, isDir})
}

// notifyRenamed: im selben Ordner als Paar RENAMED_OLD/NEW, ueber Ordner hinweg als REMOVED + ADDED.
func (s *Server) notifyRenamed(old, nu string, isDir bool) {
	if filepath.Dir(old) == filepath.Dir(nu) {
		s.notify(notifyEvent{actRenamedOld, old, isDir}, notifyEvent{actRenamedNew, nu, isDir})
		return
	}
	s.notify(notifyEvent{actRemoved, old, isDir}, notifyEvent{actAdded, nu, isDir})
}

// drain: Puffer als FILE_NOTIFY_INFORMATION-Liste (4-Byte-ausgerichtet) und leeren. Zu gross fuer den
// Client-Puffer oder Ueberlauf: ENUM_DIR ohne Daten. Aufruf unter hub.mu.
func (w *watch) drain(outLen uint32) (uint32, []byte) {
	q, over := w.queue, w.overflow
	w.queue, w.overflow = nil, false
	if over {
		return statusNotifyEnumDir, nil
	}
	var out []byte
	last := -1
	for _, e := range q {
		rel, ok := w.relTo(e.path)
		if !ok {
			continue
		}
		name := utf16le(rel)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		if last >= 0 {
			binary.LittleEndian.PutUint32(out[last:last+4], uint32(len(out)-last))
		}
		last = len(out)
		var hdr [12]byte
		binary.LittleEndian.PutUint32(hdr[4:8], e.action)
		binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(name)))
		out = append(out, hdr[:]...)
		out = append(out, name...)
	}
	if len(out) == 0 {
		return statusNotifyEnumDir, nil
	}
	if uint32(len(out)) > outLen {
		return statusNotifyEnumDir, nil
	}
	return statusSuccess, out
}

// completeAsync: abschliessende (asynchrone) Antwort einer wartenden Anfrage.
func (c *conn) completeAsync(p *pendingReq, status uint32, data []byte) {
	resp := append(header(cmdChangeNotify, status, p.msgID, 0, p.sessID), notifyBody(data)...)
	binary.LittleEndian.PutUint32(resp[16:20], binary.LittleEndian.Uint32(resp[16:20])|flagsAsync)
	binary.LittleEndian.PutUint64(resp[32:40], p.asyncID) // ASYNC-Kopf: AsyncId statt Reserved+TreeId
	binary.LittleEndian.PutUint16(resp[14:16], 0)         // Kredite gab es schon mit der Zwischenantwort
	if key := c.signKey(p.sessID); key != nil {
		c.signOut(resp, key)
	}
	if trace {
		log.Printf("smb trace: cmd 0x000f async=%d mid=%d -> status 0x%08x len %d (notify complete)", p.asyncID, p.msgID, status, len(data))
	}
	if c.send != nil {
		c.send(resp)
	}
}

// notifyBody: ChangeNotify-Antwort (StructureSize 9, Daten ab Offset 72).
func notifyBody(data []byte) []byte {
	b := make([]byte, 8, 8+len(data)+1)
	binary.LittleEndian.PutUint16(b[0:2], 9)
	if len(data) > 0 {
		binary.LittleEndian.PutUint16(b[2:4], 64+8)
		binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
		return append(b, data...)
	}
	return append(b, 0)
}

func (c *conn) handleChangeNotify(msg []byte, h parsedHeader) []byte {
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdChangeNotify, statusAccessDenied, h)
	}
	if len(msg) < 64+32 {
		return fail(cmdChangeNotify, statusInvalidParameter, h)
	}
	b := msg[64:]
	var id [16]byte
	copy(id[:], b[8:24])
	of, ok := c.openOfS(id, h.sessionID)
	if !ok {
		return fail(cmdChangeNotify, statusInvalidHandle, h)
	}
	if !of.isDir || of.isPipe {
		return fail(cmdChangeNotify, statusInvalidParameter, h)
	}
	hub := c.s.notifier()
	hub.mu.Lock()
	var w *watch
	n := 0
	for _, x := range hub.watches {
		if x.cn == c {
			n++
			if x.fileID == id {
				w = x
			}
		}
	}
	if w == nil {
		if n >= maxWatchesPerConn {
			hub.mu.Unlock()
			return fail(cmdChangeNotify, statusInsufficientResources, h)
		}
		w = &watch{cn: c, fileID: id, dir: filepath.Clean(of.path)}
		hub.watches = append(hub.watches, w)
	}
	w.tree = binary.LittleEndian.Uint16(b[2:4])&notifyWatchTree != 0
	w.filter = binary.LittleEndian.Uint32(b[24:28])
	outLen := binary.LittleEndian.Uint32(b[4:8])
	if w.pending != nil { // zweite gleichzeitige Anfrage auf demselben Handle: die alte beenden
		old := w.pending
		w.pending = nil
		hub.mu.Unlock()
		c.completeAsync(old, statusCancelled, nil)
		hub.mu.Lock()
	}
	if len(w.queue) > 0 || w.overflow { // gepufferte Aenderungen: sofort antworten
		st, data := w.drain(outLen)
		hub.mu.Unlock()
		return append(header(cmdChangeNotify, st, h.messageID, h.treeID, h.sessionID), notifyBody(data)...)
	}
	p := &pendingReq{asyncID: hub.next.Add(1), msgID: h.messageID, sessID: h.sessionID, outLen: outLen}
	w.pending = p
	hub.mu.Unlock()
	// Zwischenantwort: STATUS_PENDING mit ASYNC-Kopf; wird nicht signiert (MS-SMB2 3.3.4.1.1)
	resp := append(header(cmdChangeNotify, statusPending, h.messageID, 0, h.sessionID), errorBody()...)
	binary.LittleEndian.PutUint32(resp[16:20], binary.LittleEndian.Uint32(resp[16:20])|flagsAsync)
	binary.LittleEndian.PutUint64(resp[32:40], p.asyncID)
	return resp
}

// takePending: wartende Anfragen dieser Verbindung, fuer die match true liefert, herausloesen.
// dropWatch: die Beobachtung gleich mit entfernen (Close des Ordners).
func (c *conn) takePending(match func(*watch, *pendingReq) bool, dropWatch bool) []*pendingReq {
	hub := c.s.notifier()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	var out []*pendingReq
	keep := hub.watches[:0]
	for _, w := range hub.watches {
		hit := w.cn == c && match(w, w.pending)
		if hit && w.pending != nil {
			out = append(out, w.pending)
			w.pending = nil
		}
		if !(hit && dropWatch) {
			keep = append(keep, w)
		}
	}
	for i := len(keep); i < len(hub.watches); i++ {
		hub.watches[i] = nil
	}
	hub.watches = keep
	return out
}

// cancel: CANCEL (MS-SMB2 3.3.5.16) - mit ASYNC-Flag ueber die AsyncId, sonst ueber die MessageId der
// noch wartenden Anfrage. Die Beobachtung bleibt bestehen. CANCEL bekommt selbst nie eine Antwort.
func (c *conn) cancel(msg []byte) {
	if len(msg) < 64 {
		return
	}
	async := binary.LittleEndian.Uint32(msg[16:20])&flagsAsync != 0
	aid := binary.LittleEndian.Uint64(msg[32:40])
	mid := binary.LittleEndian.Uint64(msg[24:32])
	for _, p := range c.takePending(func(_ *watch, p *pendingReq) bool {
		return p != nil && ((async && p.asyncID == aid) || (!async && p.msgID == mid))
	}, false) {
		c.completeAsync(p, statusCancelled, nil)
	}
	c.cancelLockWaiters(async, aid, mid) // wartende Sperren (lockwait.go)
}

// notifyCleanup: Close des beobachteten Ordners beendet Beobachtung und wartende Anfrage.
func (c *conn) notifyCleanup(id [16]byte) {
	for _, p := range c.takePending(func(w *watch, _ *pendingReq) bool { return w.fileID == id }, true) {
		c.completeAsync(p, statusNotifyCleanup, nil)
	}
}

// closeAll: Verbindungsende - alle offenen Handles schliessen, ihre Sperren freigeben und Beobachtungen
// dieser Verbindung ohne Antwort verwerfen (es gibt niemanden mehr, der sie liest).
func (c *conn) closeAll() {
	c.takePending(func(*watch, *pendingReq) bool { return true }, true)
	c.s.notifier()
	c.s.leaseConnGone(c)
	c.s.locks.takeWaiters(func(w *lockWaiter) bool { return w.cn == c }) // ohne Antwort verwerfen
	defer c.s.wakeLocks()                                                // freigegebene Sperren: Wartende anderer Verbindungen
	o := c.own()
	if o.grp.Add(-1) > 0 { // andere Kanaele (multichannel.go) halten die Sitzungen und Handles
		return
	}
	c.s.chUnregConn(o)
	o.mu.Lock()
	files := o.files
	o.files = map[[16]byte]*openFile{}
	o.mu.Unlock()
	for _, of := range files {
		if of.isPipe && of.pipe != nil {
			of.pipe.mdsClose()
		}
		if of.durable && of.f != nil && !of.deleteOnClose { // Verbindung abgerissen: Durable Handle aufheben (durable.go)
			c.s.parkDurable(of)
			continue
		}
		// Verbindung abgerissen (Client-Absturz, Netzausfall, Trennen): wie Close ohne Antwort. Auch "Beim Schliessen
		// loeschen" (Office-/Explorer-Temp-Dateien) wird ausgefuehrt, wie bei einem Windows-Server (0.84.0)
		written, del, aread := of.written.Load(), of.deleteOnClose && of.path != "" && of.relPath != "", of.audRead.Load()
		c.s.dropOpen(of)
		if aread {
			c.auditOf("read", of, "", "", "ok")
		}
		if written {
			c.auditOf("write", of, "", "", "ok")
		}
		if del {
			if _, err := os.Lstat(of.path); err != nil {
				c.auditOf("delete", of, "", "", "ok")
			}
		}
	}
}
