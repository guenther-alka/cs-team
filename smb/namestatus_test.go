package smb

import (
	"strings"
	"testing"
)

func TestNameFailStatus(t *testing.T) {
	cases := []struct {
		p    string
		want uint32
	}{
		{`dir\CON`, statusObjectNameInvalid},
		{`con.txt`, statusObjectNameInvalid},
		{`a\b.txt.`, statusObjectNameInvalid},
		{`a\b `, statusObjectNameInvalid},
		{"a\\b\x01c", statusObjectNameInvalid},
		{strings.Repeat("a", 300), statusNameTooLong},
		{`ok\` + strings.Repeat("b", 256), statusNameTooLong},
		{`..\..\etc`, statusAccessDenied},
		{`a\..\b`, statusAccessDenied},
		{`fine\name.txt`, statusAccessDenied}, // von resolvePath nicht abgelehnt: neutraler Standardwert
	}
	for _, c := range cases {
		if got := nameFailStatus(c.p); got != c.want {
			t.Errorf("%q: %#x, erwartet %#x", c.p, got, c.want)
		}
	}
	root := t.TempDir()
	if _, ok := resolvePath(root, `..\x`); ok {
		t.Fatal("Traversal darf nie durchgehen")
	}
	if _, ok := resolvePath(root, `CON`); ok {
		t.Fatal("reservierter Name")
	}
}
