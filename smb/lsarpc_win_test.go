package smb

import (
	"encoding/hex"
	"strings"
	"testing"
)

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
