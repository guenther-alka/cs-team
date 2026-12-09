package smb

import (
	"strings"
	"testing"
	"time"
)

// Regressionstests zur Pruefung AUDIT-SMB-0.84.md: DOS-01, DOS-02, DOS-03, SEC-01.

func TestWildMatchCases(t *testing.T) {
	for _, c := range []struct {
		pat, name string
		want      bool
	}{
		{"", "x", true}, {"*", "x", true}, {"*.*", "abc", true},
		{"*.txt", "a.TXT", true}, {"*.txt", "a.txt.bak", false},
		{"a?c", "abc", true}, {"a?c", "ac", false}, {"a?c", "abcd", false},
		{"*a*b*", "xxaxxbxx", true}, {"*a*b*", "xxbxxaxx", false},
		{"a*", "a", true}, {"*a", "ba", true}, {"*a", "ab", false},
		{"**a**", "bab", true}, {"?*", "", false}, {"*?", "x", true},
		{"a<", "abc", true}, {"a>c", "abc", true}, {"a\"b", "a.b", true},
		{"abc", "abc", true}, {"abc", "abd", false}, {"abc", "ab", false},
	} {
		if got := wildMatch(c.pat, c.name); got != c.want {
			t.Errorf("wildMatch(%q,%q) = %v, want %v", c.pat, c.name, got, c.want)
		}
	}
}

// DOS-01: vorher > 90 s bei ("*a"x12)+"b" gegen 40 x "a".
func TestWildMatchNoBlowup(t *testing.T) {
	name := strings.Repeat("a", 255)
	start := time.Now()
	for _, n := range []int{12, 40, 200} {
		pat := strings.Repeat("*a", n) + "b"
		if wildMatch(pat, name) {
			t.Errorf("pattern with %d stars must not match", n)
		}
	}
	if wildMatch(strings.Repeat("*", 2000), name) { // laenger als das Limit: abgelehnt
		t.Error("overlong pattern must be refused")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("adversarial patterns took %v", d)
	}
}

// DOS-02: zu kurze BIND-PDUs duerfen nicht panikken (ohne und mit Object-UUID-Flag).
func TestDCERPCShortBind(t *testing.T) {
	for _, flags := range []byte{0x03, 0x83} {
		for n := 16; n < 48; n++ {
			pdu := make([]byte, n)
			copy(pdu, rpcCommonHdr(rpcPTypeBind, 1, n))
			pdu[3] = flags
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("flags 0x%02x len %d: panic %v", flags, n, r)
					}
				}()
				handleDCERPC(nil, nil, &pipeState{}, pdu)
			}()
		}
	}
}

// DOS-03: tief verschachtelte Spotlight-Anfragen werden abgelehnt, normale Tiefe bleibt erlaubt.
func TestMdsQueryDepthLimit(t *testing.T) {
	leaf := `kMDItemFSName == "a"`
	if _, err := parseMdsQuery(strings.Repeat("(", 10) + leaf + strings.Repeat(")", 10)); err != nil {
		t.Fatalf("depth 10: %v", err)
	}
	if _, err := parseMdsQuery(strings.Repeat("(", 5000) + leaf + strings.Repeat(")", 5000)); err == nil {
		t.Error("depth 5000 must be refused")
	}
	if _, err := parseMdsQuery(strings.Repeat("!", 5000) + leaf); err == nil {
		t.Error("5000 negations must be refused")
	}
}

// SEC-01: ein Handle ist nur fuer die Sitzung (den Benutzer) zugaenglich, die es geoeffnet hat.
func TestHandleBoundToSession(t *testing.T) {
	c := newConn(NewServer())
	alice := &session{authenticated: true, user: "alice"}
	bob := &session{authenticated: true, user: "bob"}
	c.sessions[1], c.sessions[2] = alice, bob
	var id, pipeID [16]byte
	id[0], pipeID[0] = 1, 2
	c.files[id] = &openFile{sess: alice}
	c.files[pipeID] = &openFile{isPipe: true} // ohne Sitzung: frei
	if _, ok := c.openOfS(id, 1); !ok {
		t.Error("owner session must reach its handle")
	}
	if _, ok := c.openOfS(id, 2); ok {
		t.Error("other user's session must not reach the handle")
	}
	if _, ok := c.openOfS(pipeID, 2); !ok {
		t.Error("pipe handle without session stays reachable")
	}
	c.sessions[3] = &session{authenticated: true, user: "ALICE"} // erneute Anmeldung desselben Benutzers
	if _, ok := c.openOfS(id, 3); !ok {
		t.Error("same user (other case) keeps access")
	}
	if _, ok := c.openOf(id); !ok {
		t.Error("openOf (intern) unchanged")
	}
}
