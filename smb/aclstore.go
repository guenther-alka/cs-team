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
	"os"
	"path/filepath"
	"strings"
	"sync"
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
}

func newJSONAclStore(path string) *jsonAclStore {
	return &jsonAclStore{path: path, m: map[string]Acl{}}
}

// NewJSONAclStore: exportierter Konstruktor fuer main.go (Mode="internal"-Verdrahtung, Server.Acl).
func NewJSONAclStore(path string) AclBackend {
	return newJSONAclStore(path)
}

func normACLKey(relPath string) string {
	k := strings.ReplaceAll(relPath, `\`, "/")
	return strings.Trim(k, "/")
}

func (s *jsonAclStore) ensureLoaded() {
	if s.loaded {
		return
	}
	s.loaded = true
	b, err := os.ReadFile(s.path)
	if err != nil {
		return // noch keine Datei: leere Map, jede Datei faellt auf defaultACLFromMode zurueck
	}
	_ = json.Unmarshal(b, &s.m)
}

func (s *jsonAclStore) Get(relPath string, fi os.FileInfo, ownerSID, groupSID string) (Acl, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoaded()
	if a, ok := s.m[normACLKey(relPath)]; ok {
		return a, nil
	}
	return defaultACLFromMode(fi, ownerSID, groupSID), nil
}

func (s *jsonAclStore) Lookup(relPath string) (Acl, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoaded()
	a, ok := s.m[normACLKey(relPath)]
	return a, ok
}

func (s *jsonAclStore) Set(relPath string, acl Acl) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoaded()
	s.m[normACLKey(relPath)] = acl
	return s.saveLocked()
}

// under: k ist key selbst oder liegt darunter (Verzeichnis).
func under(k, key string) bool {
	return k == key || strings.HasPrefix(k, key+"/")
}

func (s *jsonAclStore) Delete(relPath string) error {
	key := normACLKey(relPath)
	if key == "" {
		return nil // Freigabewurzel wird nie geloescht
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoaded()
	n := len(s.m)
	for k := range s.m {
		if under(k, key) {
			delete(s.m, k)
		}
	}
	if len(s.m) == n {
		return nil
	}
	return s.saveLocked()
}

// Rename: Eintraege unter oldRel wandern nach newRel; was vorher unter newRel stand (ueberschriebenes
// Ziel bei ReplaceIfExists), gilt nicht mehr.
func (s *jsonAclStore) Rename(oldRel, newRel string) error {
	from, to := normACLKey(oldRel), normACLKey(newRel)
	if from == "" || to == "" || from == to {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoaded()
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
	return s.saveLocked()
}

func (s *jsonAclStore) saveLocked() error {
	b, err := json.Marshal(s.m)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
