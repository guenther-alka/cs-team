package smb

import (
	"path/filepath"
	"testing"
)

// TestAclStoreDeleteRename (0.76.6): gespeicherte ACL folgt Loeschen/Umbenennen, auch fuer
// Eintraege unterhalb eines Verzeichnisses, und ueberlebt einen Neustart (neu geladene Datei).
func TestAclStoreDeleteRename(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".smb-acl.json")
	s := NewJSONAclStore(p).(*jsonAclStore)
	a := Acl{Owner: "S-1-5-32-544"} // mit Besitzer: ein ganz leerer Eintrag wird nicht mehr gespeichert (0.84.0)
	for _, k := range []string{`dir\a.txt`, `dir\sub\b.txt`, `dir2`, `dirx.txt`, `ziel.txt`, `f.txt`} {
		if err := s.Set(k, a); err != nil {
			t.Fatal(err)
		}
	}
	has := func(st *jsonAclStore, k string) bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.ensureLoaded()
		_, ok := st.m[k]
		return ok
	}

	// Verzeichnis umbenennen: Kinder wandern mit, Nachbarn mit gleichem Praefix ("dir2", "dirx.txt") nicht.
	if err := s.Rename(`dir`, `neu`); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"neu/a.txt", "neu/sub/b.txt", "dir2", "dirx.txt"} {
		if !has(s, k) {
			t.Errorf("nach Rename fehlt %q", k)
		}
	}
	if has(s, "dir/a.txt") || has(s, "dir/sub/b.txt") {
		t.Error("alte Eintraege unter dir/ noch vorhanden")
	}

	// Rename mit Ueberschreiben: alte Ziel-ACL verschwindet, Quelle nimmt ihren Platz ein.
	if err := s.Rename(`f.txt`, `ziel.txt`); err != nil {
		t.Fatal(err)
	}
	if has(s, "f.txt") || !has(s, "ziel.txt") {
		t.Error("Rename auf vorhandenes Ziel falsch")
	}

	// Loeschen: Datei, und Verzeichnis mit allen Kindern.
	if err := s.Delete(`ziel.txt`); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(`neu`); err != nil {
		t.Fatal(err)
	}
	if has(s, "ziel.txt") || has(s, "neu/a.txt") || has(s, "neu/sub/b.txt") {
		t.Error("Delete hat Eintraege uebrig gelassen")
	}
	// Freigabewurzel und Unbekanntes: kein Fehler, nichts weg.
	if err := s.Delete(``); err != nil || !has(s, "dir2") {
		t.Error("Delete der Wurzel darf nichts entfernen")
	}

	// Persistenz: frisch geladener Store sieht denselben Stand.
	s2 := NewJSONAclStore(p).(*jsonAclStore)
	if !has(s2, "dir2") || !has(s2, "dirx.txt") || has(s2, "neu/a.txt") || has(s2, "ziel.txt") {
		t.Error("Stand nach Neuladen falsch")
	}
}
