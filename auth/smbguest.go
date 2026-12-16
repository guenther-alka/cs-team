package auth

// SMB-Gastkonto "guest" (0.77.8): immer vorhanden, nur fuer SMB, Passwort immer "guest" (nicht aenderbar),
// Vorgabe deaktiviert, nicht loesch-/umbenennbar, ohne Gruppen, kein Web-Login, kein Admin.
// Freigaben im Modus "guest" (Schritt 4) lassen genau dieses Konto zu; bis dahin verweigert SMB die Anmeldung.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"time"
)

const SMBGuestName = "guest"

var ErrSMBGuest = errors.New("SMB guest account 'guest': password is always 'guest'; it cannot be deleted, renamed, grouped or made admin")

// EnsureSMBGuest legt das Konto an, falls es fehlt (ntHash = NT-Hash von "guest").
func (a *Auth) EnsureSMBGuest(ctx context.Context, ntHash string) error {
	return a.mutate(ctx, func(m map[string]Account) error {
		u, ok := m[SMBGuestName]
		if ok && !u.SMBGuest {
			log.Printf("auth: account %q exists and is not the SMB guest - left unchanged", SMBGuestName)
			return nil
		}
		if !ok {
			rb := make([]byte, 24)
			rand.Read(rb)
			h, err := hash(hex.EncodeToString(rb)) // nie fuer Web nutzbar (verify lehnt SMBGuest ab)
			if err != nil {
				return err
			}
			u = Account{Hash: h, Disabled: true, SMBGuest: true, Created: time.Now().Format(time.RFC3339)}
		}
		u.NTHash, u.Groups, u.Admin, u.Must, u.Guest = ntHash, nil, false, false, false
		m[SMBGuestName] = u
		return nil
	})
}

// EnableSMBGuest: schaltet das SMB-Konto "guest" ein (anonymer SMB-Server ohne Konfiguration); sonst ist es aus.
func (a *Auth) EnableSMBGuest(ctx context.Context) error {
	return a.mutate(ctx, func(m map[string]Account) error {
		if u, ok := m[SMBGuestName]; ok && u.SMBGuest && u.Disabled {
			u.Disabled = false
			m[SMBGuestName] = u
		}
		return nil
	})
}

// MigrateGuestGroup: alte Gaestegruppe "guests" heisst ab 0.77.8 "teamguests" (Daten ziehen mit); die Gruppe ist immer vorhanden.
func (a *Auth) MigrateGuestGroup(ctx context.Context) error {
	g, _ := a.loadGroups(ctx)
	_, old := g[legacyGuestGroup]
	_, cur := g[GuestGroup]
	if old && !cur {
		if err := runHooks(ctx, legacyGuestGroup, GuestGroup, Carry{Cal: true, Chat: true, Tasks: true}); err != nil {
			return err
		}
		if err := a.renameRecord(ctx, legacyGuestGroup, GuestGroup, true); err != nil {
			return err
		}
		log.Printf("auth: group %q renamed to %q", legacyGuestGroup, GuestGroup)
	}
	return a.ensureGuestGroup(ctx)
}
