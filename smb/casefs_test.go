package smb

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAclStoreCaseFold(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "acl.json")
	s := newJSONAclStore(p)
	deny := Acl{Owner: "S-1-5-21-1-2-3-10000"}
	if err := s.Set(`Dir\CaseSec.txt`, deny); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(`dir\casesec.TXT`); ok {
		t.Fatal("case-sensitive store matched another spelling")
	}
	s.setFold(true) // vorhandener Schluessel wird umgerechnet
	for _, n := range []string{`Dir\CaseSec.txt`, `DIR\CASESEC.TXT`, `dir/casesec.txt`} {
		if a, ok := s.Lookup(n); !ok || a.Owner != deny.Owner {
			t.Fatalf("folded lookup %q missed", n)
		}
	}
	// Neuladen aus der Datei (alte Schreibweise gespeichert) mit fold
	s2 := newJSONAclStore(p)
	s2.setFold(true)
	if _, ok := s2.Lookup(`DIR\CASESEC.TXT`); !ok {
		t.Fatal("reload + fold missed")
	}
	// Rename/Delete in anderer Schreibweise
	if err := s2.Rename(`dir`, `Neu`); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Lookup(`NEU\casesec.txt`); !ok {
		t.Fatal("rename with other case lost entry")
	}
	if err := s2.Delete(`neu\CASESEC.txt`); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Lookup(`Neu\CaseSec.txt`); ok {
		t.Fatal("delete with other case left entry")
	}
}

func TestCaseInsensitiveFSProbe(t *testing.T) {
	d := t.TempDir()
	ci := caseInsensitiveFS(d)
	if runtime.GOOS == "windows" && !ci {
		t.Fatal("NTFS temp dir reported case-sensitive")
	}
	if runtime.GOOS == "linux" && ci {
		t.Fatal("linux temp dir reported case-insensitive")
	}
	if es, _ := os.ReadDir(d); len(es) != 0 {
		t.Fatalf("probe left %d files", len(es))
	}
}
