package smb

import "testing"

// TestEffectiveRights (0.76.9): Jeder-Eintraege greifen ueber die Token-Gruppe S-1-1-0, Deny vor
// Allow, Besitzer hat implizit WRITE_DAC; Handle-Pruefung ueber may().
func TestEffectiveRights(t *testing.T) {
	owner, other := "S-1-5-21-1-2-3-10004", "S-1-5-21-1-2-3-10005"
	grp := "S-1-5-21-1-2-3-1000010000"
	acl := Acl{Owner: owner, Aces: []Ace{
		{Type: Deny, Subject: owner, Rights: maskToRights(0x00100116)},        // Besitzer: Schreiben verweigert
		{Type: Allow, Subject: everyoneSID, Rights: maskToRights(0x001200A9)}, // Jeder: Lesen, Ausfuehren
		{Type: Allow, Subject: owner, Rights: maskToRights(0x001F01FF)},
	}}
	if got := effectiveRights(acl, other, []string{grp, everyoneSID}); got != RightRead {
		t.Errorf("anderer Benutzer: %b statt nur Lesen", got)
	}
	if got := effectiveRights(acl, other, []string{grp}); got != 0 {
		t.Errorf("ohne Jeder im Token: %b statt nichts", got)
	}
	got := effectiveRights(acl, owner, []string{everyoneSID})
	if got&RightWrite != 0 || got&RightRead == 0 || got&RightChangeACL == 0 || got&RightDelete == 0 {
		t.Errorf("Besitzer: %b (Schreiben muss fehlen, Lesen/Loeschen/WRITE_DAC vorhanden)", got)
	}

	ro := &openFile{aclChecked: true, granted: RightRead}
	if !ro.may(RightRead) || ro.may(RightWrite) || ro.may(RightDelete) {
		t.Error("may() mit nur Lesen falsch")
	}
	if !(&openFile{}).may(RightWrite) {
		t.Error("Handle ohne ACL-Pruefung muss alles duerfen")
	}
}
