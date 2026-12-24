package smb

import "testing"

func TestSystemHolds445(t *testing.T) {
	head := "\r\nAktive Verbindungen\r\n\r\n  Proto  Lokale Adresse         Remoteadresse          Status           PID\r\n"
	for _, x := range []struct {
		line string
		want bool
	}{
		{"  TCP    0.0.0.0:445            0.0.0.0:0              ABH\x94REN         4\r\n", true},
		{"  TCP    10.0.0.1:445           0.0.0.0:0              LISTENING       4\r\n", true},
		{"  TCP    0.0.0.0:445            0.0.0.0:0              LISTENING       4820\r\n", false}, // cs-team itself
		{"  TCP    10.0.0.1:50000         10.0.0.2:445           ESTABLISHED     4\r\n", false},    // SMB client
		{"  TCP    0.0.0.0:5445           0.0.0.0:0              LISTENING       4\r\n", false},
	} {
		if got := systemHolds445(head + x.line); got != x.want {
			t.Errorf("%q: %v", x.line, got)
		}
	}
}
