package smb

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// an explicit "Everyone" entry (restore) is removed from .csteam and its content
func TestSecureCsteamWindows(t *testing.T) {
	d := filepath.Join(t.TempDir(), ".csteam")
	os.MkdirAll(d, 0o700)
	f := filepath.Join(d, "acl.json")
	os.WriteFile(f, []byte("{}"), 0o600)
	exec.Command("icacls", d, "/grant", "*S-1-1-0:(OI)(CI)F").Run()
	exec.Command("icacls", f, "/grant", "*S-1-1-0:F").Run()
	secureCsteam(f)
	var out string
	for i := 0; i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
		a, _ := exec.Command("icacls", d, "/save", filepath.Join(filepath.Dir(d), "a.txt"), "/T").CombinedOutput()
		_ = a
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(d), "a.txt"))
		out = strings.ReplaceAll(string(b), "\x00", "")
		if strings.Contains(out, "acl.json") && !strings.Contains(out, ";;;WD)") {
			return
		}
	}
	t.Fatalf("Everyone still there: %s", out)
}