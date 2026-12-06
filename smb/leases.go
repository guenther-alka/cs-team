package smb

// Lease-Break (0.80.4, nur Time-Machine-Freigaben, siehe aapl.go tmFileCtxs): Ein Lease (RqLs) erlaubt dem
// Client, Daten zu puffern. Oeffnet ein anderer Client (anderer Lease-Schluessel) dieselbe Datei, muss der
// Server dem Halter vorher einen Lease Break melden (MS-SMB2 3.3.4.7), auf dessen Bestaetigung (Acknowledgment,
// 3.3.5.22.2) warten - hoechstens leaseBreakWait - und erst dann den neuen Zugriff zulassen.
// Gebrochen wird immer auf NONE. Der eigene Client (gleicher Schluessel) loest keinen Bruch aus.

import (
	"encoding/binary"
	"log"
	"sync"
	"time"
)

const (
	cmdOplockBreak = 0x0012
	leaseWrite     = 2
)

var leaseBreakWait = 35 * time.Second

type leaseEnt struct {
	key   [16]byte
	cn    *conn // nil: Verbindung weg (Handle evtl. durable geparkt)
	path  string
	state uint32
	epoch uint16
	ack   chan struct{} // gesetzt, solange ein Bruch auf Bestaetigung wartet
	opens int
}

type leaseTab struct {
	mu sync.Mutex
	m  map[string][]*leaseEnt // Schluessel: Dateipfad
}

// leaseGrant: den beim Create gewaehrten Lease (of.leaseKey/of.leaseState) eintragen
func (s *Server) leaseGrant(cn *conn, of *openFile) {
	if of == nil || of.path == "" || of.isDir {
		return
	}
	t := &s.leases
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string][]*leaseEnt{}
	}
	for _, e := range t.m[of.path] {
		if e.key == of.leaseKey {
			e.cn, e.state = cn, of.leaseState
			if !of.hasLease {
				e.opens++
				of.hasLease = true
			}
			return
		}
	}
	t.m[of.path] = append(t.m[of.path], &leaseEnt{key: of.leaseKey, cn: cn, path: of.path, state: of.leaseState, epoch: 1, opens: 1})
	of.hasLease = true
}

// leaseRelease: Handle geschlossen - ohne weitere Handles des Schluessels faellt der Lease weg
func (s *Server) leaseRelease(of *openFile) {
	if of == nil || !of.hasLease {
		return
	}
	t := &s.leases
	t.mu.Lock()
	defer t.mu.Unlock()
	of.hasLease = false
	list := t.m[of.path]
	for i, e := range list {
		if e.key != of.leaseKey {
			continue
		}
		if e.opens--; e.opens <= 0 {
			if e.ack != nil {
				close(e.ack)
				e.ack = nil
			}
			list = append(list[:i:i], list[i+1:]...)
			if len(list) == 0 {
				delete(t.m, of.path)
			} else {
				t.m[of.path] = list
			}
		}
		return
	}
}

// leaseConnGone: Verbindung beendet - ihre Leases sind verloren, wartende Brueche gelten als beantwortet
func (s *Server) leaseConnGone(cn *conn) {
	t := &s.leases
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, list := range t.m {
		for _, e := range list {
			if e.cn != cn {
				continue
			}
			e.cn, e.state = nil, 0
			if e.ack != nil {
				close(e.ack)
				e.ack = nil
			}
		}
	}
}

func leaseBreakMsg(e *leaseEnt, needAck bool) []byte {
	b := make([]byte, 44)
	binary.LittleEndian.PutUint16(b[0:2], 44)
	binary.LittleEndian.PutUint16(b[2:4], e.epoch)
	if needAck {
		binary.LittleEndian.PutUint32(b[4:8], 1) // SMB2_NOTIFY_BREAK_LEASE_FLAG_ACK_REQUIRED
	}
	copy(b[8:24], e.key[:])
	binary.LittleEndian.PutUint32(b[24:28], e.state)
	// b[28:32] NewLeaseState = NONE, Rest 0
	resp := append(header(cmdOplockBreak, statusSuccess, 0xFFFFFFFFFFFFFFFF, 0, 0), b...)
	binary.LittleEndian.PutUint16(resp[14:16], 0) // keine Kredite
	return resp
}

// breakLeases: vor dem Oeffnen von path durch self: fremde Leases auf NONE brechen und auf die Bestaetigung
// warten. Haelt self selbst den Lease, wird nicht gewartet (die Bestaetigung kaeme ueber dieselbe Verbindung,
// die hier blockiert waere).
func (s *Server) breakLeases(self *conn, path string, own [16]byte, hasOwn bool) {
	t := &s.leases
	t.mu.Lock()
	type brk struct {
		e   *leaseEnt
		cn  *conn
		msg []byte
		ch  chan struct{}
	}
	var list []brk
	for _, e := range t.m[path] {
		if e.state == 0 && e.ack == nil {
			continue
		}
		if hasOwn && e.key == own && e.cn == self {
			continue
		}
		if e.ack != nil { // Bruch laeuft schon: nur mitwarten
			if e.cn != self {
				list = append(list, brk{e: e, ch: e.ack})
			}
			continue
		}
		if e.cn == nil {
			e.state = 0
			continue
		}
		need := e.state&(leaseWrite|leaseHandle) != 0
		msg := leaseBreakMsg(e, need)
		e.epoch++
		b := brk{e: e, cn: e.cn, msg: msg}
		if need {
			e.ack = make(chan struct{})
			if e.cn != self {
				b.ch = e.ack
			}
		} else {
			e.state = 0
		}
		list = append(list, b)
	}
	t.mu.Unlock()
	for _, b := range list {
		if b.msg != nil && b.cn.send != nil {
			if trace {
				log.Printf("smb trace: lease break sent (%s)", baseName(path))
			}
			b.cn.send(b.msg)
		}
	}
	var timer *time.Timer
	for _, b := range list {
		if b.ch == nil {
			continue
		}
		if timer == nil {
			timer = time.NewTimer(leaseBreakWait)
			defer timer.Stop()
		}
		select {
		case <-b.ch:
		case <-timer.C:
			t.mu.Lock() // Client antwortet nicht: Lease verwerfen und weitermachen
			b.e.state = 0
			if b.e.ack == b.ch {
				close(b.ch)
				b.e.ack = nil
			}
			t.mu.Unlock()
			timer.Reset(0)
			if trace {
				log.Printf("smb trace: lease break not acknowledged (%s)", baseName(path))
			}
		}
	}
}

// handleOplockBreak: Lease Break Acknowledgment (StructureSize 36); Oplock-Bestaetigungen (24) gibt es nicht,
// weil nur Leases gewaehrt werden
func (c *conn) handleOplockBreak(msg []byte, h parsedHeader) []byte {
	if _, ok := c.authed(h.sessionID); !ok {
		return fail(cmdOplockBreak, statusAccessDenied, h)
	}
	if len(msg) < 64+36 || binary.LittleEndian.Uint16(msg[64:66]) != 36 {
		return fail(cmdOplockBreak, statusInvalidParameter, h)
	}
	var key [16]byte
	copy(key[:], msg[64+8:64+24])
	newState := binary.LittleEndian.Uint32(msg[64+24 : 64+28])
	t := &c.s.leases
	t.mu.Lock()
	var found *leaseEnt
	for _, list := range t.m {
		for _, e := range list {
			if e.key == key && e.cn == c {
				found = e
			}
		}
	}
	if found == nil {
		t.mu.Unlock()
		return fail(cmdOplockBreak, statusObjectNameNotFound, h)
	}
	found.state &= newState // nie hoeher als gewaehrt
	if found.ack != nil {
		close(found.ack)
		found.ack = nil
	}
	t.mu.Unlock()
	body := make([]byte, 36)
	binary.LittleEndian.PutUint16(body[0:2], 36)
	copy(body[8:24], key[:])
	binary.LittleEndian.PutUint32(body[24:28], newState)
	return append(header(cmdOplockBreak, statusSuccess, h.messageID, h.treeID, h.sessionID), body...)
}
