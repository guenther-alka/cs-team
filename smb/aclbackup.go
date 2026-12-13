package smb

// aclbackup.go (0.84.0): Schutz der ACL-Dateien (.smb-acl*.json). Die Datei ist der Zustand der Rechte, kein Log -
// deshalb keine Rotation nach Groesse, sondern
//   - Pruefsumme: neben der Datei liegt <datei>.sha256 (aktuelle und vorherige Summe, damit auch ein Absturz
//     zwischen Sidecar und Umbenennen nichts meldet). Stimmt sie beim Laden nicht, gilt die Datei als beschaedigt:
//     die Freigabe bleibt aus (fail closed, wie bei unlesbarem JSON), bis ein Backup zurueckgespielt ist.
//   - Backups: vor dem Ueberschreiben wird die bisherige Datei, hoechstens einmal je Abstand, als <datei>.bak1
//     gesichert (aelteres rutscht nach .bak2 ...); aclBackupKeep Stueck bleiben.
//   - Wiederherstellen: ein Backup zurueckspielen (die aktuelle Datei wird vorher als .pre-restore gesichert).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var (
	aclBackupKeep  atomic.Int32 // Anzahl Backups, 0 = keine
	aclBackupEvery atomic.Int64 // Mindestabstand in Sekunden
)

func init() {
	aclBackupKeep.Store(7)
	aclBackupEvery.Store(24 * 3600)
}

// SetAclBackup: Anzahl der Backups (0 = aus, hoechstens 50) und Mindestabstand
func SetAclBackup(keep int, every time.Duration) {
	if keep < 0 {
		keep = 0
	}
	if keep > 50 {
		keep = 50
	}
	if every < time.Minute {
		every = time.Minute
	}
	aclBackupKeep.Store(int32(keep))
	aclBackupEvery.Store(int64(every / time.Second))
}

func aclSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func sumLines(path string) []string {
	b, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return nil
	}
	var l []string
	for _, x := range strings.Fields(string(b)) {
		l = append(l, x)
	}
	return l
}

// checkSum: stimmt der Inhalt mit der Sidecar-Datei? Ohne Sidecar (Datei aus aelterer Version) gilt sie als gut.
func checkSum(path string, b []byte) error {
	l := sumLines(path)
	if len(l) == 0 {
		return nil
	}
	s := aclSum(b)
	for _, x := range l {
		if s == x {
			return nil
		}
	}
	return fmt.Errorf("acl store %s: checksum does not match (file changed outside cs-team or damaged) - restore a backup in Settings > SMB", path)
}

// writeSum: Sidecar mit neuer und bisheriger Summe, atomar
func writeSum(path, sum string) error {
	content := sum + "\n"
	if l := sumLines(path); len(l) > 0 && l[0] != sum {
		content += l[0] + "\n"
	}
	tmp := path + ".sha256.tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path+".sha256"); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// backupLocked: bisherige Datei sichern, wenn der Abstand seit dem letzten Backup erreicht ist.
// Fehler werden nicht gemeldet: ein fehlendes Backup darf das Speichern der Rechte nie verhindern.
func (s *jsonAclStore) backupLocked() {
	keep := int(aclBackupKeep.Load())
	for i := keep + 1; i <= 50; i++ { // verkleinerte Anzahl: Ueberzaehlige entfernen
		if os.Remove(fmt.Sprintf("%s.bak%d", s.path, i)) != nil {
			break
		}
	}
	if keep <= 0 {
		return
	}
	if _, err := os.Stat(s.path); err != nil {
		return // noch keine Datei: nichts zu sichern
	}
	if fi, err := os.Stat(s.path + ".bak1"); err == nil && time.Since(fi.ModTime()) < time.Duration(aclBackupEvery.Load())*time.Second {
		return
	}
	for i := keep - 1; i >= 1; i-- {
		os.Rename(fmt.Sprintf("%s.bak%d", s.path, i), fmt.Sprintf("%s.bak%d", s.path, i+1))
	}
	_ = copyFile(s.path, s.path+".bak1")
}

// AclBackupInfo: ein Backup einer ACL-Datei
type AclBackupInfo struct {
	Name    string    `json:"name"` // bak1 ...
	Time    time.Time `json:"time"`
	Size    int64     `json:"size"`
	Entries int       `json:"entries"` // nur bei deep
}

// AclFileStatus: Zustand einer ACL-Datei
type AclFileStatus struct {
	Path       string          `json:"path"`
	Exists     bool            `json:"exists"`
	Bytes      int64           `json:"bytes"`
	Modified   time.Time       `json:"modified"`
	Entries    int             `json:"entries"` // nur bei deep
	OK         bool            `json:"ok"`
	Err        string          `json:"err,omitempty"`
	Journal    int64           `json:"journal"`              // Groesse der Journaldatei (0.84.0)
	JournalOps int             `json:"journalOps,omitempty"` // nur bei deep: abgespielte Aenderungen
	Note       string          `json:"note,omitempty"`       // nur bei deep: Hinweis (z.B. ignorierte letzte Journalzeile)
	Backups    []AclBackupInfo `json:"backups"`
}

// AclFiles: alle dem Server bekannten ACL-Dateien (sortiert)
func AclFiles() []string {
	aclRegMu.Lock()
	defer aclRegMu.Unlock()
	l := make([]string, 0, len(aclReg))
	for p := range aclReg {
		l = append(l, p)
	}
	sort.Strings(l)
	return l
}

func parseAclMap(b []byte) (int, error) {
	m := map[string]Acl{}
	if len(b) == 0 {
		return 0, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return 0, err
	}
	return len(m), nil
}

// AclFileInfo: Zustand lesen; deep liest und prueft den Inhalt (Summe, JSON, Anzahl), sonst nur Dateiangaben
func AclFileInfo(path string, deep bool) AclFileStatus {
	st := AclFileStatus{Path: path, OK: true, Backups: []AclBackupInfo{}}
	fi, err := os.Stat(path)
	if err == nil {
		st.Exists, st.Bytes, st.Modified = true, fi.Size(), fi.ModTime()
	} else if !os.IsNotExist(err) {
		st.OK, st.Err = false, err.Error()
	}
	if ji, jerr := os.Stat(path + ".journal"); jerr == nil {
		st.Journal = ji.Size()
	}
	if deep && (st.Exists || st.Journal > 0) { // Momentaufnahme (Summe, JSON) und Journal pruefen, nichts veraendern
		t := newJSONAclStore0(path)
		t.ro = true
		t.mu.Lock()
		lerr := t.ensureLoaded()
		t.mu.Unlock()
		if lerr != nil {
			st.OK, st.Err = false, lerr.Error()
		} else {
			st.Entries, st.JournalOps, st.Note = len(t.m), t.jops, t.jwarn
		}
	}
	if !deep {
		if w := aclExternal(path); w != "" {
			st.OK, st.Err = false, w
		}
	}
	for i := 1; i <= 50; i++ {
		bp := fmt.Sprintf("%s.bak%d", path, i)
		bi, berr := os.Stat(bp)
		if berr != nil {
			break
		}
		info := AclBackupInfo{Name: "bak" + strconv.Itoa(i), Time: bi.ModTime(), Size: bi.Size()}
		if deep {
			if b, rerr := os.ReadFile(bp); rerr == nil {
				info.Entries, _ = parseAclMap(b)
			}
		}
		st.Backups = append(st.Backups, info)
	}
	return st
}

var aclBakNameRE = regexp.MustCompile(`^bak([1-9][0-9]?)$`)

// RestoreAclBackup: Backup name (bak1 ...) der bekannten ACL-Datei path zurueckspielen und im laufenden
// Server neu laden. Die bisherige Datei bleibt als <datei>.pre-restore erhalten.
func RestoreAclBackup(path, name string) error {
	if !aclBakNameRE.MatchString(name) {
		return fmt.Errorf("invalid backup name")
	}
	aclRegMu.Lock()
	st := aclReg[path]
	aclRegMu.Unlock()
	if st == nil {
		return fmt.Errorf("unknown ACL file")
	}
	src := path + "." + name
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if _, err := parseAclMap(b); err != nil {
		return fmt.Errorf("backup %s is not valid: %v", name, err)
	}
	st.ioMu.Lock() // kein laufendes Schreiben darf die zurueckgespielte Datei danach ueberschreiben (Reihenfolge ioMu -> mu)
	defer st.ioMu.Unlock()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.jbuf, st.forceSnap = nil, false
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.dirty = false
	if _, err := os.Stat(path); err == nil {
		_ = copyFile(path, path+".pre-restore")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := writeSum(path, aclSum(b)); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	os.Remove(path + ".journal") // gehoert zur ueberschriebenen Momentaufnahme
	st.jSize, st.baseSum = 0, ""
	st.loaded, st.bad = false, nil // beim naechsten Zugriff neu laden
	st.m = map[string]Acl{}
	st.pre = map[string]int{}
	return nil
}
