package smb

import "testing"

func TestStripAccountDomain(t *testing.T) {
	for in, want := range map[string]string{"gea": "gea", ".\\gea": "gea", computerName() + "\\gea": "gea", workgroup() + "\\gea": "gea", "FREMD\\gea": "FREMD\\gea"} {
		if got := stripAccountDomain(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
