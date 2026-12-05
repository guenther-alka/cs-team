package smb

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// caseInsensitiveFS (0.77.7): oeffnet das Dateisystem unter root Namen ohne Ruecksicht auf Gross-/
// Kleinschreibung? Gemessen statt aus dem Betriebssystem geraten: NTFS und APFS meist ja, ZFS je
// nach casesensitivity des Datasets (insensitive: ja; sensitive und mixed: nein - mixed wirkt nur
// fuer den Kernel-SMB-Server, POSIX-open bleibt exakt). Probe: kurz eine Punktdatei mit
// Kleinbuchstaben anlegen und in Grossbuchstaben abfragen. Schlaegt das Anlegen fehl (schreibgeschuetzt),
// gilt "ja" - die strengere Annahme fuer die ACL-Schluessel (eine Schreibweise darf einen Deny nie umgehen).
func caseInsensitiveFS(root string) bool {
	var r [6]byte
	rand.Read(r[:])
	name := ".cs-case-probe-" + hex.EncodeToString(r[:]) // hex: nur Ziffern und a-f
	p := filepath.Join(root, name)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("smb: case probe in %q failed (%v) - assuming case-insensitive", root, err)
		return true
	}
	f.Close()
	defer os.Remove(p)
	_, err = os.Stat(filepath.Join(root, strings.ToUpper(name)))
	return err == nil
}
