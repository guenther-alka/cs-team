package auth

import "context"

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

// NTHashOf liefert den gespeicherten NT-Hash eines Kontos (leer = noch keiner gesetzt, z.B. vor dem
// ersten Login nach dem Umstellen auf Mode=internal, oder Konto unbekannt/gesperrt).
func (a *Auth) NTHashOf(ctx context.Context, name string) (string, bool) {
	u, ok := a.get(ctx, name)
	if !ok || u.Disabled || u.SMBGuest { // SMB-Gast: Anmeldung erst mit Gast-Freigaben (Schritt 4)
		return "", false
	}
	return u.NTHash, true
}
