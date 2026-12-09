package smb

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Messwerkzeug (nur mit CS_BENCH=1): Kosten von Delete/Rename im ACL-Speicher (Durchlauf aller Eintraege).
func TestBenchACLDelete(t *testing.T) {
	if os.Getenv("CS_BENCH") == "" {
		t.Skip("CS_BENCH=1 setzen")
	}
	old := aclFlushDelay
	aclFlushDelay = time.Hour
	defer func() { aclFlushDelay = old }()
	for _, n := range []int{20000, 100000, 200000} {
		s := newJSONAclStore(filepath.Join(t.TempDir(), ".smb-acl.json"))
		for i := 0; i < n; i++ {
			s.Set(fmt.Sprintf(`dir%d\sub%d\file%d.docx`, i%97, i%13, i), benchACL(i))
		}
		const m = 200
		t0 := time.Now()
		for i := 0; i < m; i++ { // Datei ohne eigenen Eintrag loeschen: passiert bei jeder geloeschten Datei
			s.Delete(fmt.Sprintf(`other\gone%d.txt`, i))
		}
		t.Logf("ACLs %7d: Delete einer Datei ohne Eintrag %v", n, (time.Since(t0) / m).Round(time.Microsecond))
		t0 = time.Now()
		s.Rename(`dir1\sub1`, `dir1\renamed`)
		t.Logf("ACLs %7d: Rename eines Ordners %v", n, time.Since(t0).Round(time.Millisecond))
	}
}
