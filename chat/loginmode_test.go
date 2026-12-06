package chat

import (
	"testing"

	"cs-team/store"
)

// 0.79.2: Anmeldemodus regular/admins/usermenu: Vorgabe, Werte, Dauerhaftigkeit.
func TestSettingsLoginMode(t *testing.T) {
	st := store.NewMem()
	s := NewSettings(st, SMTP{}, false)
	if s.LoginMode() != "" {
		t.Fatal("Vorgabe: normal")
	}
	if s.setLoginMode("alle") == nil || s.setLoginMode("Admins") == nil {
		t.Fatal("ungueltiger Modus angenommen")
	}
	if err := s.setLoginMode("admins"); err != nil || s.LoginMode() != "admins" {
		t.Fatal(err, s.LoginMode())
	}
	s2 := NewSettings(st, SMTP{}, false)
	if s2.LoginMode() != "admins" {
		t.Fatal("nicht gespeichert:", s2.LoginMode())
	}
	if err := s2.setLoginMode("usermenu"); err != nil || s2.LoginMode() != "usermenu" {
		t.Fatal(err, s2.LoginMode())
	}
	if err := s2.setLoginMode("regular"); err != nil || s2.LoginMode() != "" {
		t.Fatal("regular muss auf normal zurueckstellen:", err, s2.LoginMode())
	}
}
