package main

import (
	"strings"
	"testing"

	"cs-team/auth"
)

// TestLoginMode (0.79.2): Anmeldemodus admins / usermenu wirkt sofort, Admins sind nie betroffen.
func TestLoginMode(t *testing.T) {
	srv, _ := setup(t)
	defer srv.Close()
	mode := ""
	auth.LoginMode = func() string { return mode }
	defer func() { auth.LoginMode = nil }()

	if c, _ := req(t, srv, "bob", "GET", "/api/files", ""); c == 403 {
		t.Fatal("normal: bob muss arbeiten koennen")
	}
	mode = "admins"
	if c, b := req(t, srv, "bob", "GET", "/api/me", ""); c != 200 || !strings.Contains(b, `"lmode":"admins"`) {
		t.Fatal("admins: /api/me muss frei sein und den Modus nennen:", c, b)
	}
	for _, p := range []string{"/api/files", "/api/me/export", "/webdav/", "/dav/bob/cal/"} {
		if c, _ := req(t, srv, "bob", "GET", p, ""); c != 403 {
			t.Fatal("admins: gesperrt erwartet:", p, c)
		}
	}
	if c, _ := req(t, srv, "anna", "GET", "/api/files", ""); c == 403 {
		t.Fatal("admins: Admin darf immer")
	}
	mode = "usermenu"
	if c, _ := req(t, srv, "bob", "GET", "/api/me/export", ""); c != 200 {
		t.Fatal("usermenu: Konto-Seite muss frei sein:", c)
	}
	for _, p := range []string{"/api/files", "/webdav/", "/api/users", "/dav/bob/cal/"} {
		if c, _ := req(t, srv, "bob", "GET", p, ""); c != 403 {
			t.Fatal("usermenu: gesperrt erwartet:", p, c)
		}
	}
	if c, b := req(t, srv, "anna", "GET", "/api/me", ""); c != 200 || strings.Contains(b, `"lmode":"usermenu"`) {
		t.Fatal("Admin sieht keine Einschraenkung:", c, b)
	}
	mode = ""
	if c, _ := req(t, srv, "bob", "GET", "/api/files", ""); c == 403 {
		t.Fatal("zurueck auf normal: bob muss wieder arbeiten koennen")
	}
}
