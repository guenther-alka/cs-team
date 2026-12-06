package smb

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHiddenExtend(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"$EXTEND", "a.txt", "sub"} {
		os.Mkdir(filepath.Join(dir, n), 0o755)
	}
	os.Mkdir(filepath.Join(dir, "sub", "$EXTEND"), 0o755)
	l, _ := shareDirNames(&Share{Root: dir}, dir)
	for _, n := range l {
		if n == "$EXTEND" {
			t.Fatal("$EXTEND sichtbar an der Wurzel")
		}
	}
	if len(l) != 4 { // . .. a.txt sub
		t.Fatalf("Wurzel: %v", l)
	}
	if l, _ := shareDirNames(&Share{Root: dir}, filepath.Join(dir, "sub")); len(l) != 3 { // . .. $EXTEND (nur an der Wurzel versteckt)
		t.Fatalf("Unterordner: %v", l)
	}
	if !isHiddenRoot(`.$extend\quota`) || !isHiddenRoot("$Extend") || isHiddenRoot("extend") {
		t.Fatal("isHiddenRoot")
	}
}

func TestLockTotalCap(t *testing.T) {
	lt := &lockTable{m: map[string][]brl{}}
	of := &openFile{}
	for i := 0; i < maxLocksTotal; i++ {
		if !lt.lock("f", of, uint64(i*2), uint64(i*2+1), true) {
			t.Fatalf("Sperre %d abgelehnt", i)
		}
	}
	if lt.lock("f", of, 1<<40, 1<<40+1, true) {
		t.Fatal("Obergrenze greift nicht")
	}
	lt.releaseOwner(of)
	if lt.n != 0 || !lt.lock("f", of, 0, 1, true) {
		t.Fatalf("nach Freigabe n=%d", lt.n)
	}
}
