package smb

// acljournal.go (0.84.0): Journal fuer die ACL-Datei.
//
// Vorher schrieb jede Aenderungsserie die ganze JSON-Datei neu (Marshal unter dem Mutex, bei 100000 ACLs rund 0,2 s,
// bei 1 Mio. Dateien mit ACL-Eintraegen entsprechend mehr). Jetzt:
//   - <datei> bleibt die Momentaufnahme (Snapshot, mit Pruefsumme und Backups wie bisher),
//   - <datei>.journal enthaelt die Aenderungen seit dieser Momentaufnahme, eine Zeile je Aenderung:
//       <crc32 hex> <json>\n   - erste Zeile: {"j":1,"base":"<sha256 der Momentaufnahme>"}
//       s = Eintrag setzen, x = nur diesen Eintrag entfernen, d = Eintrag samt Unterpfaden entfernen, m = verschieben
//   - Beim Laden: Momentaufnahme lesen (Pruefsumme), Journal darueber abspielen. Gehoert das Journal zu einer
//     aelteren Momentaufnahme (Absturz mitten im Verdichten), ist es darin schon enthalten und wird verworfen.
//     Eine unvollstaendige letzte Zeile (Strom weg mitten im Schreiben) wird ignoriert; eine beschaedigte Zeile
//     mittendrin ist wie eine beschaedigte Datei: fail closed, Backup zurueckspielen.
//   - Verdichten (neue Momentaufnahme, Journal leer): wenn das Journal so gross wie die Momentaufnahme (mindestens
//     aclJournalMin) wird, oder wenn die Momentaufnahme aelter als der Backup-Abstand ist (damit die Backups weiter
//     taeglich entstehen), oder nach einem Schreibfehler.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"path/filepath"
	"time"
)

// aclJournalMin: kleinste Journalgroesse, ab der verdichtet wird (Tests setzen sie kleiner)
var aclJournalMin int64 = 1 << 20

// aclJournalOn: false = jedes Schreiben ist eine volle Momentaufnahme (wie bis 0.83.x; Tests der Backup-Rotation)
var aclJournalOn = true

type jrec struct {
	O string `json:"o"`
	K string `json:"k,omitempty"`
	T string `json:"t,omitempty"`
	A *Acl   `json:"a,omitempty"`
}

type jhead struct {
	J    int    `json:"j"`
	Base string `json:"base"`
}

func jline(v any) []byte {
	js, _ := json.Marshal(v)
	return []byte(fmt.Sprintf("%08x %s\n", crc32.ChecksumIEEE(js), js))
}

// jparse: Zeile ohne Zeilenende pruefen, liefert den JSON-Teil
func jparse(line []byte) ([]byte, bool) {
	if len(line) < 10 || line[8] != ' ' {
		return nil, false
	}
	var crc uint32
	if _, err := fmt.Sscanf(string(line[:8]), "%08x", &crc); err != nil {
		return nil, false
	}
	js := line[9:]
	if crc32.ChecksumIEEE(js) != crc {
		return nil, false
	}
	return js, true
}

func (s *jsonAclStore) jlimit() int64 {
	l := s.snapBytes
	if l < aclJournalMin {
		l = aclJournalMin
	}
	return l
}

// logOp: Aenderung fuer das Journal vormerken (mit s.mu). Wird der Puffer zu gross, genuegt eine neue Momentaufnahme.
func (s *jsonAclStore) logOp(r jrec) {
	if s.forceSnap {
		return
	}
	l := jline(r)
	if int64(len(s.jbuf)+len(l)) > s.jlimit() {
		s.forceSnap, s.jbuf = true, nil
		return
	}
	s.jbuf = append(s.jbuf, l...)
}

func (s *jsonAclStore) logSet(k string, a Acl) { s.logOp(jrec{O: "s", K: k, A: &a}) }

// appendJournal: vorgemerkte Zeilen anhaengen und sichern (nur mit ioMu). Die erste Zeile (Kopf mit der Summe der
// Momentaufnahme) wird beim Anlegen geschrieben; ein liegengebliebenes altes Journal wird dabei ersetzt.
func (s *jsonAclStore) appendJournal(lines []byte, base string, size int64) (int64, error) {
	if len(lines) == 0 {
		return size, nil
	}
	jp := s.path + ".journal"
	flags := os.O_WRONLY | os.O_CREATE
	data := lines
	fresh := size == 0
	if fresh {
		flags |= os.O_TRUNC
		data = append(jline(jhead{J: 1, Base: base}), lines...)
		if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
			return size, err
		}
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(jp, flags, 0o600)
	if err != nil {
		return size, err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return size, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return size, err
	}
	if err := f.Close(); err != nil {
		return size, err
	}
	if fresh {
		if d, err := os.Open(filepath.Dir(s.path)); err == nil {
			_ = d.Sync()
			d.Close()
		}
		return int64(len(data)), nil
	}
	return size + int64(len(data)), nil
}

// loadJournal: nach dem Lesen der Momentaufnahme (mit s.mu; snap/haveSnap = deren Inhalt) das Journal abspielen und
// den Zustand fuer das Schreiben setzen. s.ro: nur pruefen, nichts an den Dateien aendern (Jetzt pruefen).
func (s *jsonAclStore) loadJournal(snap []byte, haveSnap bool, mtime time.Time) error {
	s.jbuf, s.jSize, s.jops, s.jwarn = nil, 0, 0, ""
	s.snapBytes, s.snapTime, s.baseSum = int64(len(snap)), mtime, ""
	if haveSnap {
		s.baseSum = aclSum(snap)
	}
	jp := s.path + ".journal"
	jb, err := os.ReadFile(jp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !haveSnap {
		return fmt.Errorf("acl store %s: journal without snapshot file - restore a backup in Settings > SMB", s.path)
	}
	drop := func() {
		if !s.ro {
			os.Remove(jp)
		}
	}
	off, line, headerOK := 0, 0, false
	for off < len(jb) {
		line++
		nl := bytes.IndexByte(jb[off:], '\n')
		if nl < 0 { // letzte Zeile ohne Zeilenende: Schreiben abgebrochen, die Aenderung gilt nicht
			s.jwarn = fmt.Sprintf("journal: incomplete last line ignored (%d bytes)", len(jb)-off)
			break
		}
		js, ok := jparse(jb[off : off+nl])
		if !ok {
			return fmt.Errorf("acl store %s: journal damaged at line %d - restore a backup in Settings > SMB", s.path, line)
		}
		off += nl + 1
		if !headerOK {
			var h jhead
			if json.Unmarshal(js, &h) != nil || h.J != 1 {
				return fmt.Errorf("acl store %s: journal header unknown - restore a backup in Settings > SMB", s.path)
			}
			if h.Base != s.baseSum { // gehoert zu einer aelteren Momentaufnahme: ist darin schon enthalten
				s.jwarn = "journal belongs to an older snapshot - ignored"
				drop()
				return nil
			}
			headerOK = true
			continue
		}
		var r jrec
		if err := json.Unmarshal(js, &r); err != nil {
			return fmt.Errorf("acl store %s: journal damaged at line %d: %v", s.path, line, err)
		}
		switch r.O {
		case "s":
			if r.A == nil {
				return fmt.Errorf("acl store %s: journal damaged at line %d", s.path, line)
			}
			if _, had := s.m[r.K]; !had {
				s.idxAdd(r.K)
			}
			s.m[r.K] = *r.A
		case "x":
			if _, had := s.m[r.K]; had {
				delete(s.m, r.K)
				s.idxDel(r.K)
			}
		case "d":
			s.delLocked(r.K)
		case "m":
			s.renameLocked(r.K, r.T)
		default:
			return fmt.Errorf("acl store %s: journal damaged at line %d: unknown operation", s.path, line)
		}
		s.jops++
	}
	if !headerOK { // leer oder nur ein abgebrochener Kopf
		drop()
		return nil
	}
	if off < len(jb) && !s.ro {
		if err := os.Truncate(jp, int64(off)); err != nil {
			return err
		}
	}
	if s.jwarn != "" {
		log.Printf("smb: ACL-Datei %s: %s", s.path, s.jwarn)
	}
	s.jSize = int64(off)
	return nil
}
