package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cs-team/store"
)

// confirm: Konto mit 2FA braucht Passwort + Code (Jahreswechsel/Loeschen), ohne 2FA genuegt das Passwort.
func TestConfirm2FA(t *testing.T) {
	ForceChange = false
	ctx := context.Background()
	now := time.Unix(1700000000, 0)
	totpNow = func() time.Time { return now }
	defer func() { totpNow = time.Now }()
	a := New(store.NewMem())
	if err := a.Bootstrap(ctx, "root", "rootrootroot"); err != nil {
		t.Fatal(err)
	}
	if c, m := a.confirm(req().r, "rootrootroot"); c != 0 {
		t.Fatalf("ohne 2FA: %d %s", c, m)
	}
	const sec = "JBSWY3DPEHPK3PXP"
	a.mutate(ctx, func(m map[string]Account) error { u := m["root"]; u.TOTP = sec; m["root"] = u; return nil })
	if c, _ := a.confirm(req().r, "rootrootroot"); c == 0 {
		t.Fatal("2FA-Konto ohne Code bestaetigt")
	}
	k, _ := b32.DecodeString(sec)
	if c, m := a.confirm(req().r, "rootrootroot"+hotp(k, uint64(now.Unix()/30), 6)); c != 0 {
		t.Fatalf("Passwort+Code: %d %s", c, m)
	}
	if c, _ := a.confirm(req().r, "falschfalsch"+hotp(k, uint64(now.Unix()/30+1), 6)); c == 0 {
		t.Fatal("falsches Passwort bestaetigt")
	}
}

func req() struct{ r *http.Request } {
	r := httptest.NewRequest("POST", "/x", nil)
	return struct{ r *http.Request }{r.WithContext(context.WithValue(r.Context(), ctxKey{}, "root"))}
}

// ensureDir: ein in cs-team deaktiviertes Spiegelkonto wird durch die Verzeichnis-Anmeldung nicht reaktiviert.
func TestEnsureDirKeepsDisabled(t *testing.T) {
	ctx := context.Background()
	a := New(store.NewMem())
	id := loginID{Key: "lehrer@schule.de", Name: "lehrer", Realm: "schule.de", Source: "dir"}
	if _, err := a.ensureDir(ctx, id, DirUser{}, "Egal-egal-1"); err != nil {
		t.Fatal(err)
	}
	a.mutate(ctx, func(m map[string]Account) error { u := m[id.Key]; u.Disabled = true; m[id.Key] = u; return nil })
	if _, err := a.ensureDir(ctx, id, DirUser{}, "Egal-egal-1"); err == nil {
		t.Fatal("deaktiviertes Konto angemeldet")
	}
	if u, _ := a.get(ctx, id.Key); !u.Disabled {
		t.Fatal("Konto reaktiviert")
	}
}
