package smb

import "testing"

// Samba clients (smbcacls) open the policy with LsarOpenPolicy (opnum 6), Windows with opnum 44.
func TestOpenPolicySamba(t *testing.T) {
	p := &pipeState{}
	out, ok := lsarpcCall(nil, nil, p, lsaOpOpenPolicy, nil)
	if !ok || len(out) != 24 || !p.handleOpen {
		t.Fatalf("ok=%v len=%d open=%v", ok, len(out), p.handleOpen)
	}
	if !checkPolicyHandle(p, &ndrDec{b: out[:20]}) {
		t.Fatal("handle not accepted")
	}
}