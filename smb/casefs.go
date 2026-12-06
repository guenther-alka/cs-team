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
	if ins, ok := zfsCaseInsensitive(root); ok { // 0.82.6: ZFS-Eigenschaft statt Probe (auch bei gesperrtem/nicht eingehaengtem Dataset)
		return ins
	}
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

// zfsCaseInsensitive (0.82.6): casesensitivity des Datasets, das root enthaelt. ok=false, wenn root nicht auf ZFS liegt
// oder zfs fehlt (dann gilt die Probe). insensitive: ja; sensitive und mixed: nein (wie oben). Der Wert gilt
// auch, wenn das Dataset noch gesperrt (verschluesselt, nicht eingehaengt) ist: die Eigenschaft ist lesbar, die
// Probe wuerde dann den leeren Ordner im uebergeordneten Dataset messen.
func zfsCaseInsensitive(root string) (insensitive, ok bool) {
	ds := datasetOf(root)
	if ds == "" {
		return false, false
	}
	out, err := quotaRun("get", "-H", "-o", "value", "casesensitivity", ds)
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(out) {
	case "insensitive":
		return true, true
	case "sensitive", "mixed":
		return false, true
	}
	return false, false
}
