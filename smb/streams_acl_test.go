package smb

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

	"cs-team/store"
)

// Stream anlegen in einer Freigabe mit ACLs (Modus files): die Rechte der Hauptdatei gelten, nicht die eines
// Pfades "datei:strom" (0.84.0: vorher ACCESS_DENIED, auch fuer den Besitzer der Datei; Windows-Befehle wie
// Set-Content -Stream und Zone.Identifier scheiterten).
func TestStreamCreateWithACL(t *testing.T) {
	root := t.TempDir()
	srv := NewServer()
	srv.SetMac(true, "Xserve", false)
	defer srv.SetMac(false, "", false)
	srv.Store = store.NewMem()
	srv.UserInfo = func(_ context.Context, name string) (int, []int, bool) {
		if name != "alice" {
			return 0, nil, false
		}
		return 10005, []int{20001}, true
	}
	srv.Acl = newJSONAclStore(filepath.Join(t.TempDir(), "acl.json"))
	sh := &Share{Name: "s", Root: root, Mode: ShareFiles, Acl: srv.Acl}
	c := newConn(srv)
	c.sessions[1] = &session{authenticated: true, user: "alice"}
	c.trees[1] = &tree{root: root, sh: sh}
	t.Cleanup(c.closeAll)
	h := parsedHeader{cmd: cmdCreate, messageID: 1, treeID: 1, sessionID: 1}
	mk := func(name string, disp uint32) uint32 {
		r := c.handleCreate(reqCreate(1, 1, 1, name, disp, false), h)
		return binary.LittleEndian.Uint32(r[8:12])
	}
	if st := mk("doc.txt", 5); st != statusSuccess {
		t.Fatalf("Datei: %08x", st)
	}
	if st := mk("doc.txt:x", 5); st != statusSuccess {
		t.Fatalf("Strom anlegen als Besitzer: %08x", st)
	}
	if st := mk("doc.txt:x:$DATA", 1); st != statusSuccess {
		t.Fatalf("Strom wieder oeffnen: %08x", st)
	}
}

func TestTruncChain(t *testing.T) {
	mk := func(sz, next int) []byte {
		b := make([]byte, sz)
		binary.LittleEndian.PutUint32(b[0:4], uint32(next))
		return b
	}
	chain := append(append(mk(32, 32), mk(32, 32)...), mk(20, 0)...) // 84 Byte, drei Eintraege
	if out, ok := truncChain(chain, 100); !ok || len(out) != 84 {
		t.Fatalf("alles passt: %d %v", len(out), ok)
	}
	out, ok := truncChain(chain, 70)
	if !ok || len(out) != 64 || binary.LittleEndian.Uint32(out[32:36]) != 0 || binary.LittleEndian.Uint32(out[0:4]) != 32 {
		t.Fatalf("zwei Eintraege: %d %v", len(out), ok)
	}
	if _, ok := truncChain(chain, 31); ok {
		t.Fatal("erster Eintrag passt nicht: fit muss false sein")
	}
	if len(chain) != 84 || binary.LittleEndian.Uint32(chain[32:36]) != 32 {
		t.Fatal("Eingabe veraendert")
	}
}