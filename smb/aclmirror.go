// aclmirror.go (0.84.0): ACL-Nachfuehrung ins Betriebssystem.
//
// Die ACL-Datei (aclstore.go) bleibt die einzige Quelle der Wahrheit - cs-team prueft Rechte allein daran.
// Damit die Rechte auch dann stimmen, wenn dieselben Daten ausserhalb von cs-team erreichbar sind (vorherige
// Version, Wechsel auf den SMB-Server des Betriebssystems, NFS, lokaler Zugriff), wird jede ACL, die ueber SMB
// gesetzt wird, so gut es geht in die ACL des Dateisystems geschrieben ("best effort"):
//
//	illumos          NFSv4-ACL   /usr/bin/chmod A=...        (ZFS, 1:1 wie Windows)
//	FreeBSD          NFSv4-ACL   setfacl -b / -a 0 ...       (ZFS acltype=nfsv4)
//	Linux            POSIX-ACL   setfacl -b -m ... / -d -m   (verlustbehaftet: kein Deny, nur rwx)
//	macOS            erweiterte  chmod -N / +a# ...
//	Windows          NTFS-ACL    icacls /reset /grant /deny
//
// Regeln: Die Nachfuehrung laeuft im Hintergrund (Warteschlange, je Pfad gilt die letzte ACL), blockiert nie eine
// SMB-Anfrage und kann nie Rechte in cs-team aendern; Fehler werden nur protokolliert. Es wird die wirksame ACL
// (eigene und geerbte Eintraege, resolveACL) uebertragen. Benutzer und Gruppen ohne gleichnamiges Konto im
// Betriebssystem werden ausgelassen. Abschalten: Umgebung CS_ACL_MIRROR=0.
package smb

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// aclMirrorOn: Nachfuehrung an (Vorgabe) oder aus (CS_ACL_MIRROR=0/off/false). Tests schalten sie aus.
var aclMirrorOn = func() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CS_ACL_MIRROR"))) {
	case "0", "off", "false", "no":
		return false
	}
	return true
}()

// mirrorEnt: ein Eintrag in der Form, die die Betriebssystem-ACLs brauchen
type mirrorEnt struct {
	kind  byte // 'u' Benutzer, 'g' Gruppe, 'e' Jeder
	name  string
	deny  bool
	mask  uint32 // NTFS-Zugriffsmaske (die Bits stimmen mit NFSv4 ueberein)
	flags AceFlags
}

const (
	mirrorMaskAll    = 0x001F01FF
	mirrorMaxEnts    = 1000  // mehr Eintraege werden nicht uebertragen
	mirrorMaxQueue   = 50000 // wartende Pfade; darueber wird verworfen (und gezaehlt)
	mirrorCmdTimeout = 20 * time.Second
)

// safeMirrorName: Kontoname, der gefahrlos in eine ACL-Angabe passt (Trenner, Optionen und Sonderzeichen ausgeschlossen)
func safeMirrorName(n string) bool {
	if n == "" || len(n) > 128 || n[0] == '-' || n[0] == '+' {
		return false
	}
	for _, r := range n {
		if r < 0x21 || r == 0x7f || strings.ContainsRune(`,:;/\"'*?<>|=()[]{}$&`+"`", r) {
			return false
		}
	}
	return true
}

// mirrorEnts: ACL (mit SIDs) -> Eintraege mit Kontonamen. Unbekannte SIDs, Konten ohne Namen und fremde SIDs entfallen.
func (s *Server) mirrorEnts(ctx context.Context, acl Acl) []mirrorEnt {
	var dom string
	if s.Store != nil {
		dom, _ = DomainSID(ctx, s.Store)
	}
	var out []mirrorEnt
	for _, a := range acl.Aces {
		if len(out) >= mirrorMaxEnts {
			break
		}
		e := mirrorEnt{deny: a.Type == Deny, flags: a.Flags}
		switch {
		case a.Subject == everyoneSID:
			e.kind = 'e'
		case dom != "" && strings.HasPrefix(a.Subject, dom+"-") && s.LookupID != nil:
			rid, err := strconv.Atoi(a.Subject[len(dom)+1:])
			if err != nil {
				continue
			}
			id, grp := ridToID(rid)
			name, ok := s.LookupID(ctx, id, grp)
			if !ok || !safeMirrorName(name) {
				continue
			}
			e.name = name
			e.kind = 'u'
			if grp {
				e.kind = 'g'
			}
		default:
			continue
		}
		m := a.Mask
		if m == 0 {
			m = rightsToMask(a.Rights)
			if e.deny {
				m &^= maskReadControl // READ_CONTROL kommt nur aus rightsToMask, nicht aus dem Deny des Benutzers
			}
		}
		e.mask = mapGeneric(m) & mirrorMaskAll
		if e.mask == 0 {
			continue
		}
		out = append(out, e)
	}
	return out
}

// --- Befehle je Plattform (reine Funktionen, auf jedem System testbar) ---------------------------------------------

var nfs4Bits = []struct {
	b uint32
	c byte
}{{0x1, 'r'}, {0x2, 'w'}, {0x20, 'x'}, {0x4, 'p'}, {0x10000, 'd'}, {0x40, 'D'}, {0x80, 'a'},
	{0x100, 'A'}, {0x8, 'R'}, {0x10, 'W'}, {0x20000, 'c'}, {0x40000, 'C'}, {0x80000, 'o'}, {0x100000, 's'}}

// nfs4Perms: Kurzform "rwxpdDaARWcCos" (14 Stellen, '-' = nicht gesetzt)
func nfs4Perms(mask uint32) string {
	b := make([]byte, len(nfs4Bits))
	for i, x := range nfs4Bits {
		b[i] = '-'
		if mask&x.b != 0 {
			b[i] = x.c
		}
	}
	return string(b)
}

func nfs4Flags(f AceFlags, isDir bool) string {
	if !isDir {
		return ""
	}
	var b []byte
	if f&FlagObjectInherit != 0 {
		b = append(b, 'f')
	}
	if f&FlagContainerInherit != 0 {
		b = append(b, 'd')
	}
	if f&FlagInheritOnly != 0 {
		b = append(b, 'i')
	}
	if f&FlagNoPropagate != 0 {
		b = append(b, 'n')
	}
	return string(b)
}

// nfs4Specs: NFSv4-Eintraege als "wer:rechte[:vererbung]:allow|deny" (bsd: Vererbungsfeld immer vorhanden)
func nfs4Specs(ents []mirrorEnt, isDir, bsd bool) []string {
	var out []string
	for _, e := range ents {
		if !isDir && e.flags&FlagInheritOnly != 0 {
			continue
		}
		var who string
		switch e.kind {
		case 'e':
			who = "everyone@"
		case 'u':
			who = "user:" + e.name
		default:
			who = "group:" + e.name
		}
		typ := "allow"
		if e.deny {
			typ = "deny"
		}
		fl := nfs4Flags(e.flags, isDir)
		if fl == "" && !bsd {
			out = append(out, who+":"+nfs4Perms(e.mask)+":"+typ)
		} else {
			out = append(out, who+":"+nfs4Perms(e.mask)+":"+fl+":"+typ)
		}
	}
	return out
}

// posixBits: NTFS-Maske -> rwx (4/2/1); in Ordnern bedeutet Lesen auch Durchgang (x)
func posixBits(mask uint32, isDir bool) uint32 {
	var b uint32
	if mask&0x1 != 0 {
		b |= 4
	}
	if mask&(0x2|0x4) != 0 {
		b |= 2
	}
	if mask&0x20 != 0 {
		b |= 1
	}
	if isDir && b&4 != 0 {
		b |= 1
	}
	return b
}

func rwxText(b uint32) string {
	t := []byte("---")
	if b&4 != 0 {
		t[0] = 'r'
	}
	if b&2 != 0 {
		t[1] = 'w'
	}
	if b&1 != 0 {
		t[2] = 'x'
	}
	return string(t)
}

// posixSpec: Eintraege fuer setfacl. def=true: Standard-ACL (Vererbung, nur Ordner). POSIX kennt kein Deny:
// je Konto gilt erlaubt minus verboten. ok=false: nichts zu setzen.
func posixSpec(ents []mirrorEnt, isDir, def bool) (spec []string, ok bool) {
	type acc struct{ allow, deny uint32 }
	var order []string
	m := map[string]*acc{}
	for _, e := range ents {
		if def {
			if e.flags&(FlagObjectInherit|FlagContainerInherit) == 0 {
				continue
			}
		} else if e.flags&FlagInheritOnly != 0 {
			continue
		}
		var k string
		switch e.kind {
		case 'e':
			k = "o::"
		case 'u':
			k = "u:" + e.name + ":"
		default:
			k = "g:" + e.name + ":"
		}
		a := m[k]
		if a == nil {
			a = &acc{}
			m[k] = a
			order = append(order, k)
		}
		b := posixBits(e.mask, isDir || def)
		if e.deny {
			a.deny |= b
		} else {
			a.allow |= b
		}
	}
	if len(order) == 0 {
		return nil, false
	}
	var maxb uint32
	haveOther := false
	for _, k := range order {
		a := m[k]
		f := a.allow &^ a.deny
		if k == "o::" {
			haveOther = true
		} else {
			maxb |= f
		}
		spec = append(spec, k+rwxText(f))
	}
	if !haveOther {
		spec = append(spec, "o::---") // wer nicht genannt ist, bekommt nichts (wie in cs-team)
	}
	if !def {
		spec = append(spec, "m::"+rwxText(maxb|6)) // Maske: Hoechstwert der benannten Eintraege (mindestens rw wegen u::/g::)
	}
	return spec, true
}

var macBits = []struct {
	b             uint32
	file, dirName string
}{{0x1, "read", "list"}, {0x2, "write", "add_file"}, {0x4, "append", "add_subdirectory"}, {0x20, "execute", "search"},
	{0x40, "", "delete_child"}, {0x80, "readattr", "readattr"}, {0x100, "writeattr", "writeattr"},
	{0x8, "readextattr", "readextattr"}, {0x10, "writeextattr", "writeextattr"}, {0x10000, "delete", "delete"},
	{0x20000, "readsecurity", "readsecurity"}, {0x40000, "writesecurity", "writesecurity"}, {0x80000, "chown", "chown"}}

func macSpec(e mirrorEnt, isDir bool) string {
	var perms []string
	for _, x := range macBits {
		if e.mask&x.b == 0 {
			continue
		}
		n := x.file
		if isDir {
			n = x.dirName
		}
		if n != "" {
			perms = append(perms, n)
		}
	}
	if isDir {
		if e.flags&FlagObjectInherit != 0 {
			perms = append(perms, "file_inherit")
		}
		if e.flags&FlagContainerInherit != 0 {
			perms = append(perms, "directory_inherit")
		}
		if e.flags&FlagNoPropagate != 0 {
			perms = append(perms, "limit_inherit")
		}
		if e.flags&FlagInheritOnly != 0 {
			perms = append(perms, "only_inherit")
		}
	}
	if len(perms) == 0 {
		return ""
	}
	who := "everyone"
	switch e.kind {
	case 'u':
		who = "user:" + e.name
	case 'g':
		who = "group:" + e.name
	}
	typ := "allow"
	if e.deny {
		typ = "deny"
	}
	return who + " " + typ + " " + strings.Join(perms, ",")
}

var winBits = []struct {
	b uint32
	c string
}{{0x1, "RD"}, {0x2, "WD"}, {0x4, "AD"}, {0x8, "REA"}, {0x10, "WEA"}, {0x20, "X"}, {0x40, "DC"}, {0x80, "RA"},
	{0x100, "WA"}, {0x10000, "D"}, {0x20000, "RC"}, {0x40000, "WDAC"}, {0x80000, "WO"}, {0x100000, "S"}}

func winSpec(e mirrorEnt, isDir bool) string {
	var perms []string
	for _, x := range winBits {
		if e.mask&x.b != 0 {
			perms = append(perms, x.c)
		}
	}
	if len(perms) == 0 {
		return ""
	}
	who := "*S-1-1-0"
	if e.kind != 'e' {
		who = e.name
	}
	fl := ""
	if isDir {
		if e.flags&FlagObjectInherit != 0 {
			fl += "(OI)"
		}
		if e.flags&FlagContainerInherit != 0 {
			fl += "(CI)"
		}
		if e.flags&FlagInheritOnly != 0 {
			fl += "(IO)"
		}
		if e.flags&FlagNoPropagate != 0 {
			fl += "(NP)"
		}
	}
	return who + ":" + fl + "(" + strings.Join(perms, ",") + ")"
}

// buildMirror: Befehlsfolge (je Befehl argv) fuer ein Betriebssystem. nil = nichts zu tun oder nicht unterstuetzt.
func buildMirror(goos, path string, isDir, protected bool, ents []mirrorEnt) [][]string {
	if len(ents) == 0 {
		return nil
	}
	switch goos {
	case "illumos", "solaris":
		spec := nfs4Specs(ents, isDir, false)
		if len(spec) == 0 {
			return nil
		}
		// Der Besitzer (das Konto, unter dem cs-team laeuft) behaelt immer vollen Zugriff - sonst sperrt "chmod A=" ihn aus
		spec = append([]string{"owner@:" + nfs4Perms(mirrorMaskAll) + ":allow"}, spec...)
		return [][]string{{"/usr/bin/chmod", "A=" + strings.Join(spec, ","), path}}
	case "freebsd":
		spec := nfs4Specs(ents, isDir, true)
		if len(spec) == 0 {
			return nil
		}
		spec = append([]string{"owner@:" + nfs4Perms(mirrorMaskAll) + "::allow"}, spec...) // Besitzer behaelt vollen Zugriff
		return [][]string{{"setfacl", "-b", path}, {"setfacl", "-a", "0", strings.Join(spec, ","), path}}
	case "linux":
		spec, ok := posixSpec(ents, isDir, false)
		if !ok {
			return nil
		}
		cmds := [][]string{{"setfacl", "-b", "-m", strings.Join(spec, ","), path}}
		if isDir {
			cmds = append(cmds, []string{"setfacl", "-k", path})
			if d, ok := posixSpec(ents, true, true); ok {
				cmds = append(cmds, []string{"setfacl", "-d", "-m", strings.Join(d, ","), path})
			}
		}
		return cmds
	case "darwin":
		cmds := [][]string{{"/bin/chmod", "-N", path}}
		i := 0
		for _, e := range ents {
			if !isDir && e.flags&FlagInheritOnly != 0 {
				continue
			}
			if sp := macSpec(e, isDir); sp != "" {
				cmds = append(cmds, []string{"/bin/chmod", "+a#", strconv.Itoa(i), sp, path})
				i++
			}
		}
		if i == 0 {
			return nil
		}
		return cmds
	case "windows":
		args := []string{path}
		if protected {
			args = append(args, "/inheritance:r")
		}
		n := 0
		for _, e := range ents {
			if !isDir && e.flags&FlagInheritOnly != 0 {
				continue
			}
			sp := winSpec(e, isDir)
			if sp == "" {
				continue
			}
			if e.deny {
				args = append(args, "/deny", sp)
			} else {
				args = append(args, "/grant", sp)
			}
			n++
		}
		if n == 0 {
			return nil
		}
		return [][]string{{"icacls", path, "/reset"}, append([]string{"icacls"}, args...)}
	}
	return nil
}

// --- Warteschlange und Ausfuehrung ---------------------------------------------------------------------------------

type mirrorJob struct {
	path      string
	isDir     bool
	protected bool
	ents      []mirrorEnt
}

type mirrorQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	pend    map[string]mirrorJob
	order   []string
	started bool
	dropped int
	fails   int
	oks     int
	idle    chan struct{} // fuer Tests: wird bei leerer Warteschlange geschlossen/neu angelegt
	busy    bool
}

var aclMirrorQ = newMirrorQueue()

func newMirrorQueue() *mirrorQueue {
	q := &mirrorQueue{pend: map[string]mirrorJob{}}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *mirrorQueue) add(j mirrorJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.pend[j.path]; !ok {
		if len(q.pend) >= mirrorMaxQueue {
			q.dropped++
			if q.dropped == 1 || q.dropped%1000 == 0 {
				log.Printf("smb: ACL mirror queue full (%d paths), %d dropped - the ACL file stays correct", mirrorMaxQueue, q.dropped)
			}
			return
		}
		q.order = append(q.order, j.path)
	}
	q.pend[j.path] = j
	if !q.started {
		q.started = true
		go q.run()
	}
	q.cond.Signal()
}

func (q *mirrorQueue) run() {
	for {
		q.mu.Lock()
		for len(q.order) == 0 {
			q.busy = false
			if q.idle != nil {
				close(q.idle)
				q.idle = nil
			}
			q.cond.Wait()
		}
		q.busy = true
		p := q.order[0]
		q.order = q.order[1:]
		j := q.pend[p]
		delete(q.pend, p)
		q.mu.Unlock()
		err := runMirrorJob(j)
		q.mu.Lock()
		if err != nil {
			q.fails++
			if q.fails <= 10 || q.fails%100 == 0 {
				log.Printf("smb: ACL mirror %q: %v (%d failures so far; the ACL file stays correct)", j.path, err, q.fails)
			}
		} else {
			q.oks++
		}
		q.mu.Unlock()
	}
}

// waitIdle: wartet, bis die Warteschlange abgearbeitet ist (Tests)
func (q *mirrorQueue) waitIdle(d time.Duration) bool {
	q.mu.Lock()
	if len(q.order) == 0 && !q.busy {
		q.mu.Unlock()
		return true
	}
	if q.idle == nil {
		q.idle = make(chan struct{})
	}
	ch := q.idle
	q.mu.Unlock()
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// mirrorExec fuehrt einen Befehl aus (in Tests ersetzbar)
var mirrorExec = func(argv []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), mirrorCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

var mirrorGoos = runtime.GOOS

func runMirrorJob(j mirrorJob) error {
	if _, err := os.Lstat(j.path); err != nil {
		return nil // inzwischen geloescht oder verschoben: nichts zu tun
	}
	try := func(ents []mirrorEnt) error {
		for _, argv := range buildMirror(mirrorGoos, j.path, j.isDir, j.protected, ents) {
			if out, err := mirrorExec(argv); err != nil {
				return fmt.Errorf("%s: %v %s", argv[0], err, out)
			}
		}
		return nil
	}
	err := try(j.ents)
	if err == nil || mirrorGoos == "windows" {
		return err
	}
	// Ein unbekanntes Konto laesst den ganzen Befehl scheitern: noch einmal nur mit Konten, die das System kennt.
	var known []mirrorEnt
	for _, e := range j.ents {
		switch e.kind {
		case 'e':
			known = append(known, e)
		case 'u':
			if _, uerr := user.Lookup(e.name); uerr == nil {
				known = append(known, e)
			}
		default:
			if _, gerr := user.LookupGroup(e.name); gerr == nil {
				known = append(known, e)
			}
		}
	}
	if len(known) == len(j.ents) || len(known) == 0 {
		return err
	}
	if err2 := try(known); err2 != nil {
		return err2
	}
	return nil
}

// mirrorACL: wirksame ACL eines Pfads zur Nachfuehrung vormerken (kehrt sofort zurueck)
func (s *Server) mirrorACL(path string, isDir bool, eff Acl) bool {
	if !aclMirrorOn || path == "" || strings.Contains(filepathToSlash(path), "/.zfs/") {
		return false
	}
	ents := s.mirrorEnts(context.Background(), eff)
	if len(ents) == 0 {
		return false
	}
	aclMirrorQ.add(mirrorJob{path: path, isDir: isDir, protected: eff.Protected, ents: ents})
	return true
}

// ErrMirrorOff: die Nachfuehrung ist abgeschaltet (CS_ACL_MIRROR=0)
var ErrMirrorOff = errors.New("ACL mirroring is switched off (CS_ACL_MIRROR=0)")

// storedKeys: alle Pfade mit gespeicherter ACL, Eltern vor Kindern
func (s *jsonAclStore) storedKeys() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLoaded(); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(s.m))
	for k := range s.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, nil
}

// MirrorAll: alle gespeicherten ACLs der ACL-Datei path (Freigabewurzel root) zur Nachfuehrung vormerken
// (Aktion "In Betriebssystem uebertragen", etwa nach einem Wechsel oder nach Fehlern). Es sind die Objekte mit eigener
// ACL; Unterobjekte ohne eigene ACL folgen ihrer Vererbung nicht nachtraeglich. Liefert die Zahl der vorgemerkten Pfade.
func (s *Server) MirrorAll(path, root string) (int, error) {
	if !aclMirrorOn {
		return 0, ErrMirrorOff
	}
	aclRegMu.Lock()
	st := aclReg[path]
	aclRegMu.Unlock()
	if st == nil {
		return 0, fmt.Errorf("unknown ACL file %q", path)
	}
	keys, err := st.storedKeys()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range keys {
		p := filepath.Join(root, filepath.FromSlash(k))
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		eff, err := resolveACL(st, root, k, "", "")
		if err != nil {
			continue
		}
		if s.mirrorACL(p, fi.IsDir(), eff) {
			n++
		}
	}
	return n, nil
}

func filepathToSlash(p string) string { return strings.ReplaceAll(p, `\`, "/") }
