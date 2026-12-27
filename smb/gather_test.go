package smb

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// gatherFile: file of n records of 1 MB; the record size is faked, the test file system rarely has one
func gatherFile(t *testing.T, n int) (*os.File, []byte) {
	t.Helper()
	old := recordOf
	t.Cleanup(func() { recordOf = old })
	recordOf = func(f *os.File) (int64, int64) { fi, _ := f.Stat(); return 1 << 20, fi.Size() }
	want := make([]byte, n<<20)
	rand.New(rand.NewSource(1)).Read(want)
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, want, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, want
}

func checkFile(t *testing.T, f *os.File, want []byte) {
	t.Helper()
	got, err := os.ReadFile(f.Name())
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("file differs (%v), %d of %d bytes", err, len(got), len(want))
	}
}

// Pieces sent together (macOS) end up in the file, in every order, also mixed between records
func TestGatherPieces(t *testing.T) {
	for _, piece := range []int{256 << 10, 512 << 10, 128 << 10, 300 << 10} {
		f, want := gatherFile(t, 8)
		rnd := rand.New(rand.NewSource(2))
		rnd.Read(want)
		var g gather
		var offs []int
		for r := 0; r < 8; r++ {
			for o := 0; o < 1<<20; o += piece {
				offs = append(offs, r<<20+o)
			}
		}
		rnd.Shuffle(len(offs), func(i, j int) { offs[i], offs[j] = offs[j], offs[i] })
		var wg sync.WaitGroup
		for _, o := range offs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				end := min(o+piece, (o>>20+1)<<20)
				if err := g.writeAt(f, append([]byte{}, want[o:end]...), int64(o)); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		checkFile(t, f, want)
		if len(g.recs) != 0 {
			t.Fatalf("%d records left over", len(g.recs))
		}
	}
}

// A client that sends one piece at a time must not wait for every write
func TestGatherSingleWriter(t *testing.T) {
	f, want := gatherFile(t, 32)
	rand.New(rand.NewSource(3)).Read(want)
	var g gather
	start := time.Now()
	for o := 0; o < len(want); o += 256 << 10 {
		if err := g.writeAt(f, want[o:o+256<<10], int64(o)); err != nil {
			t.Fatal(err)
		}
	}
	if g.penalty < gatherSkip {
		t.Errorf("penalty %d after 128 single writes", g.penalty)
	}
	t.Logf("128 single writes: %v", time.Since(start))
	checkFile(t, f, want)
}

// The answer to a write means: the data is in the file. Overlapping writes keep their order.
func TestGatherVisibleAndOverlap(t *testing.T) {
	f, want := gatherFile(t, 1)
	old := gatherWait
	gatherWait = 200 * time.Millisecond
	defer func() { gatherWait = old }()
	var g gather
	a, b := bytes.Repeat([]byte{1}, 256<<10), bytes.Repeat([]byte{2}, 256<<10)
	first := make(chan error, 1)
	go func() { first <- g.writeAt(f, a, 0) }()
	for {
		g.mu.Lock()
		n := len(g.recs)
		g.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := g.writeAt(f, b, 128<<10); err != nil { // overlaps the waiting piece
		t.Fatal(err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	copy(want, a)
	copy(want[128<<10:], b)
	checkFile(t, f, want)
}

// Errors reach every writer of the record; nothing is joined at the end of the file or across records
func TestGatherErrorsAndEdges(t *testing.T) {
	f, want := gatherFile(t, 2)
	var g gather
	piece := make([]byte, 512<<10)
	for _, off := range []int64{2 << 20, 2<<20 + 512<<10, 768 << 10} {
		if err := g.writeAt(f, piece, off); err != nil {
			t.Fatal(err)
		}
	}
	want = append(want, make([]byte, 1<<20)...)
	copy(want[768<<10:], piece)
	checkFile(t, f, want)
	if g.penalty != 0 {
		t.Error("these writes must not wait")
	}
	ro, err := os.Open(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	errs := make(chan error, 2)
	for _, off := range []int64{0, 512 << 10} {
		go func() { errs <- g.writeAt(ro, piece, off) }()
	}
	for i := 0; i < 2; i++ {
		if <-errs == nil {
			t.Error("write to a read-only handle must fail")
		}
	}
}
