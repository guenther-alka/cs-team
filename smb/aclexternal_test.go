package smb

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAclExternalChange(t *testing.T) {
	ce, st, fd := aclCheckEvery, aclSettle, aclFlushDelay
	aclCheckEvery, aclSettle, aclFlushDelay = 10*time.Millisecond, 50*time.Millisecond, 0
	defer func() { aclCheckEvery, aclSettle, aclFlushDelay = ce, st, fd }()

	p := filepath.Join(t.TempDir(), ".csteam", "acl.json")
	s := newJSONAclStore0(p)
	a := Acl{Owner: "S-1-5-21-1-2-3-500", Protected: true, Aces: []Ace{{Subject: "S-1-1-0", Mask: 1}}}
	if err := s.Set("a.txt", a); err != nil {
		t.Fatal(err)
	}
	// a "restore": another state of the same store, written by someone else
	q := filepath.Join(t.TempDir(), ".csteam", "acl.json")
	o := newJSONAclStore0(q)
	o.Set("b.txt", a)
	b, _ := os.ReadFile(q)
	os.Remove(p + ".journal")
	os.Remove(p + ".sha256")
	os.WriteFile(p, b, 0o600)

	// own changes are not written over the foreign file
	s.Set("c.txt", a)
	if now, _ := os.ReadFile(p); string(now) != string(b) {
		t.Fatal("foreign file overwritten")
	}
	for i := 0; i < 100; i++ {
		time.Sleep(20 * time.Millisecond)
		if _, ok := s.Lookup("b.txt"); ok {
			break
		}
	}
	if _, ok := s.Lookup("b.txt"); !ok {
		t.Fatalf("not read again (%s)", s.ext)
	}
	if _, ok := s.Lookup("a.txt"); ok {
		t.Fatal("old entry still there")
	}

	// a damaged file is not taken over, the previous ACLs stay
	os.WriteFile(p, []byte(`{"x":`), 0o600)
	os.Remove(p + ".sha256")
	for i := 0; i < 20; i++ {
		time.Sleep(20 * time.Millisecond)
		s.Lookup("b.txt")
	}
	if _, ok := s.Lookup("b.txt"); !ok || s.ext == "" {
		t.Fatalf("previous ACLs lost or no warning: %q", s.ext)
	}
}
