package smb

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Journal der ACL-Datei (acljournal.go): Aenderungen landen als Zeilen in <datei>.journal, die Momentaufnahme
// bleibt unveraendert, beim Laden wird das Journal darueber abgespielt.

func jSetup(t *testing.T) string {
	t.Helper()
	old, oldOn, oldMin := aclFlushDelay, aclJournalOn, aclJournalMin
	aclFlushDelay, aclJournalOn = 0, true
	t.Cleanup(func() { aclFlushDelay, aclJournalOn, aclJournalMin = old, oldOn, oldMin })
	return filepath.Join(t.TempDir(), ".smb-acl.json")
}

func jAcl(i int) Acl {
	return Acl{Owner: tOwnA, Group: tGrpA, Aces: []Ace{{Type: Allow, Subject: tOwnB, Rights: RightRead, Flags: AceFlags(i % 4)}}}
}

// jReload: neue Instanz wie nach einem Neustart (die alte wird nicht geflusht: Absturz)
func jReload(t *testing.T, p string) *jsonAclStore {
	t.Helper()
	aclRegMu.Lock()
	delete(aclReg, p)
	aclRegMu.Unlock()
	s := newJSONAclStore(p)
	if err := s.Check(); err != nil {
		t.Fatalf("laden: %v", err)
	}
	return s
}

func jDump(t *testing.T, p string) map[string]Acl {
	t.Helper()
	m, _, err := AclDump(p)
	if err != nil {
		t.Fatal(err)
	}
	for k, a := range m {
		if len(a.Aces) == 0 {
			a.Aces = nil
			m[k] = a
		}
	}
	return m
}

func jSize(p string) int64 {
	fi, err := os.Stat(p + ".journal")
	if err != nil {
		return -1
	}
	return fi.Size()
}

func TestAclJournalBasic(t *testing.T) {
	p := jSetup(t)
	s := newJSONAclStore(p)
	for i, k := range []string{"a", "b", "c"} {
		if err := s.Set(k, jAcl(i)); err != nil {
			t.Fatal(err)
		}
	}
	snap, _ := os.ReadFile(p)
	if !strings.Contains(string(snap), `"a"`) || strings.Contains(string(snap), `"c"`) {
		t.Fatalf("die Momentaufnahme entsteht beim ersten Schreiben, der Rest steht im Journal: %s", snap)
	}
	if jSize(p) <= 0 {
		t.Fatal("Journal fehlt")
	}
	want := jDump(t, p)
	s2 := jReload(t, p)
	if got := jDump(t, p); !reflect.DeepEqual(got, want) || len(got) != 3 {
		t.Fatalf("nach dem Neuladen: %v, erwartet %v", got, want)
	}
	_ = s2
	st := AclFileInfo(p, true)
	if !st.OK || st.Entries != 3 || st.JournalOps != 2 || st.Journal <= 0 || st.Note != "" {
		t.Fatalf("Status: %+v", st)
	}
}

// Zufaellige Aenderungen (auch Delete/Rename/Weglassen), mit haeufigem Verdichten: nach jedem Neustart muss derselbe
// Stand geladen werden wie vorher im Speicher.
func TestAclJournalRandomReplay(t *testing.T) {
	p := jSetup(t)
	aclJournalMin = 1500 // klein: es wird oft verdichtet
	rnd := rand.New(rand.NewSource(11))
	names := []string{"a", "b", "ab", "c"}
	key := func() string {
		n := 1 + rnd.Intn(3)
		k := names[rnd.Intn(len(names))]
		for i := 1; i < n; i++ {
			k += "/" + names[rnd.Intn(len(names))]
		}
		return k
	}
	s := newJSONAclStore(p)
	snaps := 0
	for i := 1; i <= 600; i++ {
		var err error
		switch r := rnd.Intn(10); {
		case r < 5:
			err = s.Set(key(), jAcl(i))
		case r < 6:
			err = s.Set(key(), Acl{}) // leer: entfaellt
		case r < 8:
			err = s.Delete(key())
		default:
			err = s.Rename(key(), key())
		}
		if err != nil {
			t.Fatal(err)
		}
		if i%25 == 0 {
			want := jDump(t, p)
			s = jReload(t, p)
			if got := jDump(t, p); !reflect.DeepEqual(got, want) {
				t.Fatalf("Schritt %d: nach dem Neuladen %v, erwartet %v", i, got, want)
			}
			checkIndex(t, s)
		}
		if jSize(p) < 0 {
			snaps++
		}
	}
	if snaps == 0 {
		t.Fatal("es wurde nie verdichtet")
	}
}

func TestAclJournalTornTailIsIgnored(t *testing.T) {
	p := jSetup(t)
	s := newJSONAclStore(p)
	for i, k := range []string{"a", "b", "c"} {
		s.Set(k, jAcl(i))
	}
	good := jSize(p)
	want := jDump(t, p)
	f, _ := os.OpenFile(p+".journal", os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`0badc0de {"o":"s","k":"zz","a":{"Own`) // Strom weg mitten in der Zeile, kein Zeilenende
	f.Close()
	s = jReload(t, p)
	if got := jDump(t, p); !reflect.DeepEqual(got, want) {
		t.Fatalf("unvollstaendige letzte Zeile darf nichts aendern: %v", got)
	}
	if jSize(p) != good {
		t.Fatalf("Journal muss auf den guten Teil gekuerzt sein: %d statt %d", jSize(p), good)
	}
	s.Set("d", jAcl(3)) // danach sauber weiter
	s = jReload(t, p)
	if _, ok := s.Lookup("d"); !ok || len(jDump(t, p)) != 4 {
		t.Fatal("Aenderung nach dem Kuerzen verloren")
	}
}

func TestAclJournalDamagedLineFailsClosed(t *testing.T) {
	p := jSetup(t)
	s := newJSONAclStore(p)
	for i, k := range []string{"a", "b", "c", "d"} {
		s.Set(k, jAcl(i))
	}
	b, _ := os.ReadFile(p + ".journal")
	i := strings.Index(string(b), `"k":"c"`)
	if i < 0 {
		t.Fatal(string(b))
	}
	b[i+5] = 'X' // ein Zeichen mitten im Journal veraendert (Pruefsumme der Zeile stimmt nicht mehr)
	os.WriteFile(p+".journal", b, 0o600)
	aclRegMu.Lock()
	delete(aclReg, p)
	aclRegMu.Unlock()
	s2 := newJSONAclStore(p)
	if err := s2.Check(); err == nil {
		t.Fatal("beschaedigte Zeile mittendrin: Freigabe muss geschlossen bleiben")
	}
	if st := AclFileInfo(p, true); st.OK {
		t.Fatalf("Jetzt pruefen muss es melden: %+v", st)
	}
	if _, ok := s2.Lookup("a"); ok {
		t.Fatal("bei einem Fehler wird nichts geliefert")
	}
}

// Absturz zwischen neuer Momentaufnahme und dem Entfernen des alten Journals: das Journal ist in der neuen
// Momentaufnahme schon enthalten und darf nicht ein zweites Mal angewendet werden (Rename wuerde sonst Eintraege loeschen).
func TestAclJournalStaleAfterCompaction(t *testing.T) {
	p := jSetup(t)
	s := newJSONAclStore(p)
	s.Set("a/x", jAcl(1))
	s.Set("a/y", jAcl(2))
	s.Rename("a", "b")
	s.Set("b/z", jAcl(3))
	old, _ := os.ReadFile(p + ".journal")
	want := jDump(t, p)
	if len(want) != 3 {
		t.Fatalf("%v", want)
	}
	s.mu.Lock()
	s.forceSnap, s.dirty = true, true
	s.mu.Unlock()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if jSize(p) >= 0 {
		t.Fatal("nach dem Verdichten darf kein Journal liegen")
	}
	os.WriteFile(p+".journal", old, 0o600) // so, als waere der Absturz vor dem Entfernen gewesen
	s = jReload(t, p)
	if got := jDump(t, p); !reflect.DeepEqual(got, want) {
		t.Fatalf("altes Journal darf nicht erneut abgespielt werden: %v, erwartet %v", got, want)
	}
	if jSize(p) >= 0 {
		t.Fatal("das veraltete Journal muss verworfen sein")
	}
	s.Set("b/w", jAcl(0))
	s = jReload(t, p)
	if len(jDump(t, p)) != 4 {
		t.Fatalf("%v", jDump(t, p))
	}
}

func TestAclJournalWithoutSnapshotFailsClosed(t *testing.T) {
	p := jSetup(t)
	os.WriteFile(p+".journal", jline(jhead{J: 1, Base: "x"}), 0o600)
	s := newJSONAclStore(p)
	if err := s.Check(); err == nil {
		t.Fatal("Journal ohne Momentaufnahme: Freigabe muss geschlossen bleiben")
	}
}

func TestAclJournalCompactsByAgeAndBackup(t *testing.T) {
	p := jSetup(t)
	oldKeep, oldEvery := aclBackupKeep.Load(), aclBackupEvery.Load()
	defer func() { aclBackupKeep.Store(oldKeep); aclBackupEvery.Store(oldEvery) }()
	SetAclBackup(3, time.Minute)
	s := newJSONAclStore(p)
	s.Set("a", jAcl(0)) // Momentaufnahme
	s.Set("b", jAcl(1)) // Journal
	if jSize(p) <= 0 {
		t.Fatal("Journal fehlt")
	}
	if _, err := os.Stat(p + ".bak1"); err == nil {
		t.Fatal("noch kein Backup: es wurde nicht verdichtet")
	}
	s.mu.Lock()
	s.snapTime = time.Now().Add(-2 * time.Hour) // Momentaufnahme aelter als der Backup-Abstand
	s.mu.Unlock()
	s.Set("c", jAcl(2))
	if jSize(p) >= 0 {
		t.Fatal("nach Ablauf des Abstands wird verdichtet (das Journal ist dann leer)")
	}
	if _, err := os.Stat(p + ".bak1"); err != nil {
		t.Fatal("beim Verdichten entsteht das Backup der bisherigen Momentaufnahme")
	}
	if len(jDump(t, jReloadPath(t, p))) != 3 {
		t.Fatal("Stand nach Verdichten")
	}
}

func jReloadPath(t *testing.T, p string) string { jReload(t, p); return p }

func TestAclJournalRestoreDropsJournal(t *testing.T) {
	p := jSetup(t)
	oldKeep, oldEvery := aclBackupKeep.Load(), aclBackupEvery.Load()
	defer func() { aclBackupKeep.Store(oldKeep); aclBackupEvery.Store(oldEvery) }()
	SetAclBackup(3, time.Minute)
	aclJournalOn = false
	s := newJSONAclStore(p)
	s.Set("x", jAcl(0))
	s.Set("y", jAcl(1)) // bak1 = nur x
	aclJournalOn = true
	s.Set("z", jAcl(2)) // Journal
	if jSize(p) <= 0 {
		t.Fatal("Journal fehlt")
	}
	if err := RestoreAclBackup(p, "bak1"); err != nil {
		t.Fatal(err)
	}
	if jSize(p) >= 0 {
		t.Fatal("beim Wiederherstellen muss das Journal der ueberschriebenen Momentaufnahme entfallen")
	}
	s = jReload(t, p)
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("nach Wiederherstellen: %v", got)
	}
	s.Set("w", jAcl(3)) // und danach laeuft es weiter
	s = jReload(t, p)
	if got := storedKeys(s); !reflect.DeepEqual(got, []string{"w", "x"}) {
		t.Fatalf("%v", got)
	}
}

// Das Journal haelt den Schreibaufwand klein: eine Aenderung schreibt eine Zeile, nicht die ganze Datei.
func TestAclJournalWritesOnlyTheChange(t *testing.T) {
	p := jSetup(t)
	s := newJSONAclStore(p)
	for i := 0; i < 2000; i++ {
		s.mu.Lock()
		s.ensureLoaded()
		s.m[fmt.Sprintf("d/f%d", i)] = jAcl(i)
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.reindex()
	s.forceSnap, s.dirty = true, true
	s.mu.Unlock()
	s.Flush()
	snap, _ := os.Stat(p)
	s.Set("neu", jAcl(1))
	if jSize(p) <= 0 || jSize(p) > 2000 || jSize(p)*50 > snap.Size() {
		t.Fatalf("Journal %d Byte bei %d Byte Momentaufnahme", jSize(p), snap.Size())
	}
	if after, _ := os.Stat(p); after.Size() != snap.Size() || !after.ModTime().Equal(snap.ModTime()) {
		t.Fatal("die Momentaufnahme darf bei einer Aenderung nicht neu geschrieben werden")
	}
}
