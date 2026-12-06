package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"cs-team/smb"
	"cs-team/store"
)

// TestProbeShare (0.82.0): Warncodes der Startpruefung je Freigabe.
func TestProbeShare(t *testing.T) {
	dir := t.TempDir()
	acl := t.TempDir()
	file := filepath.Join(dir, "datei.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, mode, path, acl string
		want                  []string
	}{
		{"ok", smb.ShareRoot, dir, "", nil},
		{"ok files", smb.ShareFiles, dir, acl, nil},
		{"read mode needs no write", smb.ShareRead, dir, "", nil},
		{"off is not checked", smb.ShareOff, filepath.Join(dir, "gibt-es-nicht"), "", nil},
		{"missing", smb.ShareGuest, filepath.Join(dir, "gibt-es-nicht"), "", []string{"missing"}},
		{"not a folder", smb.ShareRoot, file, "", []string{"notdir"}},
		{"acl folder missing", smb.ShareFiles, dir, filepath.Join(dir, "kein-acl-ordner"), []string{"aclnotwritable"}},
	}
	for _, c := range cases {
		if got := probeShare(c.mode, c.path, c.acl); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".cs-probe-*")); len(left) != 0 {
		t.Errorf("probe files left behind: %v", left)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 { // Verzeichnis ohne Schreibrecht (Besitzer nach Umzug falsch)
		ro := t.TempDir()
		os.Chmod(ro, 0o555)
		defer os.Chmod(ro, 0o755)
		if got := probeShare(smb.ShareRoot, ro, ""); !reflect.DeepEqual(got, []string{"notwritable"}) {
			t.Errorf("read-only dir: %v", got)
		}
		if got := probeShare(smb.ShareRead, ro, ""); got != nil {
			t.Errorf("read mode on read-only dir: %v", got)
		}
	}
}

// TestSMBShareWarnings: der Status zeigt die Warnungen je Freigabe (Hintergrundpruefung nach dem Start).
func TestSMBShareWarnings(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CS_SMB_SHARE_ROOT", filepath.Join(root, "primary"))
	os.MkdirAll(filepath.Join(root, "primary"), 0o755)
	good := filepath.Join(root, "good")
	os.MkdirAll(good, 0o755)
	gone := filepath.Join(root, "umgezogen") // Pfad nach Pool-Umzug nicht mehr vorhanden
	c := smbSettings{Mode: smb.ModeInternal, Shares: []smbShare{
		{Name: "gut", Path: good, Mode: smb.ShareRoot},
		{Name: "weg", Path: gone, Mode: smb.ShareGuest},
	}}
	k := &smbCtl{st: store.NewMem(), addr: "127.0.0.1:0", startMode: smb.ModeOff}
	k.build = func() (*smb.Server, error) { return smb.NewServer(), nil }
	k.startup(c)
	defer k.shutdown()
	warn := func() map[string]any {
		out := map[string]any{}
		for _, x := range k.status()["shares"].([]map[string]any) {
			out[x["name"].(string)] = x["warn"]
		}
		return out
	}
	var w map[string]any
	for i := 0; i < 50; i++ { // Pruefung laeuft im Hintergrund
		if w = warn(); !reflect.DeepEqual(w["weg"], []string(nil)) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !reflect.DeepEqual(w["weg"], []string{"missing"}) {
		t.Fatalf("weg: %v", w)
	}
	if !reflect.DeepEqual(w["gut"], []string(nil)) {
		t.Fatalf("gut: %v", w["gut"])
	}
	// Pfad wieder da -> nach dem Ablauf der Zwischenspeicherung (hier erzwungen) keine Warnung mehr
	os.MkdirAll(gone, 0o755)
	k.mu.Lock()
	k.checkedAt = time.Time{}
	k.mu.Unlock()
	for i := 0; i < 50; i++ {
		if k.status(); reflect.DeepEqual(warn()["weg"], []string(nil)) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := warn()["weg"]; !reflect.DeepEqual(got, []string(nil)) {
		t.Fatalf("weg after fix: %v", got)
	}
	_ = context.Background()
}
