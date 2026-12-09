package smb

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// 0.83.4: eine vorhandene, aber kaputte ACL-Datei darf nie wie "keine ACLs" behandelt werden
// (fail closed), und das naechste Set darf sie nicht ueberschreiben.
func TestACLStoreCorruptFileFailsClosed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acl.json")
	bad := []byte(`{"a.txt": {"Aces": [ BROKEN`)
	if err := os.WriteFile(p, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newJSONAclStore(p)
	if err := s.Check(); err == nil {
		t.Fatal("Check: expected an error for a corrupt file")
	}
	fi, _ := os.Stat(p)
	if _, err := s.Get("a.txt", fi, "S-1-5-18", "S-1-5-18"); err == nil {
		t.Error("Get must fail, not fall back to the mode ACL")
	}
	if _, ok := s.Lookup("a.txt"); ok {
		t.Error("Lookup must not report an entry")
	}
	if err := s.Set("b.txt", Acl{}); err == nil {
		t.Error("Set must fail on a corrupt file")
	}
	if err := s.Delete("a.txt"); err == nil {
		t.Error("Delete must fail on a corrupt file")
	}
	if err := s.Rename("a.txt", "c.txt"); err == nil {
		t.Error("Rename must fail on a corrupt file")
	}
	if got, _ := os.ReadFile(p); string(got) != string(bad) {
		t.Errorf("the corrupt file was overwritten: %q", got)
	}
}

func TestACLStoreMissingFileIsEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "acl.json")
	s := newJSONAclStore(p)
	if err := s.Check(); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if err := s.Set("x", Acl{Owner: "S-1-5-32-544"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("mode of the ACL file: %v %v (want 0600)", fi.Mode().Perm(), err)
		}
	}
	s2 := newJSONAclStore(p)
	if a, ok := s2.Lookup("x"); !ok || a.Owner != "S-1-5-32-544" {
		t.Errorf("reload: %v %v", a, ok)
	}
}

func TestACLStoreLimits(t *testing.T) {
	s := newJSONAclStore(filepath.Join(t.TempDir(), "acl.json"))
	if err := s.Set("many", Acl{Aces: make([]Ace, maxAcesPerAcl+1)}); err == nil {
		t.Error("an ACL with too many entries must be refused")
	}
	if err := s.Set("ok", Acl{Aces: make([]Ace, maxAcesPerAcl)}); err != nil {
		t.Errorf("limit itself must pass: %v", err)
	}
	s.mu.Lock()
	for i := 0; len(s.m) < maxAclEntries; i++ {
		s.m["f"+strconv.Itoa(i)] = Acl{}
	}
	s.mu.Unlock()
	if err := s.Set("one-more", Acl{Owner: "S-1-5-32-544"}); err == nil {
		t.Error("the limit of stored ACLs must be enforced")
	}
	if err := s.Set("ok", Acl{Owner: "S-1-5-32-544"}); err != nil { // vorhandenen Eintrag aendern bleibt erlaubt
		t.Errorf("changing an existing entry: %v", err)
	}
}
