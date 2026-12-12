package ha

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cs-team/store"
)

func TestStream(t *testing.T) {
	for _, n := range []int{0, 1, chunkSize, chunkSize + 1, 3*chunkSize + 7} {
		in := bytes.Repeat([]byte{7}, n)
		var enc bytes.Buffer
		if err := encryptStream(&enc, bytes.NewReader(in), "0123456789abcdef", "s"); err != nil {
			t.Fatal(err)
		}
		d, _ := newDecrypter(bytes.NewReader(enc.Bytes()), "0123456789abcdef", "s")
		out, err := io.ReadAll(d)
		if err != nil || !bytes.Equal(in, out) {
			t.Fatal(n, err)
		}
		for _, bad := range [][]byte{enc.Bytes()[:enc.Len()-1], append(bytes.Clone(enc.Bytes()[:enc.Len()-1]), enc.Bytes()[enc.Len()-1]^1)} {
			d, _ = newDecrypter(bytes.NewReader(bad), "0123456789abcdef", "s")
			if _, err := io.ReadAll(d); err == nil {
				t.Fatal("damaged stream accepted")
			}
		}
		d, _ = newDecrypter(bytes.NewReader(enc.Bytes()), "another-key-0000", "s")
		if _, err := io.ReadAll(d); err == nil {
			t.Fatal("wrong key accepted")
		}
	}
}

func TestParseConfig(t *testing.T) {
	local := map[netip.Addr]bool{netip.MustParseAddr("10.0.0.1"): true}
	c, err := parseConfig("10.0.0.2, 10.0.0.1", "10.0.0.9", "0123456789abcdef", "", "9004", local)
	if err != nil || c.Self != "10.0.0.1" || c.PeerAddr != "10.0.0.2:9004" || c.Secondary != SecondarySync {
		t.Fatal(c, err)
	}
	c, err = parseConfig("10.0.0.1:9004,10.0.0.1:9005", "10.0.0.9", "0123456789abcdef", "readonly", "9005", local)
	if err != nil || c.PeerAddr != "10.0.0.1:9004" {
		t.Fatal(c, err)
	}
	for _, bad := range [][4]string{
		{"10.0.0.1", "v", "0123456789abcdef", ""},
		{"10.0.0.1,10.0.0.1", "v", "0123456789abcdef", ""},
		{"10.0.0.2,10.0.0.3", "v", "0123456789abcdef", ""},
		{"10.0.0.1,10.0.0.2", "", "0123456789abcdef", ""},
		{"10.0.0.1,10.0.0.2", "v", "short", ""},
		{"10.0.0.1,10.0.0.2", "v", "0123456789abcdef", "rw"},
		{"a,b", "v", "0123456789abcdef", ""},
	} {
		if _, err := parseConfig(bad[0], bad[1], bad[2], bad[3], "9004", local); err == nil {
			t.Error("accepted", bad)
		}
	}
}

// fakeZFS: just enough of zfs for the replication logic; snapshots per dataset.
type fakeZFS struct {
	snaps    map[string][]string
	changed  map[string]bool
	renamed  []string
	received []string
}

func (f *fakeZFS) install(t *testing.T) {
	o, s := zfsOut, zfsStream
	t.Cleanup(func() { zfsOut, zfsStream = o, s })
	zfsOut = func(a ...string) (string, error) {
		last := a[len(a)-1]
		ds, snap, _ := strings.Cut(last, "@")
		switch {
		case a[0] == "snapshot":
			f.snaps[ds] = append(f.snaps[ds], snap)
			f.changed[ds] = false
		case a[0] == "destroy":
			f.snaps[ds] = slices.DeleteFunc(f.snaps[ds], func(x string) bool { return x == snap })
		case a[0] == "rename":
			old := a[1]
			f.renamed = append(f.renamed, a[2])
			delete(f.snaps, old)
		case a[0] == "list" && slices.Contains(a, "snapshot"):
			var l []string
			for _, x := range f.snaps[ds] {
				l = append(l, ds+"@"+x)
			}
			return strings.Join(l, "\n"), nil
		case a[0] == "list":
			return ds, nil
		case a[0] == "get" && a[len(a)-2] == "mountpoint":
			return "/x\tlocal", nil
		case a[0] == "get" && f.changed[ds]:
			return "4096", nil
		case a[0] == "get":
			return "0", nil
		}
		return "", nil
	}
	zfsStream = func(ctx context.Context, in io.Reader, out io.Writer, a ...string) error {
		if a[0] == "send" {
			_, err := io.WriteString(out, strings.Join(a[1:], " "))
			return err
		}
		b, err := io.ReadAll(in)
		if err != nil {
			return err
		}
		ds := a[len(a)-1]
		_, snap, _ := strings.Cut(string(b), "@tank")
		_ = snap
		w := strings.Fields(string(b))
		_, name, _ := strings.Cut(w[len(w)-1], "@")
		f.snaps[ds] = append(f.snaps[ds], name)
		f.received = append(f.received, string(b))
		return nil
	}
}

func TestReplication(t *testing.T) {
	f := &fakeZFS{snaps: map[string][]string{}, changed: map[string]bool{}}
	f.install(t)
	key := "0123456789abcdef"

	sec := New(store.NewMem(), "standby", "b", false, false)
	sec.Cfg = &Config{Self: "b", Peer: "a", PeerIP: "127.0.0.1", PeerAddr: "127.0.0.1:1", Key: key, VIP: "10.0.0.9"}
	sec.Repl = &Repl{Dir: t.TempDir(), Dataset: "tank/b"}
	mux := http.NewServeMux()
	sec.Routes(mux, func(h http.Handler) http.Handler { return h }, func(*http.Request) bool { return false })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	pri := New(store.NewMem(), "master", "a", false, false)
	pri.Cfg = &Config{Self: "a", Peer: "b", PeerIP: "127.0.0.1", PeerAddr: srv.Listener.Addr().(*net.TCPAddr).String(), Key: key, VIP: "10.0.0.9"}
	pri.Repl = &Repl{Dir: t.TempDir(), Dataset: "tank/a"}
	pri.epoch = 1
	pri.PlainHTTP = true // httptest server

	sync := func() {
		t.Helper()
		if err := pri.SyncNow(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sync() // empty target: full
	if len(f.received) != 1 || strings.Contains(f.received[0], "-I") {
		t.Fatal("first run must be full:", f.received)
	}
	// .csteam now exists on the secondary
	if err := writeData(sec.Repl.Dir); err != nil {
		t.Fatal(err)
	}
	sync() // nothing changed
	if len(f.received) != 1 {
		t.Fatal("unchanged data sent again")
	}
	for range 4 {
		f.changed["tank/a"] = true
		sync()
	}
	if len(f.received) != 5 || !strings.Contains(f.received[4], "-I @"+snapPrefix) || len(f.snaps["tank/a"]) != keepSnaps {
		t.Fatal("incremental/prune:", f.received, f.snaps["tank/a"])
	}
	f.changed["tank/b"], f.changed["tank/a"] = true, true // secondary has own changes
	sync()
	if strings.Contains(f.received[5], "-I") || len(f.renamed) != 1 {
		t.Fatal("diverged target must be renamed and sent in full:", f.received[5], f.renamed)
	}

	// wrong key, old epoch
	pri.Cfg.Key = "another-key-0000"
	if err := pri.SyncNow(context.Background()); err == nil || !strings.Contains(err.Error(), "CS_HA_KEY") {
		t.Fatal("wrong key:", err)
	}
}

// An answer without the HA key (man in the middle, other host on the peer address) must not count.
func TestUnsignedAnswer(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"mode":"master","epoch":99,"ok":true}`)
	}))
	defer fake.Close()
	s := New(store.NewMem(), "master", "a", false, false)
	s.Cfg = &Config{Self: "a", Peer: "b", PeerAddr: fake.Listener.Addr().String(), Key: "0123456789abcdef"}
	s.Repl = &Repl{Dir: t.TempDir(), Dataset: "tank/a"}
	s.PlainHTTP = true
	if _, ok := s.signedState(context.Background()); ok {
		t.Fatal("unsigned state accepted")
	}
	if err := s.SyncNow(context.Background()); err == nil || !strings.Contains(err.Error(), "not signed") {
		t.Fatal(err)
	}
}

func TestSignedStateStaleBootAndStatus(t *testing.T) {
	f := &fakeZFS{snaps: map[string][]string{}, changed: map[string]bool{}}
	f.install(t)
	key := "0123456789abcdef"
	sec := New(store.NewMem(), "master", "b", false, false)
	sec.Cfg = &Config{Self: "b", Peer: "a", PeerIP: "127.0.0.1", Key: key, VIP: "10.0.0.9"}
	sec.Repl = &Repl{Dir: t.TempDir(), Dataset: "tank/b"}
	sec.epoch = 3
	sec.setVIP(&vipPlan{}, false, "secret")
	mux := http.NewServeMux()
	sec.Routes(mux, func(h http.Handler) http.Handler { return h }, func(*http.Request) bool { return false })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	pri := New(store.NewMem(), "master", "a", false, false)
	pri.Cfg = &Config{Self: "a", Peer: "b", PeerAddr: srv.Listener.Addr().String(), Key: key}
	pri.Repl = &Repl{Dir: t.TempDir(), Dataset: "tank/a"}
	pri.PlainHTTP = true
	if st, ok := pri.signedState(context.Background()); !ok || st.Mode != "master" || st.Epoch != 3 {
		t.Fatal(st, ok)
	}
	// stream recorded before a restart of the receiver
	sec.Mode = "standby"
	f.snaps["tank/a"] = []string{snapPrefix + "x"}
	err := pri.send(context.Background(), "", snapPrefix+"x", "old-boot")
	if err == nil || !strings.Contains(err.Error(), "restarted") || len(f.received) != 0 {
		t.Fatal(err)
	}
	for addr, full := range map[string]bool{"127.0.0.1:5": true, "10.1.1.1:5": false} {
		r := httptest.NewRequest("GET", "/ha/status", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "secret") != full {
			t.Fatal(addr, w.Body.String())
		}
	}
}

// A peer that accepts the connection but never reads must not block the sender for ever.
func TestSendStall(t *testing.T) {
	f := &fakeZFS{snaps: map[string][]string{}, changed: map[string]bool{}}
	f.install(t)
	old := stallAt
	stallAt = 300 * time.Millisecond
	t.Cleanup(func() { stallAt = old })
	done := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-done }))
	defer hang.Close()
	defer close(done)
	s := New(store.NewMem(), "master", "a", false, false)
	s.Cfg = &Config{Self: "a", Peer: "b", PeerAddr: hang.Listener.Addr().String(), Key: "0123456789abcdef"}
	s.Repl = &Repl{Dir: t.TempDir(), Dataset: "tank/a"}
	s.PlainHTTP = true
	start := time.Now()
	if err := s.send(context.Background(), "", snapPrefix+"x", ""); err == nil || time.Since(start) > 10*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func writeData(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, ".csteam"), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ".csteam", "x"), nil, 0o600)
}
