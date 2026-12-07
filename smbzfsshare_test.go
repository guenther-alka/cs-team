package main

import (
	"errors"
	"strings"
	"testing"

	"cs-team/smb"
)

// TestZFSShareSpec (0.83.0): sharesmb/cs:smbmode -> Name und Modus
func TestZFSShareSpec(t *testing.T) {
	for _, c := range []struct{ ds, share, cs, name, mode string }{
		{"tank/data", "on", "-", "tank_data", "files"},
		{"tank/a", "name=Foto", "-", "Foto", "files"},
		{"tank/b", "Musik", "-", "Musik", "files"},
		{"tank/c", "name=Pub,guestok=true", "-", "Pub", "guest"},
		{"tank/d", "name=Ro,ro", "-", "Ro", "read"},
		{"tank/e", "name=X,guestok=true", "root", "X", "root"},
		{"tank/f", "on", "bogus", "tank_f", "files"},
	} {
		sp, ok := zfsShareSpec(zfsFS{Name: c.ds, ShareSMB: c.share, CsMode: c.cs})
		if !ok || sp.Name != c.name || sp.Mode != c.mode {
			t.Errorf("%+v -> %+v %v", c, sp, ok)
		}
	}
	for _, v := range []string{"off", "-", "", "OFF"} {
		if _, ok := zfsShareSpec(zfsFS{Name: "x", ShareSMB: v}); ok {
			t.Errorf("sharesmb=%q darf keine Freigabe sein", v)
		}
	}
}

// TestZFSDerive: Freigaben aus Datasets; Namens- und Pfadkonflikte werden uebersprungen, Handeintraege bleiben
func TestZFSDerive(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	zl := []zfsFS{
		{Name: "p/a", Mount: a, ShareSMB: "name=Alpha"},
		{Name: "p/b", Mount: b, ShareSMB: "name=Alpha"}, // gleicher Name wie p/a
		{Name: "p/c", Mount: c, ShareSMB: "off"},
		{Name: "p/d", Mount: a + "-fehlt", ShareSMB: "on"}, // Ordner fehlt
	}
	d, sk := zfsDerive(smbSettings{Mode: smb.ModeInternal}, zl)
	if len(d) != 1 || d[0].Share.Name != "Alpha" || d[0].DS != "p/a" || len(sk) != 2 {
		t.Fatalf("derive: %+v / %+v", d, sk)
	}
	d, sk = zfsDerive(smbSettings{Shares: []smbShare{{Name: "Alpha", Path: a, Mode: "read"}}}, zl)
	if len(d) != 0 || len(sk) != 1 { // p/a und p/b (gleicher Name) von Hand vorhanden: still, nur p/d (Ordner fehlt) wird gemeldet
		t.Fatalf("hand: %+v / %+v", d, sk)
	}
}

// TestZFSShareAction: Modus aendern und Loeschen setzen nur die Property
func TestZFSShareAction(t *testing.T) {
	old := zfsRun
	defer func() { zfsRun = old; zfsCacheReset() }()
	zfsCacheReset()
	var set []string
	zfsRun = func(a ...string) (string, error) {
		if a[0] == "set" {
			set = append(set, strings.Join(a, " "))
			return "", nil
		}
		if strings.Contains(a[len(a)-1], "acltype") {
			return "", errors.New("bad property list")
		}
		return "tank/x\t" + "/tank/x" + "\tname=X\t-\tdiscard\tnoallow\n", nil
	}
	if zfsSetShareProp("tank/x", "sharesmb", "on") == nil || zfsSetShareProp("tank/x", "cs:smbmode", "rw") == nil || zfsSetShareProp("tank/y", "sharesmb", "off") == nil {
		t.Fatal("ungueltige Werte angenommen")
	}
	if err := zfsSetShareProp("tank/x", "cs:smbmode", "read"); err != nil {
		t.Fatal(err)
	}
	if err := zfsSetShareProp("tank/x", "sharesmb", "off"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(set, "|") != "set cs:smbmode=read tank/x|set sharesmb=off tank/x" {
		t.Fatalf("%v", set)
	}
}

// TestSolarisShareValue: Oracle Solaris share.smb* -> Schreibweise wie unter illumos
func TestSolarisShareValue(t *testing.T) {
	for _, c := range []struct{ smbv, guest, ro, auto, want string }{
		{"on", "off", "", "", "on"},
		{"on", "on", "", "Pub", "name=Pub,guestok=true"},
		{"on", "off", "*", "", "ro"},
		{"off", "off", "", "", "off"},
		{"-", "-", "-", "-", "-"},
	} {
		if g := solarisShareValue(c.smbv, c.guest, c.ro, c.auto); g != c.want {
			t.Errorf("%+v -> %q", c, g)
		}
	}
}

func TestParseZfsMount(t *testing.T) {
	m := parseZfsMount("wtest                           E:/\nwtest/smb                       E:/smb/\n")
	if m["wtest"] != "E:/" || m["wtest/smb"] != "E:/smb" {
		t.Fatalf("parseZfsMount: %v", m)
	}
}
