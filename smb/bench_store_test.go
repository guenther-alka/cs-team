package smb

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Messwerkzeuge (nur mit CS_BENCH=1): Groessenordnungen von ACL-Datei und Audit-Log.
//   CS_BENCH=1 go test ./smb -run 'BenchACLFile|BenchAudit' -v -timeout 30m

func heapMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

func benchACL(i int) Acl {
	return Acl{Owner: "S-1-5-21-111-222-333-10005", Group: "S-1-5-21-111-222-333-1000010002", Aces: []Ace{
		{Type: Allow, Subject: "S-1-5-21-111-222-333-10005", Rights: RightRead | RightWrite, Flags: FlagObjectInherit | FlagContainerInherit, Mask: 0x1f01ff},
		{Type: Allow, Subject: "S-1-5-21-111-222-333-1000010002", Rights: RightRead, Mask: 0x1200a9},
		{Type: Deny, Subject: "S-1-5-21-111-222-333-10099", Rights: RightWrite, Mask: 0x120116},
	}}
}

func TestBenchACLFile(t *testing.T) {
	if os.Getenv("CS_BENCH") == "" {
		t.Skip("CS_BENCH=1 setzen")
	}
	old := aclFlushDelay
	aclFlushDelay = 300 * time.Millisecond // Tests setzen 0 (sofort schreiben); hier der Betriebswert
	defer func() { aclFlushDelay = old }()
	for _, n := range []int{20000, 100000, 200000} {
		dir := t.TempDir()
		p := filepath.Join(dir, ".smb-acl.json")
		base := heapMB()
		s := newJSONAclStore(p)
		t0 := time.Now()
		for i := 0; i < n; i++ { // mit Write-behind, wie bei vielen Aenderungen hintereinander
			if err := s.Set(fmt.Sprintf(`dir%d\sub%d\file%d.docx`, i%97, i%13, i), benchACL(i)); err != nil {
				t.Fatal(err)
			}
		}
		tSet := time.Since(t0)
		t0 = time.Now()
		if err := s.Flush(); err != nil {
			t.Fatal(err)
		}
		tFlush := time.Since(t0)
		fi, _ := os.Stat(p)
		heapFull := heapMB() - base

		// eine einzelne Aenderung: Kosten des Schreibens der ganzen Datei, und wie lange ACL-Abfragen dabei warten
		var maxWait atomic.Int64
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				t1 := time.Now()
				s.Lookup(fmt.Sprintf(`dir%d\sub%d\file%d.docx`, i%97, i%13, i))
				if d := int64(time.Since(t1)); d > maxWait.Load() {
					maxWait.Store(d)
				}
			}
		}()
		time.Sleep(50 * time.Millisecond)
		maxWait.Store(0)
		s.Set(`dir1\sub1\neu.docx`, benchACL(0))
		t0 = time.Now()
		s.Flush()
		tOne := time.Since(t0)
		close(stop)
		wg.Wait()

		// Laden nach Neustart (Pruefsumme + JSON)
		aclRegMu.Lock()
		delete(aclReg, p)
		aclRegMu.Unlock()
		s2 := newJSONAclStore(p)
		t0 = time.Now()
		if err := s2.Check(); err != nil {
			t.Fatal(err)
		}
		tLoad := time.Since(t0)
		t.Logf("ACLs %7d: Datei %6.1f MB | %d Set mit Write-behind %v, Flush %v | 1 Aenderung + Flush %v, laengste Wartezeit einer Abfrage %v | Laden %v | RAM +%.0f MB",
			n, float64(fi.Size())/(1<<20), n, tSet.Round(time.Millisecond), tFlush.Round(time.Millisecond), tOne.Round(time.Millisecond),
			time.Duration(maxWait.Load()).Round(time.Millisecond), tLoad.Round(time.Millisecond), heapFull)
		s, s2 = nil, nil
	}
}

func TestBenchAudit(t *testing.T) {
	if os.Getenv("CS_BENCH") == "" {
		t.Skip("CS_BENCH=1 setzen")
	}
	dir := t.TempDir()
	a, err := NewAuditor(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.SetConfig(AuditConfig{On: true, Login: true, Write: true, Delete: true, ACL: true, Read: true})
	const n = 1000000
	t0 := time.Now()
	for i := 0; i < n; i++ {
		for len(a.ch) > auditQueue/2 { // Erzeuger bremsen, damit nichts verworfen wird (Messung des Schreibers)
			runtime.Gosched()
		}
		a.Log(AuditEvent{User: fmt.Sprintf("user%d", i%50), IP: "192.168.2.50", Share: "data", Op: "read", Path: fmt.Sprintf(`dir%d/sub/file%d.docx`, i%97, i), Result: "ok"})
	}
	a.Close()
	tw := time.Since(t0)
	days, size := a.Files()
	t.Logf("Schreiben: %d Ereignisse in %v (%.0f/s), %d Tagesdateien, %.0f MB, verworfen %d", n, tw.Round(time.Millisecond), float64(n)/tw.Seconds(), len(days), float64(size)/(1<<20), a.Dropped())

	a2, _ := NewAuditor(dir)
	a2.SetConfig(AuditConfig{On: true})
	base := heapMB()
	for _, c := range []struct {
		name string
		q    AuditQuery
	}{
		{"ohne Filter (alle Treffer)", AuditQuery{}},
		{"Benutzer user7 (2 %)", AuditQuery{User: "user7"}},
		{"Text file99999 (selten)", AuditQuery{Text: "file99999"}},
	} {
		t1 := time.Now()
		rows, total, trunc, err := a2.Query(c.q)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Abfrage %-28s: %v, Treffer %d, Zeilen %d, gekuerzt %v, RAM +%.0f MB", c.name, time.Since(t1).Round(time.Millisecond), total, len(rows), trunc, heapMB()-base)
	}
}
