package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// .zfs: nur in der Wurzel und nur mit Snaps; unter illumos fehlt .zfs in readdir, hier ist es ein echter Ordner
func TestShareSnaps(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".zfs", "snapshot"), 0o755)
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	has := func(l []string) bool {
		for _, n := range l {
			if n == ".zfs" {
				return true
			}
		}
		return false
	}
	on := &Share{Root: dir, Snaps: true}
	if l, _ := shareDirNames(on, dir); !has(l) {
		t.Fatal(".zfs fehlt")
	}
	if l, _ := shareDirNames(on, filepath.Join(dir, "sub")); has(l) {
		t.Fatal(".zfs im Unterordner")
	}
	if !isZFSDir(".ZFS") || !isZFSDir(`.zfs\snapshot\x`) || isZFSDir("a.zfs") || isZFSDir(`sub\.zfs`) {
		t.Fatal("isZFSDir")
	}
	if l, _ := shareDirNames(&Share{Root: dir}, dir); has(l) {
		t.Fatal(".zfs ohne Snaps")
	}
	if p := snapPath(dir, `.zfs\snap1\a`); p != filepath.Join(dir, ".zfs", "snapshot", "snap1", "a") || snapPath(dir, ".ZFS") != filepath.Join(dir, ".zfs", "snapshot") {
		t.Fatal("snapPath", p)
	}
	srv := NewServer()
	srv.ShareName, srv.ShareRoot = "share", dir
	srv.SetPrimarySnaps(true)
	if !srv.lookupShare("share").Snaps {
		t.Fatal("SetPrimarySnaps")
	}
}
