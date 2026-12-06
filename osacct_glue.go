package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"sort"

	"cs-team/auth"
	"cs-team/osacct"
	"cs-team/store"
)

// newOSAccounts (0.72): CS_OSACCOUNTS=1 legt fuer Mitglieder exportierter Gruppen Betriebssystem-Konten an (illumos, Windows),
// damit der cs-team-Rechner mit denselben Namen und Passwoertern SMB-Server sein kann (osacct). Kein HA/Failover mehr
// (zurueckgebaut 2026-12-04, siehe osacct-Paketkommentar); genutzt wird nur noch Konten-/Gruppenabgleich und der
// Passwort-Abgleich im Klartextmoment der cs-team-Anmeldung.
func newOSAccounts(st store.Store, a *auth.Auth, host string, readOnly, on bool) *osacct.Mgr {
	if !on { // Betriebsart "osaccounts" aus system/smb.json (smbsettings.go)
		return nil
	}
	b := osacct.New()
	if b == nil {
		log.Printf("osaccounts: not supported on %s (CS_OSACCOUNTS ignored)", runtime.GOOS)
		return nil
	}
	return &osacct.Mgr{St: st, B: b, Host: host, ReadOnly: readOnly, Logf: log.Printf, Src: osSrc(a)}
}

func osSrc(a *auth.Auth) func(context.Context) ([]osacct.User, []osacct.Group, osacct.Group) {
	return func(ctx context.Context) ([]osacct.User, []osacct.Group, osacct.Group) {
		us, gs := a.ExportDataOS(ctx) // mit Spiegelkonten (0.72): Passwort ab der naechsten Anmeldung
		member := map[string][]string{}
		var groups []osacct.Group
		for _, g := range gs {
			groups = append(groups, osacct.Group{Name: g.Name, Gid: g.Gid})
			for _, n := range g.Members {
				member[n] = append(member[n], g.Name)
			}
		}
		prim := osacct.Group{Name: auth.DefaultGroup}
		for _, g := range gs { // Gid der Standardgruppe aus der Gruppenliste, nicht vom zuletzt gelesenen Konto
			if g.Name == auth.DefaultGroup && g.Gid > 0 {
				prim.Gid = g.Gid
			}
		}
		var users []osacct.User
		for _, u := range us {
			if prim.Gid == 0 && u.Gid > 0 { // Rueckfall: erstes Konto mit primaerer Gid
				prim.Gid = u.Gid
			}
			if len(member[u.Name]) == 0 { // nur Mitglieder exportierter Gruppen
				continue
			}
			users = append(users, osacct.User{Name: u.Name, Uid: u.Uid, Gid: u.Gid, Groups: member[u.Name]})
		}
		return users, groups, prim
	}
}

// osAccountsCmd: cs-team osaccounts sync | status
func osAccountsCmd(m *osacct.Mgr, cmd string) {
	ctx := context.Background()
	if m == nil {
		log.Fatal("osaccounts: CS_OSACCOUNTS=1 not set or not supported on this system")
	}
	var err error
	switch cmd {
	case "sync":
		err = m.Reconcile(ctx)
	case "status":
		var s osacct.State
		s, err = m.LoadState(ctx)
		if err == nil {
			b, _ := json.MarshalIndent(s, "", " ")
			fmt.Println(string(b))
			var us []string
			for u := range s.Users {
				us = append(us, u)
			}
			sort.Strings(us)
			fmt.Printf("this host: %s, managed accounts: %v\n", m.Host, us)
		}
	default:
		log.Fatal("usage: cs-team osaccounts sync|status")
	}
	if err != nil {
		log.Fatal("osaccounts: ", err)
	}
	fmt.Println("ok: osaccounts", cmd)
}
