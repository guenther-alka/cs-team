package smb

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveSessionsFilesAndActions(t *testing.T) {
	srv := NewServer()
	c := newConn(srv)
	a, b := net.Pipe()
	defer b.Close()
	c.id, c.since, c.nc, c.ip = srv.connCtr.Add(1), time.Now(), a, "10.0.0.5"
	srv.liveAdd(c)
	c.noteNegotiate(negMsg([]uint16{0x0311}, 1, make([]byte, 38), 0x100, make([]byte, 16)))

	sess := &session{authenticated: true, user: "me"}
	c.sessions[1] = sess
	c.sessions[2] = &session{user: "half-logged-in"} // nicht angemeldet: nicht listen
	sh := &Share{Name: "data"}
	c.trees[1] = &tree{sh: sh}
	c.trees[2] = &tree{isIPC: true}
	p := filepath.Join(t.TempDir(), "f.txt")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	of := &openFile{path: p, relPath: `dir\f.txt`, f: f, sess: sess, sh: sh}
	of.stamp()
	of.written.Store(true)
	id := c.newFileID()
	c.files[id] = of
	c.files[c.newFileID()] = &openFile{isDir: true, sess: sess, sh: sh}
	c.files[c.newFileID()] = &openFile{isPipe: true, sess: sess}

	ss := srv.LiveSessions()
	if len(ss) != 1 || ss[0].User != "me" || ss[0].IP != "10.0.0.5" || ss[0].Files != 1 || len(ss[0].Shares) != 1 || ss[0].Shares[0] != "data" || ss[0].Client != "Linux" || ss[0].Info == "" {
		t.Fatalf("sessions: %+v", ss)
	}
	fl, total := srv.LiveFiles(10)
	if total != 1 || len(fl) != 1 || fl[0].Path != "dir/f.txt" || fl[0].User != "me" || fl[0].Share != "data" || !fl[0].Wrote || fl[0].Opened.IsZero() {
		t.Fatalf("files: %+v total %d", fl, total)
	}
	if l, n := srv.LiveFiles(0); len(l) != 0 || n != 1 {
		t.Fatalf("limit: %v %d", l, n)
	}

	if srv.CloseHandle(c.id+1, fl[0].ID) || srv.CloseHandle(c.id, "zz") || srv.CloseHandle(c.id, "00") {
		t.Fatal("wrong connection or id must fail")
	}
	if !srv.CloseHandle(c.id, fl[0].ID) {
		t.Fatal("close failed")
	}
	if _, err := f.Write([]byte("x")); err == nil {
		t.Fatal("file should be closed")
	}
	if _, n := srv.LiveFiles(10); n != 0 {
		t.Fatal("file still listed")
	}
	if srv.CloseHandle(c.id, fl[0].ID) {
		t.Fatal("second close must fail")
	}

	if srv.Disconnect(c.id + 1) {
		t.Fatal("unknown connection")
	}
	if !srv.Disconnect(c.id) {
		t.Fatal("disconnect failed")
	}
	b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := b.Read(make([]byte, 1)); err == nil {
		t.Fatal("peer should see the closed connection")
	}
}
