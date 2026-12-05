package smb

import (
	"encoding/hex"
	"strings"
	"testing"
)

// TestGroupRIDRange: Gid 10000 und Uid 10000 ergeben verschiedene SIDs, ridToID trennt sie wieder.
func TestGroupRIDRange(t *testing.T) {
	const dom = "S-1-5-21-1-2-3"
	if UserSID(dom, 10000) == GroupSID(dom, 10000) {
		t.Fatal("Uid/Gid 10000 kollidieren")
	}
	if GroupSID(dom, 10000) != dom+"-1000010000" {
		t.Fatalf("GroupSID = %s", GroupSID(dom, 10000))
	}
	for _, c := range []struct {
		sid   string
		id    int
		group bool
	}{{UserSID(dom, 10004), 10004, false}, {GroupSID(dom, 10000), 10000, true}} {
		rid, ok := domainRelativeID(c.sid, dom)
		id, group := ridToID(rid)
		if !ok || id != c.id || group != c.group {
			t.Fatalf("%s -> %d %v %v", c.sid, id, group, ok)
		}
	}
}

// TestOpenPolicy2WindowsStub: echter LsarOpenPolicy2-Stub von Windows 11 26H2 (LookupAccountSid
// gegen \\omnios.fritz.box, Trace .203 05.12.) - mit SQOS-Zeiger, dessen Ziel auf dem Draht 8 Byte
// lang ist (ImpersonationLevel als enum16), nicht 12.
func TestOpenPolicy2WindowsStub(t *testing.T) {
	s := "00 00 02 00 11 00 00 00 00 00 00 00 11 00 00 00 6f 00 6d 00 6e 00 69 00 6f 00 73 00 2e 00 66 00 72 00 69 00 74 00 7a 00 2e 00 62 00 6f 00 78 00 00 00 00 00 30 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 04 00 02 00 0c 00 00 00 02 00 01 00 00 08 00 00"
	stub, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil || len(stub) != 88 {
		t.Fatalf("stub %d %v", len(stub), err)
	}
	p := &pipeState{}
	out, ok := lsarOpenPolicy2(p, stub)
	if !ok || len(out) != 24 || !p.handleOpen {
		t.Fatalf("OpenPolicy2 ok=%v len=%d open=%v", ok, len(out), p.handleOpen)
	}
}
