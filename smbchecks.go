package main

// Startpruefungen der SMB-Freigaben (0.82.0, SMB-SETTINGS-PLAN Schritt 5, Pool-Umzug Linux/macOS/Windows).
// Nach jedem Start und jeder Aenderung, danach hoechstens alle 30 s beim Abruf des Status, wird je Freigabe
// geprueft: Pfad vorhanden, lesbar, beschreibbar (ausser Modus "read") und der ACL-Ordner (dateibasierte
// Freigaben) beschreibbar. Ergebnis: Warnung in Einstellungen > SMB und eine Logzeile; die Freigabe wird
// nicht abgeschaltet (Gea: Warnen + Status in der Oberflaeche). Port 445 belegt meldet der Start selbst (error).
// Die Codes werden in der Oberflaeche uebersetzt (missing, notdir, unreadable, notwritable, aclnotwritable).

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"cs-team/safe"
	"cs-team/smb"
)

const checkEvery = 30 * time.Second

// writable: kurz eine versteckte Datei anlegen und wieder loeschen (zeigt auch Besitzer-/Rechteprobleme nach einem Umzug)
func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".cs-probe-*")
	if err != nil {
		return false
	}
	n := f.Name()
	f.Close()
	os.Remove(n)
	return true
}

// probeShare: Warncodes einer Freigabe (leer = in Ordnung); aclDir nur fuer dateibasierte Freigaben
func probeShare(mode, path, aclDir string) []string {
	if mode == smb.ShareOff {
		return nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return []string{"missing"}
	}
	if !fi.IsDir() {
		return []string{"notdir"}
	}
	f, err := os.Open(path)
	if err != nil {
		return []string{"unreadable"}
	}
	_, err = f.Readdirnames(1)
	f.Close()
	if err != nil && err != io.EOF {
		return []string{"unreadable"}
	}
	var w []string
	if mode != smb.ShareRead && !haSecondaryRead && !writable(path) {
		w = append(w, "notwritable")
	}
	if mode == smb.ShareFiles && !haSecondaryRead && aclDir != "" && !writable(aclDir) {
		w = append(w, "aclnotwritable")
	}
	return w
}

// runChecks: alle Freigaben pruefen (laeuft im Hintergrund, ein haengender Mount blockiert den Start nicht)
func (k *smbCtl) runChecks(c smbSettings) {
	pn, pr := primaryShare()
	type item struct{ name, mode, path string }
	pm := smb.ShareFiles // Modus der cs-team-Freigabe (0.82.1)
	if smb.ValidPrimaryMode(c.PrimaryMode) {
		pm = c.PrimaryMode
	}
	items := []item{{pn, pm, pr}}
	for _, x := range c.Shares {
		items = append(items, item{x.Name, x.Mode, x.Path})
	}
	aclDir := filepath.Dir(pr)
	res := map[string][]string{}
	for _, it := range items {
		if w := probeShare(it.mode, it.path, aclDir); len(w) > 0 {
			res[it.name] = w
		}
	}
	k.mu.Lock()
	old := k.checks
	k.checks, k.checkedAt, k.checking = res, time.Now(), false
	k.mu.Unlock()
	for n, w := range res {
		if len(old[n]) == 0 || len(old[n]) != len(w) { // nur Aenderungen ins Log
			log.Printf("smb: share %q: %v (path, owner or permissions - after a pool move check the mount and the owner)", n, w)
		}
	}
}

// refreshChecks: beim Statusabruf erneut pruefen, wenn das Ergebnis aelter als checkEvery ist (k.mu gehalten)
func (k *smbCtl) refreshChecks(c smbSettings) {
	if time.Since(k.checkedAt) > checkEvery {
		k.startChecks(c)
	}
}

// startChecks: Pruefung im Hintergrund anstossen (nur bei laufendem eigenem Server); k.mu muss gehalten werden
func (k *smbCtl) startChecks(c smbSettings) {
	if k.srv == nil || k.checking {
		return
	}
	k.checking = true
	safe.Go("smb share checks", func() { k.runChecks(c) })
}
