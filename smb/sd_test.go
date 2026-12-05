package smb

// sd_test.go (2026-12-05, SMB Schritt 3): reiner Kodier-Test fuer EncodeSD/DecodeSD und SID, ohne
// Netzwerk - der Rundlauf durch den echten Dispatcher (QueryInfo/SetInfo) steht in secinfo_test.go.

import (
	"os"
	"testing"
	"time"
)

func TestSIDRoundTrip(t *testing.T) {
	for _, sid := range []string{"S-1-1-0", "S-1-5-21-111-222-333-10005", "S-1-5-21-1-2-3-0"} {
		enc, err := encodeSID(sid)
		if err != nil {
			t.Fatalf("encodeSID(%q): %v", sid, err)
		}
		got, n, err := decodeSID(enc)
		if err != nil {
			t.Fatalf("decodeSID(%q): %v", sid, err)
		}
		if n != len(enc) {
			t.Fatalf("decodeSID(%q) consumed %d, want %d", sid, n, len(enc))
		}
		if got != sid {
			t.Fatalf("decodeSID(encodeSID(%q)) = %q", sid, got)
		}
	}
}

func TestEncodeDecodeSDRoundTrip(t *testing.T) {
	owner := "S-1-5-21-1-2-3-10001"
	group := "S-1-5-21-1-2-3-20001"
	other := "S-1-5-21-1-2-3-10002"
	acl := Acl{
		Owner:     owner,
		Group:     group,
		Protected: true,
		Aces: []Ace{
			{Type: Deny, Subject: other, Rights: RightWrite | RightDelete},
			{Type: Allow, Subject: owner, Rights: RightRead | RightWrite | RightDelete | RightChangeACL | RightTakeOwnership},
			{Type: Allow, Subject: group, Rights: RightRead, Flags: FlagContainerInherit | FlagObjectInherit},
			{Type: Allow, Subject: everyoneSID, Rights: RightRead},
		},
	}

	sd, err := EncodeSD(acl)
	if err != nil {
		t.Fatalf("EncodeSD: %v", err)
	}
	got, err := DecodeSD(sd)
	if err != nil {
		t.Fatalf("DecodeSD: %v", err)
	}

	if got.Owner != acl.Owner {
		t.Errorf("Owner = %q, want %q", got.Owner, acl.Owner)
	}
	if got.Group != acl.Group {
		t.Errorf("Group = %q, want %q", got.Group, acl.Group)
	}
	if got.Protected != acl.Protected {
		t.Errorf("Protected = %v, want %v", got.Protected, acl.Protected)
	}
	if len(got.Aces) != len(acl.Aces) {
		t.Fatalf("Aces len = %d, want %d (%+v)", len(got.Aces), len(acl.Aces), got.Aces)
	}
	for i, want := range acl.Aces {
		g := got.Aces[i]
		if g.Type != want.Type || g.Subject != want.Subject || g.Rights != want.Rights || g.Flags != want.Flags {
			t.Errorf("Ace[%d] = %+v, want %+v", i, g, want)
		}
	}
}

// TestAclAllowedDenyWins: die erste treffende Deny-ACE blockt, auch wenn spaeter ein Allow fuer
// dasselbe Subjekt/Recht folgt (Reihenfolge entscheidet, siehe acl.go Allowed()).
func TestAclAllowedDenyWins(t *testing.T) {
	user := "S-1-5-21-1-2-3-10001"
	acl := Acl{Aces: []Ace{
		{Type: Deny, Subject: user, Rights: RightWrite},
		{Type: Allow, Subject: user, Rights: RightRead | RightWrite},
	}}
	if acl.Allowed(user, nil, RightWrite) {
		t.Fatal("RightWrite should be denied (deny-wins)")
	}
	if !acl.Allowed(user, nil, RightRead) {
		t.Fatal("RightRead should be allowed (not covered by the deny)")
	}
}

func TestDefaultACLFromModeOwnerAlwaysChangeACL(t *testing.T) {
	// defaultACLFromMode (acl.go) muss dem Owner immer RightChangeACL/RightTakeOwnership geben, auch
	// bei Modus 0 (keine POSIX-Bits gesetzt) - sonst koennte niemand die Ersatz-ACL je per SetInfo
	// ueberschreiben (erster SetInfo-Aufruf braucht genau das, siehe conn.go handleSetInfo).
	fi := fakeFileInfo{mode: 0}
	acl := defaultACLFromMode(fi, "S-1-5-21-1-2-3-10001", "S-1-5-21-1-2-3-20001")
	if !acl.Allowed("S-1-5-21-1-2-3-10001", nil, RightChangeACL|RightTakeOwnership) {
		t.Fatal("owner should always be allowed RightChangeACL|RightTakeOwnership")
	}
}

// fakeFileInfo: das Minimum fuer defaultACLFromMode (braucht nur Mode()) - implementiert os.FileInfo.
type fakeFileInfo struct{ mode os.FileMode }

func (f fakeFileInfo) Name() string       { return "x" }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }
