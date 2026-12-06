package auth

import (
	"context"
	"testing"

	"cs-team/store"
)

// Analyse P0: Import darf Sysadmin nicht entmachten/deaktivieren, Admin nur durch den Sysadmin;
// Gruppen-Admins exportieren nie Hashes oder Geheimnisse.
func TestBulkGuards(t *testing.T) {
	ctx := context.Background()
	a := New(store.NewMem())
	sctx := adminCtx(ctx, "anna")
	if err := a.Bootstrap(ctx, "anna", "annageheim1"); err != nil {
		t.Fatal(err)
	}
	if err := a.AddUser(sctx, "eva", "evageheim11", true, []string{DefaultGroup}); err != nil {
		t.Fatal(err)
	}
	if err := a.AddUser(sctx, "bob", "bobgeheim11", false, []string{DefaultGroup}); err != nil {
		t.Fatal(err)
	}
	ectx := adminCtx(ctx, "eva") // globaler Admin, nicht Sysadmin
	d := BulkDump{Users: map[string]Account{
		"anna":  {Groups: []string{DefaultGroup}, Disabled: true},
		"bob":   {Groups: []string{DefaultGroup}, Admin: true, Sys: true},
		"neu01": {Groups: []string{DefaultGroup}, Admin: true, Sys: true},
	}}
	res := a.ImportBulk(ectx, d, BulkImportOpts{Create: true, Update: true, GenPW: true})
	if u, _ := a.get(ctx, "anna"); !u.Sys || !u.Admin || u.Disabled {
		t.Fatalf("Sysadmin veraendert: %+v (errors %v)", u, res.Errors)
	}
	for _, n := range []string{"bob", "neu01"} {
		if u, ok := a.get(ctx, n); !ok || u.Admin || u.Sys {
			t.Fatalf("%s: Admin/Sys aus Import uebernommen: %+v %v", n, u, res.Errors)
		}
	}
	// Sysadmin darf Admin vergeben, Sys aber nie
	a.ImportBulk(sctx, BulkDump{Users: map[string]Account{"bob": {Groups: []string{DefaultGroup}, Admin: true, Sys: true}}}, BulkImportOpts{Update: true})
	if u, _ := a.get(ctx, "bob"); !u.Admin || u.Sys {
		t.Fatalf("Sysadmin-Import: %+v", u)
	}
	// Export als Nicht-Admin (Gruppen-Admin): nie Hash
	gctx := context.WithValue(ctx, ctxKey{}, "bob")
	for _, u := range a.ExportBulk(gctx, BulkExportOpts{PW: true, Secrets: true}).Users {
		if u.Hash != "" || u.TOTP != "" {
			t.Fatal("Geheimnisse im Export ohne Admin")
		}
	}
}
