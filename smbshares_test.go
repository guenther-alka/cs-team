package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cs-team/smb"
	"cs-team/store"
)

// TestSMBShares (0.79.0): weitere Freigaben anlegen/loeschen, Pruefungen, Liste in status()
func TestSMBShares(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	prim := filepath.Join(base, "smb-share")
	other := filepath.Join(base, "daten")
	os.MkdirAll(filepath.Join(prim, "sub"), 0o755)
	os.MkdirAll(other, 0o755)
	t.Setenv("CS_SMB_SHARE_ROOT", prim)
	t.Setenv("CS_SMB_SHARE_NAME", "share")

	k := &smbCtl{st: store.NewMem(), addr: "127.0.0.1:0", startMode: smb.ModeOff}
	k.build = func() (*smb.Server, error) {
		s := smb.NewServer()
		s.ShareName, s.ShareRoot = "share", prim
		return s, nil
	}
	k.startup(smbSettings{Mode: smb.ModeInternal, NoEncrypt: true})
	if k.srv == nil {
		t.Fatal("server not running:", k.lastErr)
	}
	defer k.srv.Close()

	bad := []smbShare{
		{Name: "share", Path: other, Mode: smb.ShareRead},           // Name der cs-team-Freigabe
		{Name: "a b", Path: other, Mode: smb.ShareRead},             // ungueltiger Name
		{Name: "x", Path: "relativ", Mode: smb.ShareRead},           // nicht absolut
		{Name: "x", Path: filepath.Join(base, "fehlt"), Mode: "rw"}, // Modus
		{Name: "x", Path: filepath.Join(base, "fehlt"), Mode: smb.ShareRead},
		{Name: "x", Path: filepath.Join(prim, "sub"), Mode: smb.ShareFiles}, // ACL-Freigabe in der cs-team-Freigabe
		{Name: "x", Path: base, Mode: smb.ShareFiles},                       // ACL-Freigabe um die cs-team-Freigabe
	}
	for _, b := range bad {
		if err := k.shareAction(ctx, "add", b); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	for _, g := range []smbShare{{Name: "opt", Path: base, Mode: smb.ShareRoot}, {Name: "daten", Path: other, Mode: smb.ShareFiles}, {Name: "ro", Path: filepath.Join(prim, "sub"), Mode: smb.ShareRead}} {
		if err := k.shareAction(ctx, "add", g); err != nil {
			t.Fatalf("add %+v: %v", g, err)
		}
	}
	if err := k.shareAction(ctx, "add", smbShare{Name: "OPT", Path: other, Mode: smb.ShareRead}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	sl := k.status()["shares"].([]map[string]any)
	if len(sl) != 4 || sl[0]["name"] != "share" || sl[0]["fixed"] != true || sl[2]["mode"] != smb.ShareFiles {
		t.Fatalf("status shares: %v", sl)
	}
	c, _ := loadSMBSettings(ctx, k.st, false)
	if len(c.Shares) != 3 {
		t.Fatalf("not persisted: %+v", c.Shares)
	}
	// Modus aendern: ro (in der cs-team-Freigabe) darf nicht auf ACL, opt (um alles) auch nicht; daten auf read und zurueck
	if err := k.shareAction(ctx, "mode", smbShare{Name: "ro", Mode: smb.ShareFiles}); err == nil {
		t.Fatal("overlapping files share via mode change")
	}
	if err := k.shareAction(ctx, "mode", smbShare{Name: "opt", Mode: "rw"}); err == nil {
		t.Fatal("invalid mode accepted")
	}
	for _, m := range []string{smb.ShareRead, smb.ShareFiles, smb.ShareGuest} {
		if err := k.shareAction(ctx, "mode", smbShare{Name: "ro", Mode: m}); (err == nil) != (m != smb.ShareFiles) {
			t.Fatalf("ro -> %s: %v", m, err)
		}
	}
	if c, _ := loadSMBSettings(ctx, k.st, false); c.Shares[2].Mode != smb.ShareGuest {
		t.Fatalf("mode not persisted: %+v", c.Shares)
	}
	var daten smbShare
	cc, _ := loadSMBSettings(ctx, k.st, false)
	for _, x := range cc.Shares {
		if x.Name == "daten" {
			daten = x
		}
	}
	aclFile := k.shareACLFile(daten)
	if aclFile != inShareACLFile(daten.Path) {
		t.Fatalf("acl file not in the share: %s", aclFile)
	}
	os.MkdirAll(filepath.Dir(aclFile), 0o700)
	os.WriteFile(aclFile, []byte("{}"), 0o644)
	if err := k.shareAction(ctx, "delete", smbShare{Name: "DATEN"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(aclFile); err == nil {
		t.Fatal("acl file of deleted share kept")
	}
	if err := k.shareAction(ctx, "delete", smbShare{Name: "share"}); err == nil {
		t.Fatal("cs-team share deleted")
	}
	if c, _ := loadSMBSettings(ctx, k.st, false); len(c.Shares) != 2 {
		t.Fatalf("after delete: %+v", c.Shares)
	}
}
