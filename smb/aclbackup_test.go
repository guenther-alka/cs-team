package smb

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAclBackupChecksumRestore(t *testing.T) {
	oldDelay := aclFlushDelay
	aclFlushDelay = 0
	defer func() { aclFlushDelay = oldDelay; SetAclBackup(7, 24*time.Hour) }()
	aclJournalOn = false
	defer func() { aclJournalOn = true }()
	SetAclBackup(3, time.Minute)

	path := filepath.Join(t.TempDir(), ".smb-acl.json")
	s := newJSONAclStore(path)
	if err := s.Set("a.txt", Acl{Owner: "S-1-1-0"}); err != nil { // Datei entsteht, noch nichts zu sichern
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak1"); err == nil {
		t.Fatal("no backup before the file existed")
	}
	if err := s.Set("b.txt", Acl{Owner: "S-1-1-0"}); err != nil { // Backup mit nur a.txt
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak1"); err != nil {
		t.Fatal("backup 1 missing")
	}
	if err := s.Set("c.txt", Acl{Owner: "S-1-1-0"}); err != nil { // Abstand nicht erreicht: kein neues Backup
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak2"); err == nil {
		t.Fatal("interval not reached: no second backup yet")
	}
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(path+".bak1", old, old)
	if err := s.Set("d.txt", Acl{Owner: "S-1-1-0"}); err != nil { // rotiert: bak1 -> bak2, neues bak1 mit a,b,c
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak2"); err != nil {
		t.Fatal("rotation to bak2 missing")
	}
	st := AclFileInfo(path, true)
	if !st.OK || st.Entries != 4 || len(st.Backups) != 2 || st.Backups[0].Entries != 3 || st.Backups[1].Entries != 1 {
		t.Fatalf("status: %+v", st)
	}
	if _, err := os.Stat(path + ".sha256"); err != nil {
		t.Fatal("checksum file missing")
	}

	// Beschaedigung ausserhalb von cs-team (gueltiges JSON, anderer Inhalt): Pruefsumme schlaegt an
	if err := os.WriteFile(path, []byte(`{"x":{"Owner":"S-1-1-0"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := AclFileInfo(path, true); st.OK {
		t.Fatal("changed file must fail the check")
	}
	s2 := newJSONAclStore(path)
	if err := s2.Check(); err == nil {
		t.Fatal("changed file: store must stay closed (fail closed)")
	}
	if err := RestoreAclBackup(path, "bak1"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Check(); err != nil {
		t.Fatalf("after restore: %v", err)
	}
	if _, ok := s2.Lookup("c.txt"); !ok {
		t.Error("restored state holds a, b, c")
	}
	if _, ok := s2.Lookup("d.txt"); ok {
		t.Error("d.txt was set after backup 1")
	}
	if _, err := os.Stat(path + ".pre-restore"); err != nil {
		t.Error("the replaced file is kept as .pre-restore")
	}
	if RestoreAclBackup(path, "../x") == nil || RestoreAclBackup(filepath.Join(t.TempDir(), "other.json"), "bak1") == nil {
		t.Error("invalid name or unknown file must be refused")
	}
}

func TestAclBackupOffAndOldFile(t *testing.T) {
	oldDelay := aclFlushDelay
	aclFlushDelay = 0
	defer func() { aclFlushDelay = oldDelay; SetAclBackup(7, 24*time.Hour) }()
	aclJournalOn = false
	defer func() { aclJournalOn = true }()
	SetAclBackup(0, time.Hour)
	path := filepath.Join(t.TempDir(), ".smb-acl.json")
	// Datei aus einer Version ohne Pruefsumme: wird akzeptiert, die Summe entsteht beim ersten Speichern
	if err := os.WriteFile(path, []byte(`{"a":{"Owner":"S-1-1-0"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newJSONAclStore(path)
	if err := s.Check(); err != nil {
		t.Fatalf("file without checksum is accepted: %v", err)
	}
	s.Set("b", Acl{Owner: "S-1-1-0"})
	s.Set("c", Acl{Owner: "S-1-1-0"})
	if _, err := os.Stat(path + ".bak1"); err == nil {
		t.Error("Keep=0: no backups")
	}
	if _, err := os.Stat(path + ".sha256"); err != nil {
		t.Error("checksum written")
	}
}
