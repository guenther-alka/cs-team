package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cs-team/smb"
	"cs-team/store"
)

// TestSMBPrimaryModeSetting (0.82.1): die cs-team-Freigabe kennt alle Modi ausser guest; der Modus wird
// sofort wirksam, gespeichert (files = Vorgabe, nicht eingetragen) und beim naechsten Start wieder geladen.
func TestSMBPrimaryModeSetting(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CS_SMB_SHARE_ROOT", filepath.Join(t.TempDir(), "primary"))
	st := store.NewMem()
	k := &smbCtl{st: st, addr: "127.0.0.1:0", startMode: smb.ModeOff}
	k.build = func() (*smb.Server, error) { return smb.NewServer(), nil }
	k.startup(smbSettings{Mode: smb.ModeInternal})
	defer k.shutdown()
	pn, _ := primaryShare()
	first := func() map[string]any { return k.status()["shares"].([]map[string]any)[0] }
	if first()["mode"] != smb.ShareFiles {
		t.Fatalf("default: %v", first()["mode"])
	}
	for _, m := range []string{smb.ShareRead, smb.ShareRoot, smb.ShareOff, smb.ShareFiles} {
		if err := k.shareAction(ctx, "mode", smbShare{Name: strings.ToUpper(pn), Mode: m}); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		if first()["mode"] != m {
			t.Fatalf("status after %s: %v", m, first()["mode"])
		}
		c, err := loadSMBSettings(ctx, st, false)
		want := m
		if m == smb.ShareFiles {
			want = "" // Vorgabe wird nicht eingetragen
		}
		if err != nil || c.PrimaryMode != want {
			t.Fatalf("persisted after %s: %q %v", m, c.PrimaryMode, err)
		}
	}
	// guest und Unsinn nicht erlaubt, Einstellung bleibt
	k.shareAction(ctx, "mode", smbShare{Name: pn, Mode: smb.ShareRead})
	for _, m := range []string{smb.ShareGuest, "nix", ""} {
		if err := k.shareAction(ctx, "mode", smbShare{Name: pn, Mode: m}); err == nil {
			t.Fatalf("mode %q accepted for the cs-team share", m)
		}
	}
	if first()["mode"] != smb.ShareRead {
		t.Fatalf("setting changed by a refused mode: %v", first()["mode"])
	}
	// Neustart: Modus kommt aus system/smb.json
	k.shutdown()
	c, _ := loadSMBSettings(ctx, st, false)
	k2 := &smbCtl{st: st, addr: "127.0.0.1:0", startMode: smb.ModeOff}
	k2.build = func() (*smb.Server, error) { return smb.NewServer(), nil }
	k2.startup(c)
	defer k2.shutdown()
	if k2.status()["shares"].([]map[string]any)[0]["mode"] != smb.ShareRead {
		t.Fatal("mode lost after restart")
	}
}
