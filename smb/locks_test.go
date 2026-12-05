package smb

import (
	"encoding/binary"
	"path/filepath"
	"testing"
)

func TestLockTable(t *testing.T) {
	lt := &lockTable{m: map[string][]brl{}}
	a, b := &openFile{}, &openFile{}
	const p = "/x/f"
	if !lt.lock(p, a, 0, 100, true) {
		t.Fatal("erste exklusive Sperre muss gelingen")
	}
	if lt.lock(p, b, 50, 150, false) {
		t.Fatal("geteilte Sperre ueber fremder exklusiver darf nicht gelingen")
	}
	if !lt.lock(p, b, 100, 200, true) {
		t.Fatal("angrenzender Bereich [100,200) ueberlappt nicht")
	}
	if !lt.conflict(p, b, 10, 20, false) || lt.conflict(p, a, 10, 20, true) {
		t.Fatal("Lesen von b in a's exklusiven Bereich muss kollidieren, a selbst nicht")
	}
	if lt.conflict(p, b, 5, 5, true) {
		t.Fatal("Laenge 0 kollidiert nie")
	}
	if lt.unlock(p, b, 0, 100) {
		t.Fatal("fremde Sperre darf nicht entsperrt werden")
	}
	if !lt.unlock(p, a, 0, 100) || lt.conflict(p, b, 10, 20, true) {
		t.Fatal("nach Unlock kein Konflikt mehr")
	}
	// geteilt + geteilt ok, Schreiben in fremden geteilten Bereich kollidiert
	if !lt.lock(p, a, 300, 400, false) || !lt.lock(p, b, 350, 450, false) {
		t.Fatal("zwei geteilte Sperren muessen sich vertragen")
	}
	if lt.conflict(p, b, 300, 310, false) || !lt.conflict(p, b, 300, 310, true) {
		t.Fatal("geteilt: Lesen ok, Schreiben kollidiert")
	}
	lt.releaseOwner(a)
	lt.releaseOwner(b)
	if len(lt.m) != 0 {
		t.Fatalf("releaseOwner hat Reste gelassen: %v", lt.m)
	}
	if lockEnd(^uint64(0)-5, 100) != ^uint64(0) {
		t.Fatal("Ueberlauf am Adressende")
	}
}

func lockReq(id [16]byte, els ...[3]uint64) []byte {
	m := make([]byte, 64+24+24*len(els))
	b := m[64:]
	binary.LittleEndian.PutUint16(b[0:2], 48)
	binary.LittleEndian.PutUint16(b[2:4], uint16(len(els)))
	copy(b[8:24], id[:])
	for i, e := range els {
		x := b[24+24*i:]
		binary.LittleEndian.PutUint64(x[0:8], e[0])
		binary.LittleEndian.PutUint64(x[8:16], e[1])
		binary.LittleEndian.PutUint32(x[16:20], uint32(e[2]))
	}
	return m
}

// TestLockHandlerTwoConns: zwei Verbindungen desselben Servers - Sperre der einen blockiert die andere,
// Freigabe beim Close, alles-oder-nichts bei mehreren Elementen.
func TestLockHandlerTwoConns(t *testing.T) {
	s := &Server{}
	mk := func() (*conn, [16]byte, *openFile) {
		c := newConn(s)
		c.sessions[1] = &session{authenticated: true}
		of := &openFile{path: filepath.FromSlash("/share/f.db")}
		id := c.newFileID()
		c.files[id] = of
		return c, id, of
	}
	c1, id1, of1 := mk()
	c2, id2, _ := mk()
	h := parsedHeader{cmd: cmdLock, sessionID: 1}
	st := func(r []byte) uint32 { return binary.LittleEndian.Uint32(r[8:12]) }

	if s := st(c1.handleLock(lockReq(id1, [3]uint64{0, 10, lockExclusive | lockFailImmediately}), h)); s != statusSuccess {
		t.Fatalf("c1 lock: 0x%08x", s)
	}
	if s := st(c2.handleLock(lockReq(id2, [3]uint64{20, 5, lockExclusive}, [3]uint64{5, 10, lockShared}), h)); s != statusLockNotGranted {
		t.Fatalf("c2 lock: 0x%08x", s)
	}
	if c2.ioConflict(c2.files[id2], 20, 5, true) {
		t.Fatal("alles oder nichts: [20,25) darf nach dem Fehlschlag nicht gesperrt bleiben")
	}
	if !c2.ioConflict(c2.files[id2], 0, 4, false) || c1.ioConflict(of1, 0, 4, true) {
		t.Fatal("Lesen von c2 im exklusiven Bereich von c1 muss kollidieren, c1 selbst nicht")
	}
	if s := st(c2.handleLock(lockReq(id2, [3]uint64{0, 10, lockUnlock}), h)); s != statusRangeNotLocked {
		t.Fatalf("fremdes Unlock: 0x%08x", s)
	}
	closeReq := make([]byte, 64+24)
	binary.LittleEndian.PutUint16(closeReq[64:66], 24)
	copy(closeReq[64+8:64+24], id1[:])
	c1.handleClose(closeReq, parsedHeader{cmd: cmdClose, sessionID: 1})
	if c2.ioConflict(c2.files[id2], 0, 4, true) {
		t.Fatal("Close muss die Sperren des Handles freigeben")
	}
}

func notifyReq(id [16]byte, tree bool, filter, outLen uint32) []byte {
	m := make([]byte, 64+32)
	b := m[64:]
	binary.LittleEndian.PutUint16(b[0:2], 32)
	if tree {
		binary.LittleEndian.PutUint16(b[2:4], notifyWatchTree)
	}
	binary.LittleEndian.PutUint32(b[4:8], outLen)
	copy(b[8:24], id[:])
	binary.LittleEndian.PutUint32(b[24:28], filter)
	return m
}

// parseNotify: FILE_NOTIFY_INFORMATION-Liste aus einer ChangeNotify-Antwort -> "Aktion:Name".
func parseNotify(t *testing.T, r []byte) []string {
	b := r[64:]
	n := binary.LittleEndian.Uint32(b[4:8])
	if n == 0 {
		return nil
	}
	data := r[binary.LittleEndian.Uint16(b[2:4]):][:n]
	var out []string
	for off := 0; ; {
		e := data[off:]
		l := binary.LittleEndian.Uint32(e[8:12])
		out = append(out, string(rune('0'+binary.LittleEndian.Uint32(e[4:8])))+":"+utf16leDecode(e[12:12+l]))
		next := binary.LittleEndian.Uint32(e[0:4])
		if next == 0 {
			break
		}
		off += int(next)
	}
	return out
}

// TestChangeNotifyEntries: Zwischenantwort PENDING, dann asynchrone Antwort mit Einzeleintraegen;
// Pufferung zwischen zwei Anfragen (sofortige Antwort); Umbenennen als Paar; Unterordner nur mit
// WATCH_TREE; Filter; zu kleiner Client-Puffer -> ENUM_DIR; CANCEL; Close -> CLEANUP.
func TestChangeNotifyEntries(t *testing.T) {
	s := &Server{}
	c := newConn(s)
	c.sessions[1] = &session{authenticated: true}
	var got [][]byte
	c.send = func(r []byte) { got = append(got, r) }
	dir := filepath.FromSlash("/share/docs")
	id := c.newFileID()
	c.files[id] = &openFile{path: dir, isDir: true}
	h := parsedHeader{cmd: cmdChangeNotify, sessionID: 1, messageID: 5}
	st := func(r []byte) uint32 { return binary.LittleEndian.Uint32(r[8:12]) }
	all := uint32(filtFileName | filtDirName | filtModify)

	r := c.handleChangeNotify(notifyReq(id, false, all, 4096), h)
	if st(r) != statusPending || binary.LittleEndian.Uint32(r[16:20])&flagsAsync == 0 {
		t.Fatalf("erwartet PENDING mit ASYNC: 0x%08x", st(r))
	}
	s.notifyAdded(filepath.Join(dir, "sub", "x.txt"), false) // Unterordner ohne WATCH_TREE: nichts
	if len(got) != 0 {
		t.Fatal("ohne WATCH_TREE darf der Unterordner nichts ausloesen")
	}
	s.notifyAdded(filepath.Join(dir, "a.txt"), false)
	if len(got) != 1 || st(got[0]) != statusSuccess {
		t.Fatalf("erwartet asynchrone Erfolgsantwort, got %d", len(got))
	}
	if e := parseNotify(t, got[0]); len(e) != 1 || e[0] != "1:a.txt" {
		t.Fatalf("Eintraege: %v", e)
	}
	// keine Anfrage offen: Aenderungen werden gepuffert, die naechste Anfrage antwortet sofort
	s.notifyRenamed(filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"), false)
	s.notifyRemoved(filepath.Join(dir, "b.txt"), false)
	r = c.handleChangeNotify(notifyReq(id, true, all, 4096), h)
	if e := parseNotify(t, r); st(r) != statusSuccess || len(e) != 3 || e[0] != "4:a.txt" || e[1] != "5:b.txt" || e[2] != "2:b.txt" {
		t.Fatalf("gepufferte Antwort: 0x%08x %v", st(r), e)
	}
	// WATCH_TREE + Filter nur Dateinamen: Aenderung (modified) wird nicht gemeldet, Unterordner schon
	r = c.handleChangeNotify(notifyReq(id, true, filtFileName, 4096), h)
	s.notifyModified(filepath.Join(dir, "c.txt"), false)
	s.notifyAdded(filepath.Join(dir, "sub", "deep.txt"), false)
	if len(got) != 2 {
		t.Fatalf("erwartet zweite asynchrone Antwort, got %d", len(got))
	}
	if e := parseNotify(t, got[1]); len(e) != 1 || e[0] != `1:sub\deep.txt` {
		t.Fatalf("Filter/WATCH_TREE: %v", e)
	}
	// Client-Puffer zu klein -> ENUM_DIR
	c.handleChangeNotify(notifyReq(id, false, all, 8), h)
	s.notifyAdded(filepath.Join(dir, "long-name.txt"), false)
	if len(got) != 3 || st(got[2]) != statusNotifyEnumDir {
		t.Fatal("zu kleiner Puffer muss ENUM_DIR liefern")
	}
	// CANCEL ueber die AsyncId
	r = c.handleChangeNotify(notifyReq(id, false, all, 4096), h)
	cancel := make([]byte, 64)
	binary.LittleEndian.PutUint32(cancel[16:20], flagsAsync)
	copy(cancel[32:40], r[32:40])
	c.cancel(cancel)
	if len(got) != 4 || st(got[3]) != statusCancelled {
		t.Fatal("CANCEL ueber AsyncId muss STATUS_CANCELLED liefern")
	}
	// Close des Ordners -> CLEANUP, Beobachtung weg
	c.handleChangeNotify(notifyReq(id, false, all, 4096), h)
	c.notifyCleanup(id)
	if len(got) != 5 || st(got[4]) != statusNotifyCleanup || len(s.hub.watches) != 0 {
		t.Fatal("Close muss mit NOTIFY_CLEANUP antworten und die Beobachtung entfernen")
	}
}
