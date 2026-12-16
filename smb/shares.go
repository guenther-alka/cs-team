package smb

// shares.go (0.79.0, SMB-SETTINGS-PLAN Schritt 4): mehrere Freigaben. Die erste ist immer die
// cs-team-Freigabe aus den Startparametern (ShareName/ShareRoot/Acl, Modus "files"); weitere kommen
// aus den Einstellungen (SetShares, sofort wirksam). Modi:
//   files - Zugriff nach gespeicherten ACLs (access.go), wie bisher
//   read  - alle angemeldeten Benutzer nur lesen
//   root  - nur globale Admins (globaladmins), voller Zugriff ohne ACL-Pruefung
//   guest - alle inkl. Konto "guest", voller Zugriff ohne ACL-Pruefung
// Das Konto "guest" kommt nur an Gast-Freigaben.

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

const (
	ShareFiles = "files"
	ShareRead  = "read"
	ShareRoot  = "root"
	ShareGuest = "guest"
	ShareOff   = "off" // eingetragen, aber nicht angeboten

	guestUser = "guest"
)

// Share: eine Freigabe. Acl nur bei Modus files (eigene Datei je Freigabe).
type Share struct {
	Name, Root, Mode string
	Acl              AclBackend
	Snaps            bool // virtueller Ordner .zfs in der Freigabewurzel (ZFS-Snapshots)
	TM               bool // Time-Machine-Ziel (Bonjour _adisk, AAPL FULL_SYNC), nur mit macOS-Unterstuetzung
}

// ValidShareMode: einer der Modi (inkl. off)?
func ValidShareMode(m string) bool {
	return m == ShareFiles || m == ShareRead || m == ShareRoot || m == ShareGuest || m == ShareOff
}

// acl: das ACL-Backend, falls diese Freigabe ACLs prueft
func (sh *Share) acl() AclBackend {
	if sh == nil || sh.Mode != ShareFiles {
		return nil
	}
	return sh.Acl
}

// SetShares: weitere Freigaben (ohne die cs-team-Freigabe) ersetzen. Bestehende Verbindungen auf eine
// entfernte Freigabe behalten ihren Baum bis zum Trennen.
func (s *Server) SetShares(list []*Share) {
	ok := list[:0:0]
	for _, sh := range list {
		if InCsteam(sh.Root) {
			log.Printf("smb: share %q refused: %s lies in a .csteam folder (never shared)", sh.Name, sh.Root)
			continue
		}
		ok = append(ok, sh)
	}
	list = ok
	for _, sh := range list {
		if f, ok := sh.Acl.(interface{ setFold(bool) }); ok && sh.Mode == ShareFiles {
			f.setFold(caseInsensitiveFS(sh.Root))
		}
	}
	s.shmu.Lock()
	s.extra = list
	s.shmu.Unlock()
	if trace {
		log.Printf("smb trace: %d further shares", len(list))
	}
}

// SetPrimarySnaps: .zfs in der cs-team-Freigabe anzeigen
func (s *Server) SetPrimarySnaps(b bool) {
	s.shmu.Lock()
	s.primarySnaps = b
	s.shmu.Unlock()
}

// ValidPrimaryMode: Modus der cs-team-Freigabe (0.82.1): alle ausser guest (das Konto guest bekommt nur weitere Freigaben)
func ValidPrimaryMode(m string) bool {
	return m == ShareFiles || m == ShareRead || m == ShareRoot || m == ShareOff
}

// SetPrimaryMode: Modus der cs-team-Freigabe setzen ("" oder ungueltig/guest = files, wie bisher)
func (s *Server) SetPrimaryMode(m string) {
	if !ValidPrimaryMode(m) {
		m = ShareFiles
	}
	s.shmu.Lock()
	s.primaryMode = m
	s.shmu.Unlock()
}

// isZFSDir: erster Pfadteil ".zfs"?
// hiddenRoots: names hidden at the share root: illumos kernel SMB ($EXTEND), cs-team data (.csteam, 0.82.8) and the system
// folders macOS keeps on every volume (0.83.1: Spotlight, fseventsd, Trashes, VolumeIcon, DocumentRevisions)
var hiddenRoots = []string{"$EXTEND", ".$EXTEND", ".csteam", ".Spotlight-V100", ".fseventsd", ".Trashes", ".VolumeIcon.icns", ".DocumentRevisions-V100"}

// isHiddenRoot: Verwaltungsordner des illumos-Kernel-SMB an der Dataset-Wurzel ($EXTEND, .$EXTEND: Quota-Datei) -
// fuer Clients unsichtbar und nicht erreichbar (wie beim Kernel-SMB selbst).
func isHiddenRoot(rel string) bool {
	if hasCsteam(rel) { // .csteam (Daten von cs-team: ACL, Audit, Konten) auf jeder Ebene, nie per SMB
		return true
	}
	if i := strings.IndexByte(rel, '\\'); i >= 0 {
		rel = rel[:i]
	}
	if rel == "" {
		return false
	}
	for _, h := range hiddenRoots {
		if strings.EqualFold(rel, h) {
			return true
		}
	}
	return false // .csteam: Datenordner von cs-team (0.82.8, Freigabe liegt jetzt vorgabemaessig auf CS_DIR)
}

func isZFSDir(rel string) bool {
	if i := strings.IndexByte(rel, '\\'); i >= 0 {
		rel = rel[:i]
	}
	return strings.EqualFold(rel, ".zfs")
}

// snapPath: virtueller Ordner .zfs der Freigabe = <Dataset>/.zfs/snapshot (resolvePath hat den Pfad bereits geprueft)
func snapPath(root, rel string) string {
	p := filepath.Join(root, ".zfs", "snapshot")
	if i := strings.IndexByte(rel, '\\'); i >= 0 {
		for _, seg := range strings.Split(rel[i+1:], `\`) {
			p = filepath.Join(p, seg)
		}
	}
	return p
}

// shareDirNames: Verzeichnisinhalt; in der Wurzel einer Freigabe mit Snaps zusaetzlich .zfs (unter illumos
// nicht in readdir, aber per Pfad erreichbar - nur an der Wurzel eines Datasets vorhanden)
func shareDirNames(sh *Share, p string) ([]string, error) {
	names, err := readDirNames(p)
	if err == nil { // Stromablage (streams.go) nie anzeigen
		l := names[:0]
		for _, n := range names {
			if n != streamDirName {
				l = append(l, n)
			}
		}
		names = l
	}
	if err == nil && sh != nil { // .csteam in jedem Ordner verstecken, nicht nur an der Wurzel
		k := names[:0]
		for _, n := range names {
			if !strings.EqualFold(n, ".csteam") {
				k = append(k, n)
			}
		}
		names = k
	}
	if err != nil || sh == nil || p != filepath.Clean(sh.Root) {
		return names, err
	}
	l := names[:0]
	hasZFS := false
	for _, n := range names {
		if isHiddenRoot(n) || (!sh.Snaps && strings.EqualFold(n, ".zfs")) {
			continue
		}
		hasZFS = hasZFS || n == ".zfs"
		l = append(l, n)
	}
	names = l
	if !sh.Snaps || hasZFS {
		return names, nil
	}
	if fi, e := os.Stat(filepath.Join(p, ".zfs", "snapshot")); e == nil && fi.IsDir() {
		names = append(names, ".zfs")
	}
	return names, nil
}

// shareList: cs-team-Freigabe zuerst, dann die weiteren
func (s *Server) shareList() []*Share {
	s.shmu.Lock()
	defer s.shmu.Unlock()
	mode := ShareFiles                   // Modus der cs-team-Freigabe (0.82.1); bei einem Wechsel ein neues Share-Objekt, damit bestehende
	if ValidPrimaryMode(s.primaryMode) { // Verbindungen ihren Baum behalten (wie bei den weiteren Freigaben, keine Rechteausweitung)
		mode = s.primaryMode
	}
	if s.primary == nil || s.primary.Root != s.ShareRoot || s.primary.Name != s.ShareName || s.primary.Acl != s.Acl || s.primary.Mode != mode {
		s.primary = &Share{Name: s.ShareName, Root: s.ShareRoot, Mode: mode, Acl: s.Acl}
	}
	s.primary.Snaps = s.primarySnaps
	return append([]*Share{s.primary}, s.extra...)
}

func (s *Server) lookupShare(name string) *Share {
	for _, sh := range s.shareList() {
		if strings.EqualFold(sh.Name, name) {
			return sh
		}
	}
	return nil
}

// shareAllowed: darf dieser Benutzer die Freigabe verbinden?
func (s *Server) shareAllowed(sh *Share, user string) bool {
	if sh.Mode == ShareOff {
		return false
	}
	if strings.EqualFold(user, guestUser) {
		return sh.Mode == ShareGuest || s.GuestRead && sh.Mode == ShareRead // simple mode: guest may read read-only shares
	}
	if sh.Mode == ShareRoot {
		return s.IsAdmin != nil && s.IsAdmin(user)
	}
	return true
}
