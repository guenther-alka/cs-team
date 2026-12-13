package main

// smbdatadir.go (0.84.0): ACL-Dateien und SMB-Audit liegen im Speicherordner, damit sie mit dem Dataset
// repliziert werden und im Failover zur Verfuegung stehen:
//
//	<CS_DIR>/.csteam/acl/@primary.json     cs-team-Freigabe
//	<Freigabe>/.csteam/acl.json            weitere Freigaben (0.85.0): die Rechte wandern mit Backup, Sync und
//	                                       Snapshot der Freigabe mit; .csteam ist ueber SMB nie sichtbar
//	<CS_DIR>/.csteam/audit/                Tagesdateien (CS_AUDIT_DIR bzw. die Einstellung "Ordner" gehen vor)
//
// Ohne Ordner-Speicher (S3 oder Arbeitsspeicher, kein CS_DIR) bleibt es beim bisherigen Ort (neben der
// Freigabe bzw. neben der team.cfg). Aeltere Dateien werden beim Start einmal an den neuen Ort verschoben.

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// dataSub: <CS_DIR>/.csteam/<name>, leer ohne Ordner-Speicher
func dataSub(name string) string {
	d := os.Getenv("CS_DIR")
	if d == "" {
		return ""
	}
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	return filepath.Join(d, ".csteam", name)
}

// inShareACLFile (0.85.0): ACL-Datei einer weiteren Freigabe in der Freigabe selbst
func inShareACLFile(root string) string { return filepath.Join(root, ".csteam", "acl.json") }

func aclFileExists(p string) bool {
	if _, err := os.Stat(p); err == nil {
		return true
	}
	_, err := os.Stat(p + ".journal")
	return err == nil
}

// shareACLFileFor: die verwendete ACL-Datei - in der Freigabe, ausser es liegt dort noch keine, wohl aber am
// bisherigen Ort (nicht uebernommen: Freigabe nicht beschreibbar, nicht eingehaengt, Standby)
func shareACLFileFor(name, root, primaryRoot string) string {
	p, old := inShareACLFile(root), shareACLPath(name, primaryRoot)
	if !aclFileExists(p) && aclFileExists(old) {
		return old
	}
	return p
}

// copiedACLFile: kopiert eine ACL-Datei samt Begleitdateien in die Freigabe; die alten bleiben als Kopie.
// Nicht bei leerem Ordner (nicht eingehaengtes Dateisystem: ein Ordner .csteam wuerde das Einhaengen verhindern).
func copiedACLFile(newp, oldp string) string {
	if aclFileExists(newp) || !aclFileExists(oldp) {
		return newp
	}
	root := filepath.Dir(filepath.Dir(newp))
	if l, err := os.ReadDir(root); err != nil || len(l) == 0 {
		return oldp
	}
	if err := os.MkdirAll(filepath.Dir(newp), 0o700); err != nil {
		log.Printf("acl: cannot create %s: %v (the ACL file stays at %s)", filepath.Dir(newp), err, oldp)
		return oldp
	}
	m, _ := filepath.Glob(oldp + "*")
	var done []string
	for _, f := range m {
		dst := newp + f[len(oldp):]
		b, err := os.ReadFile(f)
		if err == nil {
			err = os.WriteFile(dst, b, 0o600)
		}
		if err != nil {
			log.Printf("acl: copying %s failed: %v (the ACL file stays at %s)", f, err, oldp)
			for _, d := range done {
				os.Remove(d)
			}
			return oldp
		}
		done = append(done, dst)
	}
	log.Printf("acl: copied %s to %s (the ACLs now belong to the share)", oldp, newp)
	return newp
}

// legacyShareACLFile / legacyPrimaryACLFile: bisheriger Ort (neben dem Freigabebaum der cs-team-Freigabe)
func legacyShareACLFile(name, primaryRoot string) string {
	return filepath.Join(filepath.Dir(primaryRoot), ".smb-acl-"+strings.ToLower(name)+".json")
}

func legacyPrimaryACLFile(primaryRoot string) string {
	return filepath.Join(filepath.Dir(primaryRoot), ".smb-acl.json")
}

// shareACLPath: bisheriger zentraler Ort der ACL-Datei einer weiteren Freigabe (bis 0.84)
func shareACLPath(name, primaryRoot string) string {
	if d := dataSub("acl"); d != "" {
		return filepath.Join(d, strings.ToLower(name)+".json")
	}
	return legacyShareACLFile(name, primaryRoot)
}

// primaryACLFile: ACL-Datei der cs-team-Freigabe ("@" kommt in Freigabenamen nicht vor)
func primaryACLFile(primaryRoot string) string {
	if d := dataSub("acl"); d != "" {
		return filepath.Join(d, "@primary.json")
	}
	return legacyPrimaryACLFile(primaryRoot)
}

// migratedACLFile: verschiebt eine ACL-Datei samt Begleitdateien (.journal, .sha256, .bakN ...) vom alten an
// den neuen Ort, sofern am neuen Ort noch keine liegt; liefert den neuen Pfad. Nie im Standby aufrufen.
func migratedACLFile(newp, oldp string) string {
	if newp == oldp {
		return newp
	}
	if _, err := os.Stat(newp); err == nil {
		return newp
	}
	if _, err := os.Stat(newp + ".journal"); err == nil {
		return newp
	}
	_, e1 := os.Stat(oldp)
	_, e2 := os.Stat(oldp + ".journal")
	if e1 != nil && e2 != nil {
		return newp
	}
	if err := os.MkdirAll(filepath.Dir(newp), 0o700); err != nil {
		log.Printf("acl: cannot create %s: %v (the ACL file stays at %s)", filepath.Dir(newp), err, oldp)
		return oldp
	}
	m, _ := filepath.Glob(oldp + "*")
	for _, f := range m {
		if moveFile(f, newp+f[len(oldp):]) != nil {
			log.Printf("acl: moving %s failed (the ACL file stays at %s)", f, oldp)
			return oldp
		}
	}
	log.Printf("acl: moved %s to %s (the storage folder is replicated)", oldp, newp)
	return newp
}

// migrateAuditDir: Tagesdateien aus dem alten Ordner in den neuen verschieben, wenn dieser noch leer ist
func migrateAuditDir(newDir, oldDir string) {
	if newDir == oldDir {
		return
	}
	if l, _ := os.ReadDir(newDir); len(l) > 0 {
		return
	}
	l, err := os.ReadDir(oldDir)
	if err != nil || len(l) == 0 {
		return
	}
	if os.MkdirAll(newDir, 0o700) != nil {
		return
	}
	n := 0
	for _, e := range l {
		if e.IsDir() {
			continue
		}
		if moveFile(filepath.Join(oldDir, e.Name()), filepath.Join(newDir, e.Name())) == nil {
			n++
		}
	}
	if n > 0 {
		log.Printf("smb audit: moved %d files from %s to %s", n, oldDir, filepath.Clean(newDir))
	}
}

// moveFile: umbenennen, ueber Dateisystemgrenzen kopieren und loeschen
func moveFile(src, dst string) error {
	if os.Rename(src, dst) == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	fi, err := in.Stat()
	if err != nil {
		in.Close()
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		in.Close()
		return err
	}
	_, err = io.Copy(out, in)
	in.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return err
	}
	return os.Remove(src)
}
