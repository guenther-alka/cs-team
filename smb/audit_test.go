package smb

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestAuditor(t *testing.T) *Auditor {
	t.Helper()
	a, err := NewAuditor(filepath.Join(t.TempDir(), "audit"))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAuditorNil(t *testing.T) {
	var a *Auditor
	a.Log(AuditEvent{Op: "login"})
	a.SetConfig(AuditConfig{On: true})
	a.Close()
	if _, _, _, err := a.Query(AuditQuery{}); err == nil {
		t.Fatal("nil auditor must report an error from Query")
	}
}

func TestAuditConfigWanted(t *testing.T) {
	c := AuditConfig{On: true, Login: true, Delete: true}
	cases := []struct {
		op, res string
		want    bool
	}{
		{"login", "ok", true}, {"write", "ok", false}, {"delete", "ok", true}, {"rename", "ok", true},
		{"read", "ok", false}, {"acl", "ok", false}, {"acl", "denied", true}, {"read", "fail", true},
	}
	for _, x := range cases {
		if got := c.wanted(x.op, x.res); got != x.want {
			t.Errorf("wanted(%s,%s)=%v, want %v", x.op, x.res, got, x.want)
		}
	}
	c.FailOnly = true
	if c.wanted("login", "ok") || !c.wanted("login_fail", "fail") {
		t.Error("FailOnly: only failures")
	}
	if (AuditConfig{}).wanted("login_fail", "fail") {
		t.Error("audit off: nothing")
	}
}

func TestAuditorWriteQuery(t *testing.T) {
	a := newTestAuditor(t)
	a.SetConfig(AuditConfig{On: true, Login: true, Write: true, Delete: true, ACL: true})
	now := time.Now()
	a.Log(AuditEvent{User: "me", IP: "1.2.3.4", Share: "share", Op: "login", Result: "ok"})
	a.Log(AuditEvent{User: "me", Share: "share", Op: "create", Path: `dir\a.txt`, Result: "ok"})
	a.Log(AuditEvent{User: "conny", Share: "share", Op: "rename", Path: `dir\a.txt`, Dest: `dir\b.txt`, Result: "ok"})
	a.Log(AuditEvent{User: "conny", Share: "other", Op: "open", Path: "x\ny", Result: "denied"})
	a.Log(AuditEvent{User: "me", Op: "read", Path: "r", Result: "ok"}) // Read aus: nicht geschrieben
	a.Close()
	rows, total, trunc, err := a.Query(AuditQuery{})
	if err != nil || trunc || total != 4 || len(rows) != 4 {
		t.Fatalf("all: total=%d rows=%d trunc=%v err=%v", total, len(rows), trunc, err)
	}
	if rows[0].Op != "open" || rows[3].Op != "login" {
		t.Errorf("newest first: %v", rows)
	}
	if rows[1].Path != "dir/b.txt" && rows[1].Dest != "dir/b.txt" {
		t.Errorf("slash paths: %+v", rows[1])
	}
	if rows[0].Path != "x\ny" {
		t.Errorf("control characters survive JSON: %q", rows[0].Path)
	}
	for name, q := range map[string]AuditQuery{
		"user":  {User: "CON"},
		"op":    {Ops: []string{"create", "rename"}},
		"share": {Share: "OTHER"},
		"text":  {Text: "b.txt"},
		"fail":  {FailOnly: true},
	} {
		r, n, _, _ := a.Query(q)
		want := map[string]int{"user": 2, "op": 2, "share": 1, "text": 1, "fail": 1}[name]
		if n != want || len(r) != want {
			t.Errorf("%s: got %d, want %d", name, n, want)
		}
	}
	if r, n, _, _ := a.Query(AuditQuery{Limit: 2, Offset: 3}); n != 4 || len(r) != 1 {
		t.Errorf("paging: n=%d rows=%d", n, len(r))
	}
	if r, n, _, _ := a.Query(AuditQuery{From: now.Add(time.Hour), To: now.Add(2 * time.Hour)}); n != 0 || len(r) != 0 {
		t.Errorf("time window: %d", n)
	}
	days, size := a.Files()
	if len(days) != 1 || size == 0 {
		t.Errorf("files: %v %d", days, size)
	}
}

func TestAuditorPurgeAndOverflow(t *testing.T) {
	a := newTestAuditor(t)
	old := auditFile(a.dir, time.Now().AddDate(0, 0, -100))
	keep := auditFile(a.dir, time.Now().AddDate(0, 0, -5))
	for _, f := range []string{old, keep} {
		if err := os.WriteFile(f, []byte("{}\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	a.SetConfig(AuditConfig{On: true, Login: true, Keep: 30})
	if _, err := os.Stat(old); err == nil {
		t.Error("100 day old file must be removed with Keep=30")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("5 day old file must stay")
	}
	a.Close()
	// Puffer voll: nie blockieren, verworfene zaehlen
	b := &Auditor{ch: make(chan AuditEvent, 1), cfg: AuditConfig{On: true, Login: true}}
	for i := 0; i < 5; i++ {
		b.Log(AuditEvent{Op: "login", Result: "ok"})
	}
	if b.Dropped() != 4 {
		t.Errorf("dropped=%d, want 4", b.Dropped())
	}
}

func TestAuditorSetDir(t *testing.T) {
	a := newTestAuditor(t)
	a.SetConfig(AuditConfig{On: true, Login: true})
	a.Log(AuditEvent{User: "a", Op: "login", Result: "ok"})
	time.Sleep(100 * time.Millisecond)
	nd := filepath.Join(t.TempDir(), "neu", "audit")
	if err := a.SetDir(nd); err != nil {
		t.Fatal(err)
	}
	if a.Dir() != nd {
		t.Fatalf("dir %q", a.Dir())
	}
	a.Log(AuditEvent{User: "b", Op: "login", Result: "ok"})
	a.Close()
	if rows, n, _, _ := a.Query(AuditQuery{}); n != 1 || rows[0].User != "b" {
		t.Errorf("new folder holds only the new events: %d %v", n, rows)
	}
	if _, err := os.Stat(a.def); err != nil {
		t.Error("old folder stays")
	}
	b := newTestAuditor(t)
	defer b.Close()
	if err := b.SetDir(""); err != nil || b.Dir() != b.DefaultDir() {
		t.Error("empty = default")
	}
	f := filepath.Join(t.TempDir(), "datei")
	os.WriteFile(f, []byte("x"), 0o600)
	if err := b.SetDir(filepath.Join(f, "sub")); err == nil {
		t.Error("a folder below a file must fail")
	}
}
