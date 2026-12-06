package main

import "testing"

// TestParseSambaShares (0.82.8): Freigaben des Host-SMB aus testparm/net usershare
func TestParseSambaShares(t *testing.T) {
	out := "[global]\n\tworkgroup = WORKGROUP\n\n[printers]\n\tpath = /var/tmp\n\n[data]\n\tpath = /rpool/data\n\tread only = No\n\n[smb]\n\tpath = /nvme480/smb\n\tguest ok = Yes\n\tread only = No\n\n[ro]\n\tpath = /x\n"
	l := parseSambaShares(out)
	if len(l) != 3 || l[0].Name != "data" || l[0].ReadOnly || l[0].Guest || !l[1].Guest || !l[2].ReadOnly || l[1].Path != "/nvme480/smb" {
		t.Fatalf("testparm: %+v", l)
	}
	u := parseUsershares("[tank_mus]\npath=/tank/mus\ncomment=\nusershare_acl=Everyone:F,\nguest_ok=n\n\n[tank_ro]\npath=/tank/ro\nusershare_acl=Everyone:R,\nguest_ok=y\n")
	if len(u) != 2 || u[0].ReadOnly || u[0].Guest || !u[1].ReadOnly || !u[1].Guest {
		t.Fatalf("usershare: %+v", u)
	}
}
