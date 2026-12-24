package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDriveRoot: a whole drive (Windows "C:\", Unix "/") can be a share, and nothing outside of a share is reached
func TestDriveRoot(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o666)
	root := filepath.VolumeName(dir) + string(filepath.Separator)
	if p, ok := resolvePath(root, "a.txt"); !ok || p != root+"a.txt" {
		t.Errorf("drive root: %q %v", p, ok)
	}
	if p, ok := resolvePath(root, ""); !ok || p != root {
		t.Errorf("root itself: %q %v", p, ok)
	}
	for _, x := range []struct {
		p, dir string
		want   bool
	}{{"/a", "/a", true}, {"/a/b", "/a", true}, {"/ab", "/a", false}, {"/a", "/", true}, {"/", "/a", false}} {
		if got := inDir(filepath.FromSlash(x.p), filepath.FromSlash(x.dir)); got != x.want {
			t.Errorf("inDir(%s, %s) = %v", x.p, x.dir, got)
		}
	}
}
