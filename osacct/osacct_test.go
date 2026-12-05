package osacct

import (
	"context"
	"strings"
	"sync"
	"testing"

	"cs-team/store"
)

func TestNTHash(t *testing.T) {
	if h := NTHash("password"); h != "8846F7EAEE8FB117AD06BDD830B7586C" {
		t.Fatalf("NTHash(password) = %s", h)
	}
	if h := NTHash(""); h != "31D6CFE0D16AE931B73C59D7E0C089C0" {
		t.Fatalf("NTHash('') = %s", h)
	}
	// echter Eintrag aus /var/smb/smbpasswd (OmniOS r151058, gesetzt mit passwd/pam_smb_passwd)
	if h := SMBHash("1234567."); h != "407413138FE9E8603A4FE72F58163AB4" {
		t.Fatalf("SMBHash = %s", h)
	}
}

func TestSMBFile(t *testing.T) {
	cur := "root:0::5E88472DB266620524F74DF43A41994B\nanna:10002::AAAA:x:y\n"
	got := SMBSet(cur, "anna", 10002, "BBBB")
	if !strings.Contains(got, "anna:10002::BBBB:x:y\n") || !strings.HasPrefix(got, "root:0::5E88") {
		t.Fatalf("SMBSet replace: %q", got)
	}
	got = SMBSet(got, "ben", 10003, "CCCC")
	if !strings.HasSuffix(got, "ben:10003::CCCC\n") {
		t.Fatalf("SMBSet append: %q", got)
	}
	m := SMBGet(got, []string{"anna", "ben", "nobody"})
	if len(m) != 2 || m["ben"] != "ben:10003::CCCC" {
		t.Fatalf("SMBGet: %v", m)
	}
	// Merge: ben mit falscher uid wird nicht uebernommen, anna ersetzt, carl angehaengt
	nc, done := SMBMerge("root:0::R\nanna:10002::OLD\n", map[string]string{
		"anna": "anna:10002::NEW", "ben": "ben:99::X", "carl": "carl:10004::C"},
		map[string]int{"anna": 10002, "ben": 10003, "carl": 10004})
	if !strings.Contains(nc, "anna:10002::NEW\n") || strings.Contains(nc, "ben:") || !strings.Contains(nc, "carl:10004::C\n") || len(done) != 2 {
		t.Fatalf("SMBMerge: %q %v", nc, done)
	}
}

// fake: Test-Backend im Speicher
type fake struct {
	mu     sync.Mutex
	os     string
	users  map[string]User
	groups map[string]int
	pw     map[string]string
	locked map[string]bool
}

func newFake() *fake {
	return &fake{os: "test", users: map[string]User{}, groups: map[string]int{}, pw: map[string]string{}, locked: map[string]bool{}}
}

func (f *fake) OS() string              { return f.os }
func (f *fake) ValidName(n string) bool { return n != "" && !strings.Contains(n, "@") }
func (f *fake) EnsureGroup(g Group) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.groups[g.Name] = g.Gid
	return nil
}
func (f *fake) EnsureUser(u User, prim string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[u.Name] = u
	return nil
}
func (f *fake) SetPassword(n, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pw[n] = p
	return nil
}
func (f *fake) Lock(n string) error   { f.mu.Lock(); f.locked[n] = true; f.mu.Unlock(); return nil }
func (f *fake) Unlock(n string) error { f.mu.Lock(); delete(f.locked, n); f.mu.Unlock(); return nil }

func TestReconcile(t *testing.T) {
	ctx := context.Background()
	st := store.NewMem()
	users := []User{{Name: "anna", Uid: 10002, Gid: 10000, Groups: []string{"klasse5a"}}, {Name: "ben", Uid: 10003, Gid: 10000, Groups: []string{"lehrer"}}}
	src := func(context.Context) ([]User, []Group, Group) {
		return users, []Group{{"klasse5a", 10004}, {"lehrer", 10003}}, Group{"alluser", 10000}
	}
	a := newFake()
	ma := &Mgr{St: st, B: a, Host: "hostA", Src: src}
	if err := ma.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if len(a.users) != 2 || a.groups["alluser"] != 10000 || a.groups["lehrer"] != 10003 {
		t.Fatalf("accounts: %v %v", a.users, a.groups)
	}
	ma.Plain("anna", "altes-pw-1") // Wechsel: erst altes (Pruefung), dann neues Passwort - das neue muss gelten
	ma.Plain("anna", "geheim123")
	ma.Plain("nobody", "x") // nicht im Export: nichts
	ma.Flush()
	if a.pw["anna"] != "geheim123" || a.pw["nobody"] != "" {
		t.Fatalf("passwords: %v", a.pw)
	}
	// neu angelegtes Konto: sofortiger Abgleich je Name (nicht durch einen anderen unbekannten Namen kurz davor blockiert)
	users = append(users, User{Name: "carl", Uid: 10005, Gid: 10000, Groups: []string{"lehrer"}})
	ma.Plain("other", "x")
	ma.Plain("carl", "carl-pw-12")
	ma.Flush()
	if a.pw["carl"] != "carl-pw-12" {
		t.Fatalf("new account: %v", a.pw)
	}
	users = users[:2]
	s, _ := ma.LoadState(ctx)
	if s.Users["ben"] != 10003 {
		t.Fatalf("state: %+v", s)
	}
	// ben faellt aus dem Export -> gesperrt, nicht geloescht
	users = users[:1]
	if err := ma.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.locked["ben"] {
		t.Fatal("ben not locked")
	}
	s, _ = ma.LoadState(ctx)
	if !s.Locked["ben"] || s.Users["ben"] != 10003 {
		t.Fatalf("locked state: %+v", s)
	}
}
