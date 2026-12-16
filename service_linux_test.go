//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestUnitText(t *testing.T) {
	u := unitText("/opt/cs-team/cs-team", true)
	for _, w := range []string{"ExecStart=/opt/cs-team/cs-team simple\n", "WorkingDirectory=/opt/cs-team\n", "WantedBy=multi-user.target", "LimitMEMLOCK=infinity"} {
		if !strings.Contains(u, w) {
			t.Fatalf("missing %q in\n%s", w, u)
		}
	}
	if u := unitText("/opt/cs-team/cs-team", false); !strings.Contains(u, "ExecStart=/opt/cs-team/cs-team\n") {
		t.Fatalf("standalone: %s", u)
	}
}

func TestSingleInstanceLock(t *testing.T) {
	// the lock is per program folder; in the test the folder is the test binary's folder
	if _, running := lockHolder(); running {
		t.Skip("a cs-team lock exists in the test folder")
	}
}
