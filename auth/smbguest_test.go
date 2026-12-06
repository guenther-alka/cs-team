package auth

import (
	"context"
	"errors"
	"testing"

	"cs-team/store"
)

// SMB-Gastkonto "guest" (0.77.8) und Gaestegruppe guests -> teamguests.
func TestSMBGuestAndTeamguests(t *testing.T) {
	ctx := context.Background()
	a := New(store.NewMem())
	if err := a.AddUser(ctx, "anna", "Admin-Passwort-77x", true, nil); err != nil {
		t.Fatal(err)
	}
	// alte Gruppe "guests" mit einem Mitglied
	if err := a.mutateGroups(ctx, func(m map[string]Group) error { m["guests"] = Group{Areas: []string{"files"}}; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := a.AddUser(ctx, "gast", "Gast-Passwort-77x", false, []string{"guests"}); err != nil {
		t.Fatal(err)
	}
	if err := a.MigrateGuestGroup(ctx); err != nil {
		t.Fatal(err)
	}
	g, _ := a.loadGroups(ctx)
	if _, ok := g["guests"]; ok {
		t.Fatal("guests noch da")
	}
	if gg, ok := g[GuestGroup]; !ok || len(gg.Areas) != 1 {
		t.Fatalf("teamguests fehlt oder Einstellungen verloren: %+v", gg)
	}
	if u, _ := a.get(ctx, "gast"); len(u.Groups) != 1 || u.Groups[0] != GuestGroup {
		t.Fatalf("Mitgliedschaft nicht umgestellt: %v", u.Groups)
	}
	if err := a.MigrateGuestGroup(ctx); err != nil { // zweiter Lauf: nichts zu tun
		t.Fatal(err)
	}
	if err := a.DeleteGroup(ctx, GuestGroup); !errors.Is(err, ErrDefaultGroup) {
		t.Fatal("teamguests loeschbar:", err)
	}

	// SMB-Gast
	if err := a.EnsureSMBGuest(ctx, "NTHASH"); err != nil {
		t.Fatal(err)
	}
	u, ok := a.get(ctx, SMBGuestName)
	if !ok || !u.SMBGuest || !u.Disabled || u.NTHash != "NTHASH" || len(handGroups(u)) != 0 {
		t.Fatalf("SMB-Gast falsch angelegt: %+v", u)
	}
	if _, ok := a.verify(ctx, SMBGuestName, "guest"); ok {
		t.Fatal("Web-Login fuer SMB-Gast")
	}
	if err := a.ResetPassword(ctx, SMBGuestName, "Neues-Passwort-1", false); !errors.Is(err, ErrSMBGuest) {
		t.Fatal("Passwort aenderbar:", err)
	}
	if err := a.DeleteUser(ctx, SMBGuestName); !errors.Is(err, ErrSMBGuest) {
		t.Fatal("loeschbar:", err)
	}
	if err := a.RenameUser(ctx, SMBGuestName, "gast2"); !errors.Is(err, ErrSMBGuest) {
		t.Fatal("umbenennbar:", err)
	}
	if err := a.SetUserGroups(ctx, SMBGuestName, []string{GuestGroup}); !errors.Is(err, ErrSMBGuest) {
		t.Fatal("Gruppen setzbar:", err)
	}
	yes, no := true, false
	if err := a.SetFlags(ctx, SMBGuestName, &yes, nil); !errors.Is(err, ErrSMBGuest) {
		t.Fatal("Admin setzbar:", err)
	}
	if err := a.SetFlags(ctx, SMBGuestName, nil, &no); err != nil {
		t.Fatal("aktivieren:", err)
	}
	SMBGuestNTHash = "GUESTHASH" // 0.80.1: fester Hash, Anmeldung moeglich sobald aktiviert
	if h, ok := a.NTHashOf(ctx, SMBGuestName); !ok || h != "GUESTHASH" {
		t.Fatal("Gast-Hash nicht geliefert:", h, ok)
	}
	if h, ok := a.NTHashOf(ctx, "GUEST"); !ok || h != "GUESTHASH" { // Clients schreiben den Namen gross
		t.Fatal("GUEST (gross) nicht erkannt")
	}
	dis := true
	if err := a.SetFlags(ctx, SMBGuestName, nil, &dis); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.NTHashOf(ctx, SMBGuestName); ok {
		t.Fatal("deaktivierter Gast darf sich nicht anmelden")
	}
	if err := a.SetFlags(ctx, SMBGuestName, nil, &no); err != nil {
		t.Fatal(err)
	}
	if err := a.EnsureSMBGuest(ctx, "NTHASH"); err != nil { // Neustart: Zustand bleibt (aktiviert)
		t.Fatal(err)
	}
	if u, _ := a.get(ctx, SMBGuestName); u.Disabled {
		t.Fatal("Neustart hat den Gast wieder deaktiviert")
	}
}
