package smb

// Durable Handles v2 (0.80.3, nur Time-Machine-Freigaben, siehe aapl.go tmFileCtxs): Reisst die Verbindung eines
// Macs waehrend eines Backups ab (WLAN, Ruhezustand), bleibt das Datei-Handle bis zum Ablauf der gewaehrten Zeit
// im Server und der Mac kann es mit einem Create-Context DH2C (CreateGuid + alte FileId) auf neuer Verbindung
// wieder uebernehmen (MS-SMB2 3.3.5.9.12). Ohne das bricht Time Machine das Backup bei jedem Abriss ab.
// Das Handle behaelt Freigabemodus und Sperren; nach Ablauf wird es wie bei einem Close freigegeben.

import (
	"encoding/binary"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

type durableEnt struct {
	of    *openFile
	timer *time.Timer
}

type durables struct {
	mu     sync.Mutex
	m      map[[16]byte]*durableEnt // Schluessel: CreateGuid des Clients
	closed bool
}

// dropOpen: ein Handle endgueltig freigeben (wie Close ohne Antwort): Datei, Sperren, Freigabemodus
func (s *Server) dropOpen(of *openFile) {
	if of.f != nil {
		of.raw.close()
		of.f.Close()
	}
	s.notifier() // initialisiert locks
	s.locks.releaseOwner(of)
	s.wakeLocks()
	s.shares.release(of)
	s.leaseRelease(of)
	if of.written.Load() {
		s.notifyModified(of.path, false)
	}
	if of.deleteOnClose && of.path != "" && of.relPath != "" {
		if of.isDir && !of.stream {
			dropDirStreamDir(of.path)
		}
		if os.Remove(of.path) == nil {
			if !of.stream {
				removeStreams(of.path, of.isDir)
			}
			s.notifyRemoved(of.path, of.isDir)
			if b := of.sh.acl(); b != nil {
				_ = b.Delete(of.relPath) // sonst erbt eine neue Datei gleichen Namens die alte ACL
			}
		}
	}
}

// park: Handle einer abgerissenen Verbindung bis zum Ablauf aufheben
func (s *Server) parkDurable(of *openFile) {
	d := &s.dur
	ms := of.durMs
	if ms == 0 || ms > durableMs {
		ms = durableMs
	}
	e := &durableEnt{of: of}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		s.dropOpen(of)
		return
	}
	if d.m == nil {
		d.m = map[[16]byte]*durableEnt{}
	}
	old := d.m[of.createGuid]
	d.m[of.createGuid] = e
	e.timer = time.AfterFunc(time.Duration(ms)*time.Millisecond, func() { s.expireDurable(e) })
	d.mu.Unlock()
	if old != nil { // gleicher CreateGuid zweimal geparkt: das aeltere Handle freigeben
		old.timer.Stop()
		s.dropOpen(old.of)
	}
	if trace {
		log.Printf("smb trace: durable handle parked for %d ms (%s)", ms, of.relPath)
	}
}

func (s *Server) expireDurable(e *durableEnt) {
	d := &s.dur
	d.mu.Lock()
	if cur := d.m[e.of.createGuid]; cur != e {
		d.mu.Unlock() // schon uebernommen
		return
	}
	delete(d.m, e.of.createGuid)
	d.mu.Unlock()
	if trace {
		log.Printf("smb trace: durable handle expired (%s)", e.of.relPath)
	}
	s.dropOpen(e.of)
}

// takeDurable: geparktes Handle zum CreateGuid uebernehmen, wenn ok(of) zustimmt (sonst bleibt es)
func (s *Server) takeDurable(guid [16]byte, ok func(*openFile) bool) *openFile {
	d := &s.dur
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.m[guid]
	if e == nil || !ok(e.of) {
		return nil
	}
	e.timer.Stop()
	delete(d.m, guid)
	return e.of
}

func (s *Server) liveAdd(c *conn) {
	s.liveMu.Lock()
	if s.live == nil {
		s.live = map[*conn]struct{}{}
	}
	s.live[c] = struct{}{}
	s.liveMu.Unlock()
}

func (s *Server) liveDel(c *conn) {
	s.liveMu.Lock()
	delete(s.live, c)
	s.liveMu.Unlock()
}

// stealDurable: der Mac meldet sich oft neu, bevor der Server den toten TCP-Anschluss bemerkt (Windows/Samba nehmen
// das Handle dann ebenfalls von der alten Verbindung): Handle mit passendem CreateGuid von einer anderen
// laufenden Verbindung loesen
func (s *Server) stealDurable(self *conn, guid [16]byte, ok func(*openFile) bool) *openFile {
	s.liveMu.Lock()
	list := make([]*conn, 0, len(s.live))
	for c := range s.live {
		if c != self {
			list = append(list, c)
		}
	}
	s.liveMu.Unlock()
	for _, c := range list {
		st := c.own()
		st.mu.Lock()
		for id, of := range st.files {
			if of.durable && of.createGuid == guid && ok(of) {
				delete(st.files, id)
				st.mu.Unlock()
				return of
			}
		}
		st.mu.Unlock()
	}
	return nil
}

// closeDurables: beim Stoppen des Servers alle geparkten Handles freigeben, danach wird nichts mehr geparkt
func (s *Server) closeDurables() {
	d := &s.dur
	d.mu.Lock()
	d.closed = true
	m := d.m
	d.m = nil
	d.mu.Unlock()
	for _, e := range m {
		e.timer.Stop()
		s.dropOpen(e.of)
	}
}

// reconnectDurable: Create mit DH2C - das Handle des Clients auf dieser Verbindung wieder einsetzen (gleiche
// FileId wie vorher, die Zaehler sind serverweit, siehe newFileID). Nur derselbe Benutzer auf derselben Freigabe.
func (c *conn) reconnectDurable(msg []byte, h parsedHeader, sess *session, t *tree, dc []byte) []byte {
	if len(dc) < 36 || t.sh == nil {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	var guid [16]byte
	copy(guid[:], dc[16:32])
	match := func(of *openFile) bool {
		return of.sess != nil && strings.EqualFold(of.sess.user, sess.user) && of.sh != nil && of.sh.Name == t.sh.Name &&
			strings.HasPrefix(of.path, t.root) && binary.LittleEndian.Uint64(dc[8:16]) == binary.LittleEndian.Uint64(of.id[8:16])
	}
	of := c.s.takeDurable(guid, match)
	if of == nil {
		of = c.s.stealDurable(c, guid, match)
	}
	if of == nil {
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	of.sess, of.sh = sess, t.sh
	c.own().mu.Lock()
	c.own().files[of.id] = of
	c.own().mu.Unlock()
	nfi, err := os.Stat(of.path)
	if err != nil {
		c.own().mu.Lock()
		delete(c.own().files, of.id)
		c.own().mu.Unlock()
		c.s.dropOpen(of)
		return fail(cmdCreate, statusObjectNameNotFound, h)
	}
	if trace {
		log.Printf("smb trace: durable handle reconnected (%s)", of.relPath)
	}
	body := c.macCreateReply(msg, t.root, t.sh, createBodyFI(baseName(of.relPath), nfi, 1, of.id), of)
	return append(header(cmdCreate, statusSuccess, h.messageID, h.treeID, h.sessionID), body...)
}
