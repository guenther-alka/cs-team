package smb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"cs-team/store"
)

// Tests laufen ohne echte Nachfuehrung (sonst wuerden ACLs von Testordnern veraendert); der Live-Test schaltet sie ein.
func init() { aclMirrorOn = false }

func joinCmds(argvs [][]string) string {
	var p []string
	for _, a := range argvs {
		p = append(p, strings.Join(a, " "))
	}
	return strings.Join(p, " | ")
}

func TestNfs4Perms(t *testing.T) {
	if g := nfs4Perms(0x1F01FF); g != "rwxpdDaARWcCos" {
		t.Fatalf("voll: %q", g)
	}
	if g := nfs4Perms(0x120089); g != "r-----a-R-c--s" {
		t.Fatalf("lesen: %q", g)
	}
	if g := nfs4Perms(0x2); g != "-w------------" {
		t.Fatalf("schreiben: %q", g)
	}
}

func TestBuildMirrorNFS4(t *testing.T) {
	ents := []mirrorEnt{
		{kind: 'u', name: "alice", mask: 0x1F01FF, flags: FlagObjectInherit | FlagContainerInherit},
		{kind: 'g', name: "staff", deny: true, mask: 0x2},
		{kind: 'e', mask: 0x120089},
	}
	got := joinCmds(buildMirror("illumos", "/d/x", true, false, ents))
	want := "/usr/bin/chmod A=owner@:rwxpdDaARWcCos:allow,user:alice:rwxpdDaARWcCos:fd:allow,group:staff:-w------------:deny,everyone@:r-----a-R-c--s:allow /d/x"
	if got != want {
		t.Fatalf("illumos Ordner:\n%s\n%s", got, want)
	}
	got = joinCmds(buildMirror("illumos", "/d/f", false, false, ents))
	want = "/usr/bin/chmod A=owner@:rwxpdDaARWcCos:allow,user:alice:rwxpdDaARWcCos:allow,group:staff:-w------------:deny,everyone@:r-----a-R-c--s:allow /d/f"
	if got != want {
		t.Fatalf("illumos Datei:\n%s\n%s", got, want)
	}
	got = joinCmds(buildMirror("freebsd", "/d/f", false, false, ents[:1]))
	want = "setfacl -b /d/f | setfacl -a 0 owner@:rwxpdDaARWcCos::allow,user:alice:rwxpdDaARWcCos::allow /d/f"
	if got != want {
		t.Fatalf("freebsd:\n%s\n%s", got, want)
	}
	if buildMirror("illumos", "/x", false, false, nil) != nil {
		t.Fatal("ohne Eintraege darf nichts gesetzt werden")
	}
	if buildMirror("plan9", "/x", false, false, ents) != nil {
		t.Fatal("unbekanntes System: nichts")
	}
}

func TestBuildMirrorPosix(t *testing.T) {
	ents := []mirrorEnt{
		{kind: 'u', name: "alice", mask: 0x1, flags: FlagObjectInherit | FlagContainerInherit},
		{kind: 'g', name: "staff", mask: 0x3},
		{kind: 'u', name: "alice", deny: true, mask: 0x2},
		{kind: 'e', mask: 0x1},
	}
	got := joinCmds(buildMirror("linux", "/d/f", false, false, ents))
	want := "setfacl -b -m u:alice:r--,g:staff:rw-,o::r--,m::rw- /d/f"
	if got != want {
		t.Fatalf("Datei:\n%s\n%s", got, want)
	}
	got = joinCmds(buildMirror("linux", "/d", true, false, ents))
	want = "setfacl -b -m u:alice:r-x,g:staff:rwx,o::r-x,m::rwx /d | setfacl -k /d | setfacl -d -m u:alice:r-x,o::--- /d"
	if got != want {
		t.Fatalf("Ordner:\n%s\n%s", got, want)
	}
}

func TestBuildMirrorWindowsMac(t *testing.T) {
	ents := []mirrorEnt{
		{kind: 'u', name: "alice", mask: 0x1F01FF, flags: FlagObjectInherit | FlagContainerInherit},
		{kind: 'e', deny: true, mask: 0x2},
	}
	got := joinCmds(buildMirror("windows", `C:\d`, true, true, ents))
	want := `icacls C:\d /reset | icacls C:\d /inheritance:r /grant alice:(OI)(CI)(RD,WD,AD,REA,WEA,X,DC,RA,WA,D,RC,WDAC,WO,S) /deny *S-1-1-0:(WD)`
	if got != want {
		t.Fatalf("windows:\n%s\n%s", got, want)
	}
	mac := []mirrorEnt{{kind: 'u', name: "alice", mask: 0x3, flags: FlagObjectInherit | FlagContainerInherit}, {kind: 'e', mask: 0x1}}
	got = joinCmds(buildMirror("darwin", "/d", true, false, mac))
	want = "/bin/chmod -N /d | /bin/chmod +a# 0 user:alice allow list,add_file,file_inherit,directory_inherit /d | /bin/chmod +a# 1 everyone allow list /d"
	if got != want {
		t.Fatalf("macos:\n%s\n%s", got, want)
	}
}

func TestMirrorEnts(t *testing.T) {
	st := store.NewMem()
	dom, err := DomainSID(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, LookupID: func(_ context.Context, id int, group bool) (string, bool) {
		switch {
		case id == 10005 && !group:
			return "alice", true
		case id == 10000 && group:
			return "staff", true
		case id == 10007:
			return "bad name", true // Leerzeichen: wird ausgelassen
		}
		return "", false
	}}
	acl := Acl{Aces: []Ace{
		{Type: Allow, Subject: UserSID(dom, 10005), Rights: RightRead | RightWrite},
		{Type: Deny, Subject: GroupSID(dom, 10000), Rights: RightWrite},
		{Type: Allow, Subject: everyoneSID, Rights: RightRead},
		{Type: Allow, Subject: "S-1-5-32-544", Rights: RightRead},
		{Type: Allow, Subject: UserSID(dom, 10007), Rights: RightRead},
		{Type: Allow, Subject: UserSID(dom, 10009), Rights: RightRead},
	}}
	got := s.mirrorEnts(context.Background(), acl)
	if len(got) != 3 || got[0].kind != 'u' || got[0].name != "alice" || got[1].kind != 'g' || !got[1].deny || got[2].kind != 'e' {
		t.Fatalf("Eintraege: %+v", got)
	}
	if got[1].mask&maskReadControl != 0 {
		t.Fatalf("Deny darf READ_CONTROL nicht erben: %#x", got[1].mask)
	}
}

func TestSafeMirrorName(t *testing.T) {
	for _, n := range []string{"alice", "a.b-c_d", "user@dom", "Müller"} {
		if !safeMirrorName(n) {
			t.Errorf("%q sollte erlaubt sein", n)
		}
	}
	for _, n := range []string{"", "-rf", "+a", "a b", "a,b", "a:b", "a/b", `a\b`, "a;b", "a\nb", "$(x)"} {
		if safeMirrorName(n) {
			t.Errorf("%q sollte abgelehnt werden", n)
		}
	}
}

// Warteschlange: Befehle werden ausgefuehrt; ein unbekanntes Konto fuehrt zum zweiten Versuch ohne dieses Konto.
func TestMirrorQueueRetry(t *testing.T) {
	oldOn, oldExec, oldOS := aclMirrorOn, mirrorExec, mirrorGoos
	defer func() { aclMirrorOn, mirrorExec, mirrorGoos = oldOn, oldExec, oldOS }()
	aclMirrorOn, mirrorGoos = true, "illumos"
	var mu sync.Mutex
	var calls []string
	mirrorExec = func(argv []string) (string, error) {
		mu.Lock()
		calls = append(calls, strings.Join(argv, " "))
		mu.Unlock()
		if strings.Contains(strings.Join(argv, " "), "zz-no-such-user-xyz") {
			return "unknown user", os.ErrInvalid
		}
		return "", nil
	}
	st := store.NewMem()
	dom, _ := DomainSID(context.Background(), st)
	s := &Server{Store: st, LookupID: func(_ context.Context, id int, group bool) (string, bool) { return "zz-no-such-user-xyz", true }}
	p := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.mirrorACL(p, false, Acl{Aces: []Ace{
		{Type: Allow, Subject: UserSID(dom, 10005), Rights: RightRead},
		{Type: Allow, Subject: everyoneSID, Rights: RightRead},
	}})
	if !aclMirrorQ.waitIdle(5 * time.Second) {
		t.Fatal("Warteschlange wurde nicht leer")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 || !strings.Contains(calls[0], "user:zz-no-such-user-xyz") || strings.Contains(calls[1], "zz-no-such-user-xyz") || !strings.Contains(calls[1], "everyone@") {
		t.Fatalf("Aufrufe: %q", calls)
	}
}

// Live-Test auf dem echten Dateisystem (nur mit CS_TEST_MIRROR_DIR; Konten CS_TEST_MIRROR_USER/_GROUP):
// setzt eine ACL auf Ordner und Datei und liest sie zurueck.
func TestMirrorLive(t *testing.T) {
	dir := os.Getenv("CS_TEST_MIRROR_DIR")
	if dir == "" {
		t.Skip("CS_TEST_MIRROR_DIR nicht gesetzt")
	}
	usr, grp := os.Getenv("CS_TEST_MIRROR_USER"), os.Getenv("CS_TEST_MIRROR_GROUP")
	if usr == "" {
		usr = "nobody"
	}
	if grp == "" {
		grp = "nobody"
	}
	root := filepath.Join(dir, "mirror_live_test")
	_ = os.RemoveAll(root)
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	f := filepath.Join(root, "sub", "f.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ents := []mirrorEnt{
		{kind: 'u', name: usr, mask: 0x1F01FF, flags: FlagObjectInherit | FlagContainerInherit},
		{kind: 'g', name: grp, mask: 0x120089, flags: FlagObjectInherit | FlagContainerInherit},
		{kind: 'g', name: grp, deny: true, mask: 0x2},
		{kind: 'e', mask: 0x120089, flags: FlagObjectInherit | FlagContainerInherit},
	}
	read := func(p string) string {
		var c *exec.Cmd
		switch runtime.GOOS {
		case "illumos", "solaris":
			c = exec.Command("/usr/bin/ls", "-dV", p)
		case "linux":
			c = exec.Command("getfacl", "-p", p)
		case "freebsd":
			c = exec.Command("getfacl", p)
		case "darwin":
			c = exec.Command("ls", "-lde", p)
		default:
			c = exec.Command("icacls", p)
		}
		out, _ := c.CombinedOutput()
		return string(out)
	}
	for _, c := range []struct {
		p   string
		dir bool
	}{{filepath.Join(root, "sub"), true}, {f, false}} {
		if err := runMirrorJob(mirrorJob{path: c.p, isDir: c.dir, ents: ents}); err != nil {
			t.Fatalf("%s: %v", c.p, err)
		}
		out := read(c.p)
		t.Logf("%s:\n%s", c.p, out)
		if !strings.Contains(out, usr) {
			t.Fatalf("%s: Konto %s fehlt in der ACL", c.p, usr)
		}
	}
	// Datei bleibt fuer cs-team lesbar (der Test laeuft als der Benutzer, der die ACL gesetzt hat)
	if _, err := os.ReadFile(f); err != nil {
		t.Fatalf("Datei nicht mehr lesbar: %v", err)
	}
}

// MirrorAll: alle gespeicherten ACLs einer ACL-Datei werden vorgemerkt und ausgefuehrt
func TestMirrorAll(t *testing.T) {
	oldOn, oldExec, oldOS := aclMirrorOn, mirrorExec, mirrorGoos
	defer func() { aclMirrorOn, mirrorExec, mirrorGoos = oldOn, oldExec, oldOS }()
	aclMirrorOn, mirrorGoos = true, "linux"
	var mu sync.Mutex
	var calls []string
	mirrorExec = func(argv []string) (string, error) {
		mu.Lock()
		calls = append(calls, strings.Join(argv, " "))
		mu.Unlock()
		return "", nil
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ordner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ordner", "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	aclFile := filepath.Join(t.TempDir(), ".smb-acl-mirrorall.json")
	st := newJSONAclStore(aclFile)
	stm := store.NewMem()
	dom, _ := DomainSID(context.Background(), stm)
	acl := Acl{Aces: []Ace{{Type: Allow, Subject: UserSID(dom, 10005), Rights: RightRead}, {Type: Allow, Subject: everyoneSID, Rights: RightRead}}}
	if err := st.Set("ordner", acl); err != nil {
		t.Fatal(err)
	}
	if err := st.Set(`ordner\a.txt`, acl); err != nil {
		t.Fatal(err)
	}
	if err := st.Set("weg.txt", acl); err != nil { // gibt es nicht auf der Platte: wird uebersprungen
		t.Fatal(err)
	}
	s := &Server{Store: stm, LookupID: func(_ context.Context, id int, group bool) (string, bool) { return "alice", true }}
	n, err := s.MirrorAll(aclFile, root)
	if err != nil || n != 2 {
		t.Fatalf("vorgemerkt %d, Fehler %v (erwartet 2)", n, err)
	}
	if !aclMirrorQ.waitIdle(5 * time.Second) {
		t.Fatal("Warteschlange wurde nicht leer")
	}
	mu.Lock()
	// Ordner: setfacl -b -m, -k, -d -m (3 Befehle) + Datei: -b -m (1 Befehl)
	if len(calls) != 4 {
		t.Fatalf("Befehle: %q", calls)
	}
	mu.Unlock()
	if _, err := s.MirrorAll(filepath.Join(t.TempDir(), "unbekannt.json"), root); err == nil {
		t.Fatal("unbekannte ACL-Datei muss einen Fehler liefern")
	}
	aclMirrorOn = false
	if _, err := s.MirrorAll(aclFile, root); err != ErrMirrorOff {
		t.Fatalf("abgeschaltet: %v", err)
	}
}
