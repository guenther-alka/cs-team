package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotWriter(t *testing.T) {
	p := filepath.Join(t.TempDir(), "team.log")
	w, err := newRotWriter(p, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { w.mu.Lock(); w.f.Close(); w.mu.Unlock() }()
	line := strings.Repeat("x", 39) + "\n" // 40 Byte
	for i := 0; i < 10; i++ {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{p, p + ".1", p + ".2"} {
		st, err := os.Stat(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if st.Size() > 100 {
			t.Fatalf("%s: %d Byte > Grenze", f, st.Size())
		}
	}
	if _, err := os.Stat(p + ".3"); err == nil {
		t.Fatal("zu viele Sicherungen")
	}
}
