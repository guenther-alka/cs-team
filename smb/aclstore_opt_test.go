package smb

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

const (
	tOwnA = "S-1-5-21-1-2-3-10001"
	tOwnB = "S-1-5-21-1-2-3-10002"
	tGrpA = "S-1-5-21-1-2-3-1000010001"
	tGrpB = "S-1-5-21-1-2-3-1000010002"
)

func newTestStore(t *testing.T) *jsonAclStore {
	t.Helper()
	old := aclFlushDelay
	aclFlushDelay = 0
	t.Cleanup(func() { aclFlushDelay = old })
	return newJSONAclStore(filepath.Join(t.TempDir(), ".smb-acl.json"))
}

func storedKeys(s *jsonAclStore) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoaded()
	var l []string
	for k := range s.m {
		l = append(l, k)
	}
	sort.Strings(l)
	return l
}

// Der Ordner-Index muss immer genau dem entsprechen, was aus der Map folgt.
func checkIndex(t *testing.T, s *jsonAclStore) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	want := &jsonAclStore{m: s.m}
	want.reindex()
	if !reflect.DeepEqual(want.pre, s.pre) {
		t.Fatalf("Ordner-Index weicht ab:\n  ist  %v\n  soll %v", s.pre, want.pre)
	}
}

func TestAclRedundantEntries(t *testing.T) {
	s := newTestStore(t)
	root := Acl{Owner: tOwnA, Group: tGrpA}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Set("", root))
	// leer (nichts Eigenes): kein Eintrag
	must(s.Set("d", Acl{}))
	must(s.Set("d/f.txt", Acl{}))
	must(s.Set("leer", Acl{}))
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("nur die Wurzel darf stehen: %v", got)
	}
	// anderer Besitzer, eigener ACE, protected: Eintrag bleibt
	must(s.Set("a", Acl{Owner: tOwnB, Group: tGrpA}))
	must(s.Set("b", Acl{Owner: tOwnA, Group: tGrpA, Aces: []Ace{{Type: Deny, Subject: tOwnB, Rights: RightWrite}}}))
	must(s.Set("c", Acl{Owner: tOwnA, Group: tGrpA, Protected: true}))
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{"", "a", "b", "c"}) {
		t.Fatalf("Eintraege mit Inhalt muessen stehen: %v", got)
	}
	// Besitzer wie der Vorfahre bleibt stehen: aendert sich der Vorfahre, muss das Kind seinen Besitzer behalten
	must(s.Set("a/x", Acl{Owner: tOwnB, Group: tGrpA}))
	must(s.Set("a/y", Acl{Owner: tOwnA, Group: tGrpA}))
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{"", "a", "a/x", "a/y", "b", "c"}) {
		t.Fatalf("nach a/x, a/y: %v", got)
	}
	// ein vorhandener Eintrag, der leer wird, entfaellt
	must(s.Set("a", Acl{}))
	checkIndex(t, s)
	if _, ok := s.Lookup("a"); ok {
		t.Fatal("a ist leer geworden und muss entfallen")
	}
	// Unterordner behalten ihre Eintraege
	if _, ok := s.Lookup("a/y"); !ok {
		t.Fatal("a/y darf nicht verschwinden")
	}
}

// Ein Eintrag mit Besitzer oder Gruppe bleibt immer stehen, auch wenn ein Vorfahre denselben Wert festlegt.
func TestAclRedundantNeedsPinnedOwner(t *testing.T) {
	s := newTestStore(t)
	if err := s.Set("d", Acl{Owner: tOwnA, Group: tGrpA}); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("d/f", Acl{Owner: tOwnA, Group: tGrpA}); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("e/f", Acl{Group: tGrpA}); err != nil {
		t.Fatal(err)
	}
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{"d", "d/f", "e/f"}) {
		t.Fatalf("%v", got)
	}
}

// Beweis der Behauptung "die wirksame ACL bleibt gleich": zufaellige Aenderungen auf einem echten Ordnerbaum, einmal mit
// Weglassen (Set) und einmal ohne (direkt in die Map), danach muss resolveACL fuer jeden Pfad und jeden Zugreifenden
// dasselbe liefern.
func TestAclRedundantKeepsEffectiveACL(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for _, d := range []string{"a", "a/b", "a/b/c", "x", "x/y"} {
		os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755)
		paths = append(paths, d)
		for _, f := range []string{"1.txt", "2.txt"} {
			os.WriteFile(filepath.Join(root, filepath.FromSlash(d), f), []byte("x"), 0o644)
			paths = append(paths, d+"/"+f)
		}
	}
	paths = append(paths, "")
	owners := []string{"", tOwnA, tOwnB}
	groups := []string{"", tGrpA, tGrpB}
	rnd := rand.New(rand.NewSource(1))
	for round := 0; round < 40; round++ {
		opt := newTestStore(t)
		ref := newTestStore(t)
		ref.mu.Lock()
		ref.ensureLoaded()
		ref.mu.Unlock()
		for i := 0; i < 60; i++ {
			k := paths[rnd.Intn(len(paths))]
			a := Acl{Owner: owners[rnd.Intn(3)], Group: groups[rnd.Intn(3)]}
			if rnd.Intn(4) == 0 {
				a.Aces = []Ace{{Type: Allow, Subject: tOwnB, Rights: RightRead, Flags: FlagObjectInherit | FlagContainerInherit}}
			}
			if rnd.Intn(8) == 0 {
				a.Protected = true
			}
			if err := opt.Set(k, a); err != nil {
				t.Fatal(err)
			}
			ref.mu.Lock() // Bezug: alles speichern
			ref.m[normACLKey(k)] = a
			ref.mu.Unlock()
		}
		if len(storedKeys(opt)) > len(storedKeys(ref)) {
			t.Fatal("mit Weglassen darf es nie mehr Eintraege geben")
		}
		checkIndex(t, opt)
		for _, p := range paths {
			for _, viewer := range []string{tOwnA, tOwnB} {
				got, err1 := resolveACL(opt, root, p, viewer, tGrpA)
				want, err2 := resolveACL(ref, root, p, viewer, tGrpA)
				if err1 != nil || err2 != nil {
					t.Fatal(err1, err2)
				}
				if len(got.Aces) == 0 {
					got.Aces = nil // nil und leer sind dasselbe
				}
				if len(want.Aces) == 0 {
					want.Aces = nil
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("Runde %d, %q, Betrachter %s:\n  mit Weglassen %+v\n  ohne          %+v", round, p, viewer, got, want)
				}
			}
		}
	}
}

func TestAclCleanup(t *testing.T) {
	s := newTestStore(t)
	// alten Bestand direkt aufbauen (so wie Versionen vor 0.84.0 ihn geschrieben haben)
	s.mu.Lock()
	s.ensureLoaded()
	s.m[""] = Acl{Owner: tOwnA, Group: tGrpA}
	s.m["d"] = Acl{Owner: tOwnB, Group: tGrpA}
	s.m["d/1"] = Acl{} // ueberfluessig (leer)
	s.m["d/2"] = Acl{} // ueberfluessig (leer)
	s.m["d/3"] = Acl{Owner: tOwnB, Group: tGrpA} // hat Besitzer: bleibt
	s.m["e"] = Acl{Owner: tOwnA, Group: tGrpA, Aces: []Ace{{Type: Allow, Subject: tOwnB, Rights: RightRead}}}
	s.reindex()
	s.dirty = true
	s.mu.Unlock()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	p := s.path
	total, red, err := AclCleanup(p, true)
	if err != nil || total != 6 || red != 2 {
		t.Fatalf("Probelauf: %d %d %v", total, red, err)
	}
	if len(storedKeys(s)) != 6 {
		t.Fatal("der Probelauf darf nichts aendern")
	}
	total, red, err = AclCleanup(p, false)
	if err != nil || red != 2 {
		t.Fatalf("Aufraeumen: %d %d %v", total, red, err)
	}
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{"", "d", "d/3", "e"}) {
		t.Fatalf("nach dem Aufraeumen: %v", got)
	}
	checkIndex(t, s)
	if _, err := os.Stat(p + ".pre-cleanup"); err != nil {
		t.Fatal("der alte Stand muss als .pre-cleanup gesichert sein")
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	aclRegMu.Lock()
	delete(aclReg, p)
	aclRegMu.Unlock()
	s2 := newJSONAclStore(p)
	if got := storedKeys(s2); !reflect.DeepEqual(got, []string{"", "d", "d/3", "e"}) {
		t.Fatalf("nach dem Neuladen: %v", got)
	}
	if _, _, err := AclCleanup(filepath.Join(t.TempDir(), "x"), true); err == nil {
		t.Fatal("unbekannte Datei muss scheitern")
	}
}

// Delete/Rename mit Ordner-Index muessen sich wie der Durchlauf ueber alle Eintraege verhalten.
func TestAclIndexDeleteRenameRandom(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	names := []string{"a", "b", "ab", "a b", "c"}
	randKey := func() string {
		n := 1 + rnd.Intn(3)
		k := names[rnd.Intn(len(names))]
		for i := 1; i < n; i++ {
			k += "/" + names[rnd.Intn(len(names))]
		}
		return k
	}
	s := newTestStore(t)
	aclFlushDelay = time.Hour // nur die Datenstruktur pruefen, nicht 3000 Dateischreibvorgaenge
	ref := map[string]Acl{}
	acl := Acl{Owner: tOwnA, Aces: []Ace{{Type: Allow, Subject: tOwnB, Rights: RightRead}}} // mit Inhalt: nie ueberfluessig
	for i := 0; i < 3000; i++ {
		switch rnd.Intn(4) {
		case 0, 1:
			k := randKey()
			s.Set(k, acl)
			ref[k] = acl
		case 2:
			k := randKey()
			s.Delete(k)
			for x := range ref {
				if under(x, k) {
					delete(ref, x)
				}
			}
		case 3:
			from, to := randKey(), randKey()
			if from == to {
				continue
			}
			s.Rename(from, to)
			moved := map[string]Acl{}
			for x, a := range ref {
				if under(x, from) {
					moved[to+x[len(from):]] = a
					delete(ref, x)
				}
			}
			for x := range ref {
				if under(x, to) {
					delete(ref, x)
				}
			}
			for x, a := range moved {
				ref[x] = a
			}
		}
		if i%100 == 0 {
			checkIndex(t, s)
		}
	}
	var want []string
	for k := range ref {
		want = append(want, k)
	}
	sort.Strings(want)
	if got := storedKeys(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("Eintraege weichen ab:\n  ist  %v\n  soll %v", got, want)
	}
	checkIndex(t, s)
}

// Schreiben ohne s.mu: gleichzeitige Aenderungen und Flush duerfen nichts verlieren, die Datei am Ende hat den
// letzten Stand.
func TestAclWriteBehindConcurrent(t *testing.T) {
	old := aclFlushDelay
	aclFlushDelay = 5 * time.Millisecond
	defer func() { aclFlushDelay = old }()
	p := filepath.Join(t.TempDir(), ".smb-acl.json")
	s := newJSONAclStore(p)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				s.Set(fmt.Sprintf("g%d/f%d", g, i), Acl{Owner: tOwnB})
				if i%50 == 0 {
					s.Flush()
				}
				s.Lookup(fmt.Sprintf("g%d/f%d", g, i/2))
			}
		}(g)
	}
	wg.Wait()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	aclRegMu.Lock()
	delete(aclReg, p)
	aclRegMu.Unlock()
	s2 := newJSONAclStore(p)
	if err := s2.Check(); err != nil {
		t.Fatal(err) // auch die Pruefsumme muss zur Datei passen
	}
	if n := len(storedKeys(s2)); n != 8*300 {
		t.Fatalf("%d von %d Eintraegen in der Datei", n, 8*300)
	}
}

// Eine Wiederherstellung darf nicht von einem Schreiben mit altem Stand ueberholt werden.
func TestAclRestoreNotOverwritten(t *testing.T) {
	old := aclFlushDelay
	aclFlushDelay = time.Hour
	defer func() { aclFlushDelay = old }()
	aclJournalOn = false
	defer func() { aclJournalOn = true }()
	oldKeep := aclBackupKeep.Load()
	oldEvery := aclBackupEvery.Load()
	SetAclBackup(3, time.Minute)
	defer func() { aclBackupKeep.Store(oldKeep); aclBackupEvery.Store(oldEvery) }()
	p := filepath.Join(t.TempDir(), ".smb-acl.json")
	s := newJSONAclStore(p)
	s.Set("alt", Acl{Owner: tOwnA})
	s.Flush()
	s.Set("neu", Acl{Owner: tOwnB}) // zweiter Stand: sichert den ersten als bak1
	s.Flush()
	if err := RestoreAclBackup(p, "bak1"); err != nil {
		t.Fatal(err)
	}
	s.Flush() // nichts Ausstehendes: darf die zurueckgespielte Datei nicht ersetzen
	aclRegMu.Lock()
	delete(aclReg, p)
	aclRegMu.Unlock()
	s2 := newJSONAclStore(p)
	if got := storedKeys(s2); !reflect.DeepEqual(got, []string{"alt"}) {
		t.Fatalf("nach Wiederherstellen: %v", got)
	}
}
