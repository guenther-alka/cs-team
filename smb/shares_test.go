package smb

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShareModes(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	srv := NewServer()
	srv.ShareName, srv.ShareRoot = "share", dir
	srv.IsAdmin = func(n string) bool { return n == "root" }
	srv.SetShares([]*Share{{Name: "ro", Root: dir, Mode: ShareRead}, {Name: "opt", Root: dir, Mode: ShareRoot}, {Name: "pub", Root: dir, Mode: ShareGuest}, {Name: "aus", Root: dir, Mode: ShareOff}})

	if l := srv.shareList(); len(l) != 5 || l[0].Name != "share" || l[0].Mode != ShareFiles {
		t.Fatalf("Liste: %+v", l)
	}
	if srv.lookupShare("RO") == nil || srv.lookupShare("nix") != nil {
		t.Fatal("lookupShare")
	}
	for _, c := range []struct {
		share, user string
		ok          bool
	}{{"share", "anna", true}, {"share", "guest", false}, {"opt", "anna", false}, {"opt", "root", true},
		{"pub", "guest", true}, {"pub", "anna", true}, {"ro", "anna", true}, {"ro", "Guest", false}, {"aus", "root", false}, {"aus", "guest", false}} {
		if got := srv.shareAllowed(srv.lookupShare(c.share), c.user); got != c.ok {
			t.Errorf("%s/%s: %v", c.share, c.user, got)
		}
	}

	c := &conn{s: srv}
	fi, _ := os.Stat(f)
	ro := srv.lookupShare("ro")
	// nur lesen: Lesen ja, Schreiben/Loeschen/Neu/Ueberschreiben nein
	if r, chk, st := c.createAccess(ro, nil, createReq{name: "a.txt", access: 0x80000000, disposition: 1}, f, fi, true); st != statusSuccess || !chk || r != RightRead {
		t.Fatalf("read: %v %v %x", r, chk, st)
	}
	if _, _, st := c.createAccess(ro, nil, createReq{name: "a.txt", access: accMaximumAllowed, disposition: 1}, f, fi, true); st != statusSuccess {
		t.Fatalf("read MAXIMUM_ALLOWED: %x", st)
	}
	for _, req := range []createReq{{name: "a.txt", access: 0x40000000, disposition: 1}, {name: "a.txt", access: 0x00010000, disposition: 1},
		{name: "a.txt", access: 0x80000000, disposition: 5}, {name: "a.txt", access: 0x80000000, disposition: 1, delOnClose: true}} {
		if _, _, st := c.createAccess(ro, nil, req, f, fi, true); st != statusAccessDenied {
			t.Fatalf("read %+v: %x", req, st)
		}
	}
	if _, _, st := c.createAccess(ro, nil, createReq{name: "neu.txt", access: 0x40000000, disposition: 2}, filepath.Join(dir, "neu.txt"), nil, false); st != statusAccessDenied {
		t.Fatalf("read neu: %x", st)
	}
	// root/guest: ohne ACL-Pruefung
	if r, chk, st := c.createAccess(srv.lookupShare("pub"), nil, createReq{name: "a.txt", access: 0x40000000, disposition: 1}, f, fi, true); st != statusSuccess || chk || r != allRights {
		t.Fatalf("guest: %v %v %x", r, chk, st)
	}
	if srv.lookupShare("pub").acl() != nil {
		t.Fatal("guest-Freigabe mit ACL")
	}
}

// TestPrimaryMode (0.82.1): Modus der cs-team-Freigabe; guest ist dort nicht moeglich, ein Wechsel erzeugt ein neues
// Share-Objekt (bestehende Verbindungen behalten ihren Baum, keine Rechteausweitung).
func TestPrimaryMode(t *testing.T) {
	srv := NewServer()
	srv.ShareName, srv.ShareRoot = "share", t.TempDir()
	srv.IsAdmin = func(n string) bool { return n == "root" }
	first := srv.lookupShare("share")
	if first.Mode != ShareFiles {
		t.Fatalf("default %q", first.Mode)
	}
	srv.SetPrimaryMode(ShareGuest) // nicht erlaubt: bleibt files, gleiches Objekt
	if g := srv.lookupShare("share"); g.Mode != ShareFiles || g != first {
		t.Fatalf("guest accepted: %+v", g)
	}
	for _, c := range []struct {
		mode               string
		anna, root, guestU bool
	}{{ShareRoot, false, true, false}, {ShareRead, true, true, false}, {ShareOff, false, false, false}, {"", true, true, false}} {
		srv.SetPrimaryMode(c.mode)
		sh := srv.lookupShare("share")
		want := c.mode
		if want == "" {
			want = ShareFiles
		}
		if sh.Mode != want {
			t.Fatalf("%q: mode %q", c.mode, sh.Mode)
		}
		if srv.shareAllowed(sh, "anna") != c.anna || srv.shareAllowed(sh, "root") != c.root || srv.shareAllowed(sh, "guest") != c.guestU {
			t.Errorf("%q: access wrong", c.mode)
		}
	}
	if first.Mode != ShareFiles {
		t.Fatal("old share object changed in place")
	}
}
