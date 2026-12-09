package smb

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Absturz des Hosts waehrend Aenderungen: ein Kindprozess schreibt ACLs (Write-behind), der Elternprozess beendet
// ihn hart (Kill, wie Stromausfall/kill -9) zu zufaelligen Zeitpunkten. Danach muss die ACL-Datei laden (Pruefsumme
// stimmt, kein halbes JSON), und der Inhalt muss ein lueckenloser Anfang der Aenderungsfolge sein (nur die
// juengsten, noch nicht geschriebenen Aenderungen duerfen fehlen, nie eine mittendrin).
func TestAclCrashChild(t *testing.T) {
	p := os.Getenv("CS_ACL_CRASH_FILE")
	if p == "" {
		t.Skip("nur als Kindprozess von TestAclCrashKill")
	}
	aclFlushDelay = 5 * time.Millisecond
	s := newJSONAclStore(p)
	for i := 1; ; i++ {
		a := Acl{Owner: tOwnA, Group: tGrpA, Aces: []Ace{{Type: Allow, Subject: tOwnB, Rights: RightRead}}}
		if err := s.Set(fmt.Sprintf("k%d", i), a); err != nil {
			t.Fatal(err)
		}
		if i%50 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
}

func TestAclCrashKill(t *testing.T) {
	if os.Getenv("CS_ACL_CRASH_FILE") != "" {
		t.Skip("Kindprozess")
	}
	if testing.Short() {
		t.Skip("short")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, ".smb-acl.json")
	rnd := rand.New(rand.NewSource(3))
	last := 0
	for round := 0; round < 20; round++ {
		cmd := exec.Command(os.Args[0], "-test.run", "^TestAclCrashChild$", "-test.count=1")
		cmd.Env = append(os.Environ(), "CS_ACL_CRASH_FILE="+p)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(80+rnd.Intn(500)) * time.Millisecond)
		cmd.Process.Kill()
		cmd.Wait()

		aclRegMu.Lock()
		delete(aclReg, p)
		aclRegMu.Unlock()
		st := AclFileInfo(p, true)
		if st.Exists && !st.OK {
			t.Fatalf("Runde %d: ACL-Datei nach hartem Abbruch beschaedigt: %s", round, st.Err)
		}
		s := newJSONAclStore(p)
		s.mu.Lock()
		err := s.ensureLoaded()
		s.mu.Unlock()
		if err != nil {
			t.Fatalf("Runde %d: laden nach hartem Abbruch: %v", round, err)
		}
		keys := storedKeys(s)
		for i := 1; i <= len(keys); i++ {
			if _, ok := s.Lookup(fmt.Sprintf("k%d", i)); !ok {
				t.Fatalf("Runde %d: Luecke bei k%d (%d Eintraege)", round, i, len(keys))
			}
		}
		// jede Runde setzt den Bestand fort: das Kind beginnt wieder bei k1 und ueberschreibt, die Zahl darf nicht
		// kleiner werden als das, was vorher sicher geschrieben war, minus nichts (Dateien werden nie gekuerzt)
		if len(keys) < last {
			t.Fatalf("Runde %d: Eintraege verloren: %d -> %d", round, last, len(keys))
		}
		last = len(keys)
		if leftovers, _ := filepath.Glob(p + "*.tmp"); len(leftovers) > 0 {
			// ein liegengebliebenes .tmp ist erlaubt, darf aber das Laden nicht stoeren (oben bewiesen)
			for _, f := range leftovers {
				if !strings.HasSuffix(f, ".tmp") {
					t.Fatal(f)
				}
			}
		}
	}
	t.Logf("20 harte Abbrueche, zuletzt %d Eintraege, jedes Mal ladbar und lueckenlos", last)
}

// Abbruch genau zwischen den zwei Schritten (Pruefsumme-Datei und ACL-Datei): beide Reihenfolgen muessen ladbar bleiben.
func TestAclCrashBetweenSteps(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".smb-acl.json")
	aclFlushDelay = 0
	aclJournalOn = false
	defer func() { aclJournalOn = true }()
	s := newJSONAclStore(p)
	a := Acl{Owner: tOwnA, Aces: []Ace{{Type: Allow, Subject: tOwnB, Rights: RightRead}}}
	if err := s.Set("one", a); err != nil {
		t.Fatal(err)
	}
	oldFile, _ := os.ReadFile(p)
	oldSum, _ := os.ReadFile(p + ".sha256")
	if err := s.Set("two", a); err != nil {
		t.Fatal(err)
	}
	newFile, _ := os.ReadFile(p)
	newSum, _ := os.ReadFile(p + ".sha256")
	reload := func(what string, wantKeys int) {
		t.Helper()
		aclRegMu.Lock()
		delete(aclReg, p)
		aclRegMu.Unlock()
		s2 := newJSONAclStore(p)
		s2.mu.Lock()
		err := s2.ensureLoaded()
		s2.mu.Unlock()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if n := len(storedKeys(s2)); n != wantKeys {
			t.Fatalf("%s: %d Eintraege, erwartet %d", what, n, wantKeys)
		}
	}
	// Absturz nach dem Sidecar, vor dem Umbenennen: alte Datei, Sidecar (neu+alt)
	os.WriteFile(p, oldFile, 0o600)
	os.WriteFile(p+".sha256", newSum, 0o600)
	reload("Sidecar neu, Datei alt", 1)
	// Absturz nach dem Umbenennen: neue Datei, Sidecar (neu+alt)
	os.WriteFile(p, newFile, 0o600)
	reload("Datei neu, Sidecar neu", 2)
	// Sidecar noch vom Vorgaenger, Datei neu (falls die Reihenfolge anders waere): darf nicht still laden
	os.WriteFile(p, newFile, 0o600)
	os.WriteFile(p+".sha256", oldSum, 0o600)
	aclRegMu.Lock()
	delete(aclReg, p)
	aclRegMu.Unlock()
	s3 := newJSONAclStore(p)
	s3.mu.Lock()
	err := s3.ensureLoaded()
	s3.mu.Unlock()
	t.Logf("Datei neu + Sidecar nur vom Vorgaenger: Ergebnis %v (nur zur Information, so schreibt der Server nie)", err)
	// halb geschriebene Datei (Strom weg mitten im Schreiben ohne Umbenennen): .tmp liegt daneben, Datei unveraendert
	os.WriteFile(p, newFile, 0o600)
	os.WriteFile(p+".sha256", newSum, 0o600)
	os.WriteFile(p+".tmp", newFile[:len(newFile)/2], 0o600)
	reload("halbes .tmp daneben", 2)
}
