package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// TestResolveACLInheritance (0.77.0): Ordner ohne Jeder -> neue Datei darin ohne Jeder (Gea-Fall);
// Protected unterbricht die Vererbung; OI-only wird am Unterordner inherit-only; NO_PROPAGATE
// endet nach einer Ebene; Besitzer kommt vom Elternordner.
func TestResolveACLInheritance(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"f", `f/sub`, "p"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"top.txt", "f/a.txt", "f/sub/b.txt", "p/c.txt"} {
		if err := os.WriteFile(filepath.Join(root, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	owner, grp := "S-1-5-21-1-2-3-10004", "S-1-5-21-1-2-3-1000010000"
	st := newJSONAclStore(filepath.Join(t.TempDir(), "acl.json"))
	has := func(a Acl, subj string) bool {
		for _, e := range a.Aces {
			if e.Subject == subj && e.Flags&FlagInheritOnly == 0 {
				return true
			}
		}
		return false
	}
	res := func(rel string) Acl {
		a, err := resolveACL(st, root, rel, owner, grp)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	// Wurzel ohne Eintrag: Ersatz-ACL mit Jeder (0755) vererbt sich auf alles.
	if !has(res("top.txt"), everyoneSID) || !has(res(`f\sub\b.txt`), everyoneSID) {
		t.Fatal("Ersatz-ACL der Wurzel wird nicht vererbt")
	}
	// Gea-Fall: Ordner f geschuetzt, nur Besitzer Vollzugriff (OI|CI) -> Dateien darin ohne Jeder.
	if err := st.Set("f", Acl{Owner: owner, Protected: true, Aces: []Ace{
		{Type: Allow, Subject: owner, Mask: maskFullControl, Rights: allRights, Flags: FlagObjectInherit | FlagContainerInherit},
	}}); err != nil {
		t.Fatal(err)
	}
	a := res(`f\a.txt`)
	if has(a, everyoneSID) || !has(a, owner) || a.Owner != owner {
		t.Errorf("f\\a.txt: %+v", a)
	}
	if a.Aces[0].Flags != FlagInherited {
		t.Errorf("geerbter Eintrag an Datei: Flags %v", a.Aces[0].Flags)
	}
	if has(res(`f\sub\b.txt`), everyoneSID) {
		t.Error("f\\sub\\b.txt erbt Jeder trotz geschuetztem f")
	}
	// Datei mit eigenem Eintrag und Protected: nur eigene Eintraege.
	if err := st.Set(`f\a.txt`, Acl{Protected: true, Aces: []Ace{{Type: Allow, Subject: grp, Mask: 0x001200A9, Rights: RightRead}}}); err != nil {
		t.Fatal(err)
	}
	a = res(`f\a.txt`)
	if has(a, owner) || !has(a, grp) || a.Owner != owner {
		t.Errorf("geschuetzte Datei: %+v", a)
	}

	// OI-only und NO_PROPAGATE am Ordner p.
	if err := st.Set("p", Acl{Protected: true, Aces: []Ace{
		{Type: Allow, Subject: grp, Mask: 0x001200A9, Flags: FlagObjectInherit},
		{Type: Allow, Subject: owner, Mask: maskFullControl, Flags: FlagObjectInherit | FlagContainerInherit | FlagNoPropagate},
	}}); err != nil {
		t.Fatal(err)
	}
	c := res(`p\c.txt`)
	if !has(c, grp) || !has(c, owner) {
		t.Errorf("p\\c.txt: %+v", c)
	}
	// Unterordner (simuliert): OI-only wird inherit-only, NO_PROPAGATE ohne weitere Vererbung.
	sub := inheritAces(res("p").Aces, true)
	if len(sub) != 2 || sub[0].Flags != FlagObjectInherit|FlagInheritOnly|FlagInherited || sub[1].Flags != FlagInherited {
		t.Errorf("Unterordner-Vererbung: %+v", sub)
	}
	// inherit-only zaehlt nicht fuer den Zugriff.
	acl := Acl{Aces: []Ace{{Type: Allow, Subject: grp, Rights: RightRead, Flags: FlagInheritOnly}}}
	if acl.Allowed("x", []string{grp}, RightRead) {
		t.Error("inherit-only Eintrag darf keinen Zugriff gewaehren")
	}
	// Speichern aus Explorer: geerbte Eintraege werden verworfen.
	if n := len(explicitAces([]Ace{{Flags: FlagInherited}, {Flags: 0}})); n != 1 {
		t.Errorf("explicitAces: %d", n)
	}
}
