package smb

import (
	"os"
	"path/filepath"
	"testing"
)

// TestExplorerMaskRoundTrip (0.76.7): Masken aus Explorers Checkboxen muessen unveraendert
// zurueckkommen (sonst wirkt "Uebernehmen" fuer den Benutzer wirkungslos) und die richtigen
// Durchsetzungsrechte ergeben - insbesondere "Schreiben" ohne READ_CONTROL.
func TestExplorerMaskRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		mask uint32
		want Rights
	}{
		{"Vollzugriff", 0x001F01FF, RightRead | RightWrite | RightDelete | RightChangeACL | RightTakeOwnership},
		{"Aendern", 0x001301BF, RightRead | RightWrite | RightDelete},
		{"Lesen, Ausfuehren", 0x001200A9, RightRead},
		{"Lesen", 0x00120089, RightRead},
		{"Schreiben", 0x00100116, RightWrite},
		{"GENERIC_ALL", 0x10000000, RightRead | RightWrite | RightDelete | RightChangeACL | RightTakeOwnership},
		{"GENERIC_READ|GENERIC_EXECUTE", 0xA0000000, RightRead},
	}
	sid := "S-1-5-21-1-2-3-10004"
	for _, c := range cases {
		for _, typ := range []AceType{Allow, Deny} {
			in := Acl{Owner: sid, Group: sid, Aces: []Ace{{Type: typ, Subject: sid, Mask: c.mask, Rights: maskToRights(c.mask)}}}
			b, err := EncodeSD(in)
			if err != nil {
				t.Fatal(err)
			}
			out, err := DecodeSD(b)
			if err != nil {
				t.Fatal(err)
			}
			a := out.Aces[0]
			if a.Mask != c.mask {
				t.Errorf("%s: Maske 0x%08x zurueck statt 0x%08x", c.name, a.Mask, c.mask)
			}
			if a.Rights != c.want || a.Type != typ {
				t.Errorf("%s/%v: Rights %b statt %b", c.name, typ, a.Rights, c.want)
			}
		}
	}
	// Deny "Schreiben" muss Schreiben tatsaechlich verbieten.
	acl := Acl{Aces: []Ace{
		{Type: Deny, Subject: sid, Rights: maskToRights(0x00100116)},
		{Type: Allow, Subject: sid, Rights: maskToRights(0x001F01FF)},
	}}
	if acl.Allowed(sid, nil, RightWrite) || !acl.Allowed(sid, nil, RightRead) {
		t.Error("Deny Schreiben wirkt nicht richtig")
	}
}

// TestDefaultACLOwnerSingleAce: Ersatz-ACL hat genau einen Eintrag fuer den Owner, bei rw mit
// Vollzugriff-Maske.
func TestDefaultACLOwnerSingleAce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	acl := defaultACLFromMode(fi, "S-1-5-21-1-2-3-10004", "S-1-5-21-1-2-3-1000010000")
	n := 0
	for _, a := range acl.Aces {
		if a.Subject == "S-1-5-21-1-2-3-10004" {
			n++
			if rightsToMask(a.Rights) != maskFullControl {
				t.Errorf("Owner-Maske 0x%08x", rightsToMask(a.Rights))
			}
		}
	}
	if n != 1 {
		t.Errorf("%d Owner-Eintraege statt 1", n)
	}
}
