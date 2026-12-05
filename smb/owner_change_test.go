package smb

import "testing"

// TestOwnerChangeAllowed (0.77.3): Besitzerwechsel wie NTFS - ohne Sonderrecht nur mit WRITE_OWNER
// und nur auf sich selbst; der globale Admin (globaladmins) setzt jeden Besitzer, auch ohne Eintrag.
func TestOwnerChangeAllowed(t *testing.T) {
	owner, user, other, grp := "S-1-5-21-1-2-3-10004", "S-1-5-21-1-2-3-10005", "S-1-5-21-1-2-3-10006", "S-1-5-21-1-2-3-1000010000"
	full := Acl{Owner: owner, Aces: []Ace{
		{Type: Allow, Subject: owner, Rights: allRights},
		{Type: Allow, Subject: user, Rights: allRights},
		{Type: Allow, Subject: grp, Rights: RightRead},
	}}
	cases := []struct {
		name     string
		newOwner string
		user     string
		admin    bool
		want     bool
	}{
		{"unveraendert mitgeschickt", owner, other, false, true},
		{"leer", "", other, false, true},
		{"Vollzugriff uebernimmt fuer sich", user, user, false, true},
		{"Vollzugriff verschenkt an Dritten", other, user, false, false},
		{"Besitzer verschenkt", user, owner, false, false},
		{"ohne WRITE_OWNER fuer sich", other, other, false, false},
		{"globaladmin fuer sich ohne Eintrag", other, other, true, true},
		{"globaladmin weist Dritten zu", user, other, true, true},
	}
	for _, c := range cases {
		if got := ownerChangeAllowed(full, c.newOwner, c.user, []string{grp, everyoneSID}, c.admin); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
