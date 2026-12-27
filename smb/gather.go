package smb

// gather.go (0.88.1): join the pieces of a record into one file write. macOS sends 1 MB as four writes of 256 KB at
// once, the Linux client over SMB Direct as two of 512 KB. Overwriting a ZFS file with recordsize=1M piece by piece
// makes ZFS read the old record first (video files: half of the write speed is lost).
// Pieces that arrive together wait for each other, at most gatherWait; every request is answered only after its data
// has been written. If the rest does not come (client sends one piece at a time, slow network), the file goes on
// without waiting for a while.

import (
	"os"
	"sort"
	"sync"
	"time"
)

const (
	gatherMin     = 64 << 10 // smaller writes are not video data
	gatherMax     = 16 << 20 // largest record
	gatherSkip    = 64       // writes without waiting after a record that stayed incomplete; doubles up to gatherSkipMax
	gatherSkipMax = 512
)

var gatherWait = 5 * time.Millisecond

type gatherPart struct {
	off int64
	b   []byte
}

// gatherRec: a record that is being collected
type gatherRec struct {
	parts []gatherPart
	have  int64
	full  chan struct{} // closed when done or when the first writer shall stop waiting
	done  chan struct{} // closed after the write
	err   error
}

// gather: state of an open file
type gather struct {
	mu      sync.Mutex
	recs    map[int64]*gatherRec // key: offset of the record
	skip    int                  // writes still to go without waiting
	misses  int                  // incomplete records in a row
	penalty int
}

// writeAt: like f.WriteAt, but pieces of one record that are on their way together become one write.
// b must stay unchanged until writeAt returns.
func (g *gather) writeAt(f *os.File, b []byte, off int64) error {
	n := int64(len(b))
	if n < gatherMin || n >= gatherMax {
		_, err := f.WriteAt(b, off)
		return err
	}
	rec, size := recordOf(f)
	start := int64(0)
	if rec > 0 {
		start = off / rec * rec
	}
	// only inside one existing record: a new record at the end of the file needs no reading
	if n >= rec || rec > gatherMax || off+n > start+rec || start+rec > size {
		_, err := f.WriteAt(b, off)
		return err
	}

	g.mu.Lock()
	r := g.recs[start]
	if r != nil && r.overlaps(off, n) { // written twice at once: finish the first one, keep the order
		delete(g.recs, start)
		close(r.full)
		g.mu.Unlock()
		<-r.done
		_, err := f.WriteAt(b, off)
		return err
	}
	if r == nil {
		if g.skip > 0 {
			g.skip--
			g.mu.Unlock()
			_, err := f.WriteAt(b, off)
			return err
		}
		r = &gatherRec{parts: []gatherPart{{off, b}}, have: n, full: make(chan struct{}), done: make(chan struct{})}
		if g.recs == nil {
			g.recs = map[int64]*gatherRec{}
		}
		g.recs[start] = r
		g.mu.Unlock()
		g.lead(f, r, start)
		return r.err
	}
	r.parts, r.have = append(r.parts, gatherPart{off, b}), r.have+n
	if r.have == rec { // complete: the first writer may go on
		delete(g.recs, start)
		g.penalty, g.misses = 0, 0
		close(r.full)
	}
	g.mu.Unlock()
	<-r.done
	return r.err
}

// lead: the first piece waits for the others and writes them all
func (g *gather) lead(f *os.File, r *gatherRec, start int64) {
	defer close(r.done) // also after a panic: the others must not hang
	r.err = os.ErrInvalid
	t := time.NewTimer(gatherWait)
	select {
	case <-r.full:
	case <-t.C:
		g.mu.Lock()
		if g.recs[start] == r { // incomplete
			delete(g.recs, start)
			if g.misses++; g.misses > 1 { // one late piece is no reason to stop
				g.penalty = min(max(2*g.penalty, gatherSkip), gatherSkipMax)
				g.skip = g.penalty
			}
		}
		g.mu.Unlock()
	}
	t.Stop()
	// from here on nobody adds a piece: the record is no longer in the table
	sort.Slice(r.parts, func(i, j int) bool { return r.parts[i].off < r.parts[j].off })
	r.err = nil
	for i := 0; i < len(r.parts) && r.err == nil; {
		k, end := i, r.parts[i].off
		var bufs [][]byte
		for ; k < len(r.parts) && r.parts[k].off == end; k++ {
			bufs = append(bufs, r.parts[k].b)
			end += int64(len(r.parts[k].b))
		}
		r.err = writeBufs(f, bufs, r.parts[i].off)
		i = k
	}
}

func (r *gatherRec) overlaps(off, n int64) bool {
	for _, p := range r.parts {
		if off < p.off+int64(len(p.b)) && p.off < off+n {
			return true
		}
	}
	return false
}

// joinWrite: the pieces copied into one buffer and written at once
func joinWrite(f *os.File, bufs [][]byte, off int64) error {
	n := 0
	for _, b := range bufs {
		n += len(b)
	}
	j := getBuf(n)[:0]
	for _, b := range bufs {
		j = append(j, b...)
	}
	_, err := f.WriteAt(j, off)
	putBuf(j)
	return err
}
