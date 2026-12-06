package auth

import (
	"context"
	"strings"
)

// SetNTHash (2026-12-05, SMB Mode=internal): schreibt den NT-Hash eines Kontos in den replizierten
// Speicher (Account.NTHash, siehe auth.go). Gedacht als OnPlain-Haken fuer Mode=internal, analog zu
// osacct.Mgr.Plain, aber ohne host-lokale Datei - der Hash liegt damit auf jedem HA-Mitglied, bevor
// ein Failover je stattfindet (siehe csweb-gui/data/howto.ai/cs-team-smb.info, Abschnitt 2).
// Unbekannte Konten werden stillschweigend uebersprungen (kann bei einem Spiegelkonto zwischen
// Verzeichnispruefung und erstem lokalem Datensatz kurzzeitig vorkommen).
func (a *Auth) SetNTHash(ctx context.Context, name, ntHash string) error {
	return a.mutate(ctx, func(m map[string]Account) error {
		u, ok := m[name]
		if !ok || u.NTHash == ntHash {
			return nil
		}
		u.NTHash = ntHash
		m[name] = u
		return nil
	})
}

// SMBGuestNTHash: NT-Hash von "guest" (main.go setzt osacct.NTHash("guest")).
var SMBGuestNTHash string

// NTHashOf liefert den gespeicherten NT-Hash eines Kontos (leer = noch keiner gesetzt, z.B. vor dem
// ersten Login nach dem Umstellen auf Mode=internal, oder Konto unbekannt/gesperrt).
func (a *Auth) NTHashOf(ctx context.Context, name string) (string, bool) {
	if strings.EqualFold(name, SMBGuestName) { // Clients senden "GUEST"; das Konto heisst "guest"
		name = SMBGuestName
	}
	u, ok := a.get(ctx, name)
	if !ok || u.Disabled {
		return "", false
	}
	if u.SMBGuest { // 0.80.1: Passwort ist immer "guest" -> fester Hash, unabhaengig vom gespeicherten Wert;
		// welche Freigaben das Konto erreicht, entscheidet der SMB-Server (nur Modus "guest")
		return SMBGuestNTHash, SMBGuestNTHash != ""
	}
	return u.NTHash, true
}
