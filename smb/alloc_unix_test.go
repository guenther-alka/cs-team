//go:build linux || freebsd || solaris || illumos || darwin

package smb

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Sparse-Datei: AllocationSize folgt dem belegten Platz, nicht der Dateigroesse.
func TestAllocSizeSparse(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sp.bin")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(100 << 20); err != nil {
		t.Skip("truncate:", err)
	}
	if _, err := f.WriteAt(make([]byte, 0), 0); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1<<20)
	for i := range buf {
		buf[i] = byte(i*7 + 1)
	}
	if _, err := f.WriteAt(buf, 99<<20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(p, old, old)
	fi, _ := os.Stat(p)
	if d, ok := diskBytes(fi); !ok || d >= uint64(fi.Size())/2 {
		t.Skipf("Dateisystem legt keine Loecher an (belegt %d von %d)", d, fi.Size())
	}
	a := allocSize(fi)
	if a < 1<<20 || a > 8<<20 {
		t.Fatalf("allocSize %d, erwartet etwa 1 MB bei 100 MB Dateigroesse", a)
	}
}

// Voll beschriebene Datei: AllocationSize = Dateigroesse auf 4K gerundet, nie kleiner als belegt-gerundet.
func TestAllocSizeFull(t *testing.T) {
	p := filepath.Join(t.TempDir(), "full.bin")
	data := make([]byte, 100000)
	for i := range data {
		data[i] = byte(i*31 + 5)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if a := allocSize(fi); a != 102400 {
		t.Fatalf("allocSize %d, erwartet 102400", a)
	}
}

// Frisch geschriebene Datei mit noch nicht gezaehlten Bloecken (ZFS vor dem Sync): voller Wert, nicht 0.
func TestAllocSizeFreshZeroBlocks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new.bin")
	f, _ := os.Create(p)
	_ = f.Truncate(1 << 20) // nur Loch, st_blocks = 0, mtime jetzt
	f.Close()
	fi, _ := os.Stat(p)
	if d, ok := diskBytes(fi); !ok || d != 0 {
		t.Skip("Dateisystem belegt Bloecke fuer Loecher")
	}
	if a := allocSize(fi); a != 1<<20 {
		t.Fatalf("allocSize %d, erwartet 1048576 (junge Datei)", a)
	}
}
