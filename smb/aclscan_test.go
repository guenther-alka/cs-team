package smb

import (
	"path/filepath"
	"testing"
)

func TestAclScanHelpers(t *testing.T) {
	dom := "S-1-5-21-1-2-3"
	if id, g, ok := SIDAccount(dom, UserSID(dom, 10005)); !ok || g || id != 10005 {
		t.Fatalf("user sid: %v %v %v", id, g, ok)
	}
	if id, g, ok := SIDAccount(dom, GroupSID(dom, 10002)); !ok || !g || id != 10002 {
		t.Fatalf("group sid: %v %v %v", id, g, ok)
	}
	for _, s := range []string{EveryoneSID, "S-1-5-32-544", "S-1-5-21-9-9-9-1000", dom + "-x", dom} {
		if _, _, ok := SIDAccount(dom, s); ok {
			t.Fatalf("%s must not be an own account", s)
		}
	}
	if SIDOf(dom, 7, false) != UserSID(dom, 7) || SIDOf(dom, 7, true) != GroupSID(dom, 7) {
		t.Fatal("SIDOf")
	}
	if RightsText(RightRead|RightWrite) != "read,write" || RightsText(0) != "-" {
		t.Fatal("RightsText")
	}
}

func TestAclDump(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".smb-acl.json")
	if _, _, err := AclDump(p); err == nil {
		t.Fatal("unknown file must fail")
	}
	s := newJSONAclStore(p)
	if err := s.Set("a/b.txt", Acl{Owner: "S-1-1-0", Aces: []Ace{{Type: Allow, Subject: "S-1-1-0", Rights: RightRead}}}); err != nil {
		t.Fatal(err)
	}
	m, fold, err := AclDump(p)
	if err != nil || fold || len(m) != 1 || len(m["a/b.txt"].Aces) != 1 {
		t.Fatalf("dump: %v %v %v", m, fold, err)
	}
	m["x"] = Acl{} // Kopie: darf den Speicher nicht veraendern
	if m2, _, _ := AclDump(p); len(m2) != 1 {
		t.Fatal("dump is not a copy")
	}
}
