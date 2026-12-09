// aclstore.go (2026-12-05, SMB Schritt 3): Persistenz fuer das Acl-Modell (acl.go). AclBackend ist
// absichtlich eine eigene Schnittstelle (Konzept Abschnitt 12 "AclBackend") - diese Datei liefert nur
// EINE, plattformunabhaengige Default-Implementierung (jsonAclStore), nicht den fuer Schritt 5/9
// vorgesehenen echten xattr-/nativen-ACL-Backend. Bewusste Zwischenstufe, damit QueryInfo/SetInfo
// (conn.go) schon jetzt echt, neustartfest und testbar funktionieren, ohne auf die plattform-eigene
// ACL-API vorzugreifen (illumos/FreeBSD/macOS native NFSv4-ACL, Linux xattr) - das bleibt ein
// spaeterer, eigener Schritt (siehe Konzept Abschnitt 5, "sensible build order" Schritte 5+9).
//
// jsonAclStore speichert bewusst NICHT eine Datei je Objekt (haette als sichtbare Fremddatei in
// jedem Verzeichnis gestoert, QueryDirectory haette sie herausfiltern muessen), sondern eine
// einzige JSON-Datei je Freigabe, ausserhalb des Freigabe-Baums selbst (Server.StateDir), damit sie
// nie in einer Verzeichnisauflistung auftaucht.
package smb

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// AclBackend: wie eine Acl zu einem Pfad gespeichert/gelesen wird - abstrahiert, damit ein
// spaeterer Schritt echte xattr-/native-ACL-Backends einsetzen kann, ohne conn.go anzufassen.
type AclBackend interface {
	// Get liefert die gespeicherte Acl, oder - falls noch keine gespeichert wurde -
	// defaultACLFromMode(fi, ownerSID, groupSID) (Konzept Abschnitt 5).
	Get(relPath string, fi os.FileInfo, ownerSID, groupSID string) (Acl, error)
	// Lookup (0.77.0): nur die gespeicherte Acl (eigene Eintraege), ohne Ersatz - Grundlage der
	// Vererbung (inherit.go).
	Lookup(relPath string) (Acl, bool)
	Set(relPath string, acl Acl) error
	// Delete/Rename (0.76.6): gespeicherte ACL folgt dem Objekt. Ohne das blieb ein Eintrag am
	// alten Namen haengen, und eine spaeter neu angelegte Datei gleichen Namens erbte die Rechte der
	// geloeschten. Bei Verzeichnissen gilt das fuer alle Eintraege darunter.
	Delete(relPath string) error
	Rename(oldRel, newRel string) error
}

// jsonAclStore: eine JSON-Datei je Freigabe (map[relPath]Acl), atomar geschrieben (tmp+rename,
// gleiches Muster wie store/fs.go) - genuegt fuer diese Ausbaustufe, ist aber keine HA-replizierte
// Persistenz (rein host-lokal, wie osacct's host-lokale Dateien) - siehe CHANGELOG-Hinweis dazu.
type jsonAclStore struct {
	path string

	mu     sync.Mutex
	m      map[string]Acl
	loaded bool
	bad    error     // 0.83.4: Datei vorhanden, aber nicht lesbar/parsebar - fail closed, nie mit leerer Map weiterarbeiten
	tried  time.Time // letzter Ladeversuch (bei Fehler hoechstens alle 5 s erneut)
	dirty  bool        // 0.83.5: Aenderungen im Speicher, Datei noch nicht geschrieben (write-behind)
	timer  *time.Timer // geplantes Schreiben (aclFlushDelay nach der ersten Aenderung eines Schubs)
	fold   bool // 0.77.7: Freigabe liegt auf einem Dateisystem ohne Gross-/Kleinschreibung (setFold)

	pre     map[string]int // 0.84.0: je Ordner-Pfad die Zahl der gespeicherten Eintraege darunter (Delete/Rename ohne Durchlauf)
	seq     uint64         // Nummer der letzten Momentaufnahme (mit mu)
	ioMu    sync.Mutex     // 0.84.0: Schreiben der Datei, ohne mu; ein Schreiber zugleich
	written uint64         // Nummer der zuletzt geschriebenen Momentaufnahme (mit ioMu)
}

// setFold (0.77.7): auf einem Dateisystem ohne Gross-/Kleinschreibung (NTFS, APFS, ZFS
// casesensitivity=insensitive) oeffnen "Secret.txt" und "SECRET.TXT" dieselbe Datei - der
// Schluessel muss dann ebenso unabhaengig davon sein, sonst umgeht eine andere Schreibweise einen
// gespeicherten Deny-Eintrag (Befund 05.12.: Deny Lesen auf CaseSec.txt, CASESEC.TXT lesbar).
// Vorhandene Schluessel werden umgerechnet. Aufgerufen von Server.ListenAndServe (caseInsensitiveFS).
func (s *jsonAclStore) setFold(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fold = on
	if s.loaded {
		s.refoldLocked()
	}
}

func (s *jsonAclStore) key(relPath string) string {
	k := normACLKey(relPath)
	if s.fold {
		k = strings.ToLower(k)
	}
	return k
}

// refoldLocked: Schluessel nach s.fold umrechnen; bei Kollision (zwei Schreibweisen desselben
// Objekts, nur aus Zeiten vor 0.77.7 moeglich) gewinnt die alphabetisch kleinere alte Schreibweise.
func (s *jsonAclStore) refoldLocked() {
	if !s.fold {
		return
	}
	src := make([]string, 0, len(s.m))
	for k := range s.m {
		src = append(src, k)
	}
	sort.Strings(src)
	out := make(map[string]Acl, len(s.m))
	for _, k := range src {
		f := strings.ToLower(k)
		if _, dup := out[f]; dup {
			log.Printf("smb: acl store: %q collides with an existing entry when ignoring case - kept the other one", k)
			continue
		}
		out[f] = s.m[k]
	}
	s.m = out
	s.reindex()
}

func newJSONAclStore(path string) *jsonAclStore {
	s := newJSONAclStore0(path)
	aclRegMu.Lock()
	prev := aclReg[path]
	aclReg[path] = s
	aclRegMu.Unlock()
	if prev != nil {
		_ = prev.Flush() // abgeloeste Instanz (Einstellungen neu geladen): nichts verlieren
	}
	return s
}

func newJSONAclStore0(path string) *jsonAclStore {
	return &jsonAclStore{path: path, m: map[string]Acl{}, pre: map[string]int{}}
}

// NewJSONAclStore: exportierter Konstruktor fuer main.go (Mode="internal"-Verdrahtung, Server.Acl).
func NewJSONAclStore(path string) AclBackend {
	return newJSONAclStore(path)
}

func normACLKey(relPath string) string {
	k := strings.ReplaceAll(relPath, `\`, "/")
	return strings.Trim(k, "/")
}

// Grenzen (0.83.4): ein Benutzer mit WRITE_DAC darf die Datei nicht beliebig aufblaehen (jedes Set
// schreibt die ganze Datei), und eine einzelne ACL bleibt in einer vernuenftigen Groesse.
const (
	maxAclEntries = 200000
	maxAcesPerAcl = 1000
)

// ensureLoaded laedt die Datei einmal. Fehlt sie, startet die Map leer. Ist sie vorhanden, aber nicht
// lesbar oder kein gueltiges JSON, bleibt der Fehler stehen (0.83.4): Get/Set/Delete/Rename scheitern, die
// Freigabe startet nicht (Check). Vorher wurde mit leerer Map weitergearbeitet - gespeicherte Deny-Eintraege
// waren weg, und das naechste Set ueberschrieb die Datei mit nur dem neuen Eintrag.
func (s *jsonAclStore) ensureLoaded() error {
	if s.loaded {
		return nil
	}
	if s.bad != nil && time.Since(s.tried) < 5*time.Second {
		return s.bad
	}
	s.tried = time.Now()
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.bad, s.loaded = nil, true
			return nil // noch keine Datei: leere Map, jede Datei faellt auf defaultACLFromMode zurueck
		}
		s.bad = err
		return err
	}
	m := map[string]Acl{}
	if err := checkSum(s.path, b); err != nil { // 0.84.0: Pruefsumme (aclbackup.go)
		s.bad = err
		return err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &m); err != nil {
			s.bad = fmt.Errorf("acl store %s: %w", s.path, err)
			return s.bad
		}
	}
	s.m, s.bad, s.loaded = m, nil, true
	s.reindex()
	s.refoldLocked()
	return nil
}

// Check: Freigabestart (server.go) - eine vorhandene, aber unbrauchbare ACL-Datei verhindert den Start.
func (s *jsonAclStore) Check() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureLoaded()
}

func (s *jsonAclStore) Get(relPath string, fi os.FileInfo, ownerSID, groupSID string) (Acl, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoaded(); err != nil {
		return Acl{}, err
	}
	if a, ok := s.m[s.key(relPath)]; ok {
		return a, nil
	}
	return defaultACLFromMode(fi, ownerSID, groupSID), nil
}

func (s *jsonAclStore) Lookup(relPath string) (Acl, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ensureLoaded() != nil {
		return Acl{}, false
	}
	a, ok := s.m[s.key(relPath)]
	return a, ok
}

func (s *jsonAclStore) Set(relPath string, acl Acl) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoaded(); err != nil {
		return err
	}
	if len(acl.Aces) > maxAcesPerAcl {
		return fmt.Errorf("acl store: more than %d entries in one ACL", maxAcesPerAcl)
	}
	k := s.key(relPath)
	old, had := s.m[k]
	if s.redundantLocked(k, acl) { // 0.84.0: nichts Eigenes: kein Eintrag (ein vorhandener entfaellt)
		if !had {
			return nil
		}
		delete(s.m, k)
		s.idxDel(k)
		if err := s.persistLocked(); err != nil {
			s.m[k] = old
			s.idxAdd(k)
			return err
		}
		return nil
	}
	if !had && len(s.m) >= maxAclEntries {
		return fmt.Errorf("acl store: limit of %d stored ACLs reached", maxAclEntries)
	}
	s.m[k] = acl
	if !had {
		s.idxAdd(k)
	}
	if err := s.persistLocked(); err != nil {
		if had {
			s.m[k] = old
		} else {
			delete(s.m, k)
			s.idxDel(k)
		}
		return err
	}
	return nil
}

// --- 0.84.0: ueberfluessige Eintraege, Ordner-Index ----------------------------------------------------------

// pinnedLocked: Besitzer und Gruppe, die die Vorfahren von k festlegen (naechster gespeicherter Eintrag mit
// Besitzer bzw. Gruppe, die Freigabewurzel eingeschlossen). Leer = nicht festgelegt: dann haengt das Ergebnis vom
// Ersatz der Wurzel ab (inherit.go resolveACL, der anfragende Benutzer).
func (s *jsonAclStore) pinnedLocked(k string) (owner, group string) {
	for k != "" {
		k = parentKey(k)
		if e, ok := s.m[k]; ok {
			if owner == "" {
				owner = e.Owner
			}
			if group == "" {
				group = e.Group
			}
		}
		if owner != "" && group != "" {
			return
		}
	}
	return
}

// redundantLocked: ein leerer Eintrag (nichts Eigenes: keine ACEs, nicht protected, weder Besitzer noch Gruppe).
// resolveACL liefert mit und ohne ihn zu jedem Zeitpunkt dasselbe, auch wenn sich Vorfahren spaeter aendern.
// Die Freigabewurzel bleibt immer stehen.
func (s *jsonAclStore) redundantLocked(k string, a Acl) bool {
	if k == "" || a.Protected || len(a.Aces) != 0 {
		return false
	}
	// Ein Besitzer/Gruppe, der nur "zufaellig" dem der Vorfahren entspricht, ist trotzdem ein eigener Eintrag: aendert
	// sich der Vorfahre spaeter, muss er bleiben (sonst wuerde sich das Ergebnis nachtraeglich aendern).
	return a.Owner == "" && a.Group == ""
}

// idxAdd/idxDel: Zaehler aller Ordner-Pfade ueber k
func (s *jsonAclStore) idxAdd(k string) {
	for k != "" {
		k = parentKey(k)
		if k == "" {
			return
		}
		s.pre[k]++
	}
}

func (s *jsonAclStore) idxDel(k string) {
	for k != "" {
		k = parentKey(k)
		if k == "" {
			return
		}
		if s.pre[k] <= 1 {
			delete(s.pre, k)
		} else {
			s.pre[k]--
		}
	}
}

func (s *jsonAclStore) reindex() {
	s.pre = make(map[string]int, len(s.m)/8+1)
	for k := range s.m {
		s.idxAdd(k)
	}
}

// hasUnder: gibt es einen Eintrag fuer k oder darunter?
func (s *jsonAclStore) hasUnder(k string) bool {
	if _, ok := s.m[k]; ok {
		return true
	}
	return s.pre[k] > 0
}

// cleanup: ueberfluessige Eintraege zaehlen (dry) oder entfernen. Vor dem Entfernen wird der bisherige Stand als
// <datei>.pre-cleanup gesichert. Die wirksamen Rechte aendern sich nicht (Beweis: redundantLocked).
func (s *jsonAclStore) cleanup(dry bool) (total, redundant int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.ensureLoaded(); err != nil {
		return
	}
	total = len(s.m)
	var del []string
	for k, a := range s.m {
		if s.redundantLocked(k, a) {
			del = append(del, k)
		}
	}
	redundant = len(del)
	if dry || redundant == 0 {
		return
	}
	if s.dirty {
		if err = s.saveLocked(); err != nil {
			return
		}
		s.dirty = false
	}
	if _, serr := os.Stat(s.path); serr == nil {
		if err = copyFile(s.path, s.path+".pre-cleanup"); err != nil {
			return
		}
	}
	for _, k := range del {
		delete(s.m, k) // das Festgelegte der Vorfahren aendert sich dadurch nicht, die Reihenfolge ist gleichgueltig
	}
	s.reindex()
	err = s.persistLocked()
	return
}

// under: k ist key selbst oder liegt darunter (Verzeichnis).
func under(k, key string) bool {
	return k == key || strings.HasPrefix(k, key+"/")
}

func (s *jsonAclStore) Delete(relPath string) error {
	key := s.key(relPath)
	if key == "" {
		return nil // Freigabewurzel wird nie geloescht
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoaded(); err != nil {
		return err
	}
	changed := false
	if _, ok := s.m[key]; ok {
		delete(s.m, key)
		s.idxDel(key)
		changed = true
	}
	if s.pre[key] > 0 { // 0.84.0: nur Ordner mit Eintraegen darunter brauchen einen Durchlauf
		prefix := key + "/"
		for k := range s.m {
			if strings.HasPrefix(k, prefix) {
				delete(s.m, k)
				s.idxDel(k)
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	return s.persistLocked()
}

// Rename: Eintraege unter oldRel wandern nach newRel; was vorher unter newRel stand (ueberschriebenes
// Ziel bei ReplaceIfExists), gilt nicht mehr.
func (s *jsonAclStore) Rename(oldRel, newRel string) error {
	from, to := s.key(oldRel), s.key(newRel)
	if from == "" || to == "" || from == to {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoaded(); err != nil {
		return err
	}
	if !s.hasUnder(from) && !s.hasUnder(to) {
		return nil // 0.84.0: nichts zu verschieben, kein Durchlauf
	}
	moved := map[string]Acl{}
	changed := false
	for k, a := range s.m {
		if under(k, from) {
			moved[to+k[len(from):]] = a
			delete(s.m, k)
			changed = true
		}
	}
	for k := range s.m {
		if under(k, to) {
			delete(s.m, k)
			changed = true
		}
	}
	for k, a := range moved {
		s.m[k] = a
	}
	if !changed {
		return nil
	}
	s.reindex()
	return s.persistLocked()
}

// saveLocked: Momentaufnahme machen und sofort schreiben (mit s.mu; nur fuer aclFlushDelay <= 0 und Aufraeumen).
func (s *jsonAclStore) saveLocked() error {
	b, seq, err := s.snapshotLocked()
	if err != nil {
		return err
	}
	return s.writeSnapshot(b, seq)
}

// snapshotLocked: Momentaufnahme der Map als JSON (mit s.mu) - der einzige Teil des Schreibens, der s.mu braucht.
func (s *jsonAclStore) snapshotLocked() ([]byte, uint64, error) {
	b, err := json.Marshal(s.m)
	if err != nil {
		return nil, 0, err
	}
	s.seq++
	return b, s.seq, nil
}

// writeSnapshot: Temp-Datei schreiben, fsync, umbenennen (0.83.4: mit fsync und Rechten 0600/0700 - die Datei nennt
// SIDs und die Rechtestruktur, sie muss nicht fuer alle lokalen Benutzer lesbar sein). 0.84.0: ohne s.mu (ACL-Abfragen
// warten nicht auf Platte und fsync); ein Schreiber zugleich, und eine aeltere Momentaufnahme ueberschreibt nie eine
// neuere.
func (s *jsonAclStore) writeSnapshot(b []byte, seq uint64) error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if seq <= s.written {
		return nil
	}
	tmp := s.path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	s.backupLocked() // 0.84.0: bisherige Datei sichern (aclbackup.go)
	if err := writeSum(s.path, aclSum(b)); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		os.Remove(tmp)
		return err
	}
	if d, err := os.Open(filepath.Dir(s.path)); err == nil { // Verzeichnis-Eintrag sichern (unter Windows ohne Wirkung)
		_ = d.Sync()
		d.Close()
	}
	s.written = seq
	return nil
}

// saveAsync: ausstehende Aenderungen schreiben, ohne s.mu zu halten (nicht mit s.mu aufrufen). Bei einem Fehler
// bleibt dirty gesetzt.
func (s *jsonAclStore) saveAsync() error {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	b, seq, err := s.snapshotLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.dirty = false
	s.mu.Unlock()
	if err := s.writeSnapshot(b, seq); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

// --- 0.83.5: write-behind -------------------------------------------------------------------------
// Windows setzt beim "Berechtigungen auf alle Unterobjekte" je Datei einen Sicherheitsdeskriptor. Vorher
// wurde dafuer jedes Mal die ganze JSON-Datei neu geschrieben und mit fsync gesichert (ueber WLAN und
// auf ZFS sehr zaeh, quadratisch in der Dateizahl). Jetzt landen die Aenderungen sofort im Speicher
// (alle Zugriffe sehen sie), die Datei wird einmal pro Schub geschrieben - atomar wie bisher
// (tmp + fsync + rename), nur zeitversetzt. Beim Beenden schreibt FlushAclStores den Rest.

// aclFlushDelay: Verzoegerung bis zum Schreiben; 0 = sofort bei jeder Aenderung (Tests, altes Verhalten).
var aclFlushDelay = 300 * time.Millisecond

var (
	aclRegMu sync.Mutex
	aclReg   = map[string]*jsonAclStore{}
)

func (s *jsonAclStore) persistLocked() error {
	if aclFlushDelay <= 0 {
		return s.saveLocked()
	}
	s.dirty = true
	if s.timer == nil {
		s.timer = time.AfterFunc(aclFlushDelay, s.flushTimer)
	}
	return nil
}

func (s *jsonAclStore) flushTimer() {
	s.mu.Lock()
	s.timer = nil
	s.mu.Unlock()
	if err := s.saveAsync(); err != nil {
		log.Printf("smb: ACL-Datei %s nicht geschrieben (neuer Versuch in 2 s): %v", s.path, err)
		s.mu.Lock()
		if s.timer == nil {
			s.timer = time.AfterFunc(2*time.Second, s.flushTimer)
		}
		s.mu.Unlock()
	}
}

// Flush schreibt ausstehende Aenderungen sofort und wartet auf ein gerade laufendes Schreiben.
func (s *jsonAclStore) Flush() error {
	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
	if err := s.saveAsync(); err != nil {
		return err
	}
	s.ioMu.Lock() // ein laufendes Schreiben (Timer) zu Ende abwarten
	s.ioMu.Unlock()
	return nil
}

// FlushAclStores schreibt bei allen Freigaben die ausstehenden ACL-Aenderungen (Beenden, Neustart).
func FlushAclStores() {
	aclRegMu.Lock()
	list := make([]*jsonAclStore, 0, len(aclReg))
	for _, st := range aclReg {
		list = append(list, st)
	}
	aclRegMu.Unlock()
	for _, st := range list {
		if err := st.Flush(); err != nil {
			log.Printf("smb: ACL-Datei %s nicht geschrieben: %v", st.path, err)
		}
	}
}
