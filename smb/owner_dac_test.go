package smb

import "testing"

// TestOwnerImplicitWriteDAC (0.76.8): Regel aus handleSetInfo - der Besitzer darf die DACL immer
// aendern, auch wenn sein eigener Eintrag kein WRITE_DAC enthaelt; andere brauchen WRITE_DAC.
func TestOwnerImplicitWriteDAC(t *testing.T) {
	owner, other := "S-1-5-21-1-2-3-10004", "S-1-5-21-1-2-3-10005"
	cur := Acl{Owner: owner, Aces: []Ace{
		{Type: Allow, Subject: owner, Rights: maskToRights(0x001301BF)}, // "Aendern", kein WRITE_DAC
		{Type: Allow, Subject: everyoneSID, Rights: maskToRights(0x001301BF)},
	}}
	may := func(user string, groups []string) bool {
		return user == cur.Owner || cur.Allowed(user, groups, RightChangeACL)
	}
	if !may(owner, nil) {
		t.Error("Besitzer ohne WRITE_DAC im Eintrag muss die DACL aendern duerfen")
	}
	if may(other, []string{everyoneSID}) {
		t.Error("Nicht-Besitzer ohne WRITE_DAC darf die DACL nicht aendern")
	}
}
