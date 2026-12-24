package smb

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestHostNames: second names of a file (8.3, "dir::$INDEX_ALLOCATION") must not lead past the ACL of the real name.
func TestHostNames(t *testing.T) {
	root := t.TempDir()
	sec := filepath.Join(root, "secret folder")
	os.Mkdir(sec, 0o777)
	f := filepath.Join(sec, "very secret file.txt")
	if err := os.WriteFile(f, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	p, _ := syscall.UTF16PtrFromString(f)
	b := make([]uint16, 1024)
	n, _ := syscall.GetShortPathName(p, &b[0], 1024)
	short := syscall.UTF16ToString(b[:n])
	sf, sd := filepath.Base(short), filepath.Base(filepath.Dir(short))
	for _, x := range []struct {
		path string
		ok   bool
	}{
		{`secret folder\very secret file.txt`, true},
		{`SECRET FOLDER\Very Secret File.TXT`, true},
		{`secret folder\new~1.txt`, true},
		{`secret folder::$INDEX_ALLOCATION\very secret file.txt`, false},
		{`secret folder:$I30:$INDEX_ALLOCATION\very secret file.txt`, false},
		{`secret folder\very secret file.txt::$DATA`, false},
		{`secret folder\` + sf, sf == "very secret file.txt"},
		{sd + `\very secret file.txt`, sd == "secret folder"},
	} {
		if _, ok := resolvePath(root, x.path); ok != x.ok {
			t.Errorf("%s: %v", x.path, ok)
		}
	}
	if sf == "very secret file.txt" {
		t.Log("this volume has no 8.3 names, that part was not tested")
	}
}

// TestHostStreamNames: without macOS support a stream name must not reach Windows either
func TestHostStreamNames(t *testing.T) {
	for _, n := range []string{"a.txt::$DATA", "a.txt:x", "a?b", "a*b", "a|b", "a<b"} {
		if st := nameFailStatus(n); st != statusObjectNameInvalid {
			t.Errorf("%s: %#x", n, st)
		}
	}
}
