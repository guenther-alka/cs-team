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
	sub := inheritAces(res("p").Aces, true, owner, grp)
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

// TestCreatorOwnerInheritance (0.77.2): ERSTELLER-BESITZER (OI|CI|IO, GENERIC_ALL) am Ordner wird an
// der Datei zum Eintrag fuer deren Besitzer (dateispezifische Maske), am Unterordner zusaetzlich
// als INHERIT_ONLY-Platzhalter weitergegeben; ein gespeicherter Besitzer (Anleger) gewinnt gegen den
// des Ordners; ERSTELLER-GRUPPE entsprechend.
func TestCreatorOwnerInheritance(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "team", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "team", "x.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	admin, user, grp := "S-1-5-21-1-2-3-10000", "S-1-5-21-1-2-3-10004", "S-1-5-21-1-2-3-1000010000"
	st := newJSONAclStore(filepath.Join(t.TempDir(), "acl.json"))
	if err := st.Set("team", Acl{Owner: admin, Group: grp, Protected: true, Aces: []Ace{
		{Type: Allow, Subject: creatorOwnerSID, Mask: genericAll, Rights: maskToRights(genericAll), Flags: FlagObjectInherit | FlagContainerInherit | FlagInheritOnly},
		{Type: Allow, Subject: creatorGroupSID, Mask: 0x001200A9, Rights: maskToRights(0x001200A9), Flags: FlagObjectInherit},
		{Type: Allow, Subject: grp, Mask: 0x00100116 | 0x001200A9, Rights: maskToRights(0x00100116 | 0x001200A9), Flags: FlagContainerInherit | FlagNoPropagate}, // Ordner anlegen, nur eine Ebene
	}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Set(`team\x.txt`, Acl{Owner: user, Group: grp}); err != nil { // Anleger (recordCreator)
		t.Fatal(err)
	}
	x, err := resolveACL(st, root, `team\x.txt`, admin, grp)
	if err != nil {
		t.Fatal(err)
	}
	if x.Owner != user || len(x.Aces) != 2 {
		t.Fatalf("x.txt: %+v", x)
	}
	if x.Aces[0].Subject != user || x.Aces[0].Mask != maskFullControl || x.Aces[0].Flags != FlagInherited {
		t.Errorf("ERSTELLER-BESITZER an Datei: %+v", x.Aces[0])
	}
	if x.Aces[1].Subject != grp || x.Aces[1].Flags != FlagInherited {
		t.Errorf("ERSTELLER-GRUPPE an Datei: %+v", x.Aces[1])
	}
	if eff := effectiveRights(x, user, []string{everyoneSID}); eff&(RightWrite|RightDelete|RightChangeACL) != RightWrite|RightDelete|RightChangeACL {
		t.Errorf("Anleger-Rechte an x.txt: %v", eff)
	}
	if effectiveRights(x, "S-1-5-21-1-2-3-10009", []string{grp, everyoneSID})&RightWrite != 0 {
		t.Error("anderes Gruppenmitglied darf x.txt schreiben")
	}
	// Unterordner ohne eigenen Eintrag: Besitzer des Ordners (admin) wird eingesetzt, Platzhalter
	// bleibt inherit-only erhalten, ERSTELLER-GRUPPE (nur OI) bleibt Platzhalter fuer Dateien darunter.
	s, err := resolveACL(st, root, `team\sub`, admin, grp)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		subj  string
		flags AceFlags
	}{
		{admin, FlagInherited},
		{creatorOwnerSID, FlagObjectInherit | FlagContainerInherit | FlagInheritOnly | FlagInherited},
		{creatorGroupSID, FlagObjectInherit | FlagInheritOnly | FlagInherited},
		{grp, FlagInherited},
	}
	if len(s.Aces) != len(want) {
		t.Fatalf("sub: %+v", s.Aces)
	}
	for i, w := range want {
		if s.Aces[i].Subject != w.subj || s.Aces[i].Flags != w.flags {
			t.Errorf("sub Eintrag %d: %+v, want %s %v", i, s.Aces[i], w.subj, w.flags)
		}
	}
	if s.Aces[1].Mask != genericAll {
		t.Errorf("Platzhalter-Maske %x, want GENERIC_ALL", s.Aces[1].Mask)
	}
}
