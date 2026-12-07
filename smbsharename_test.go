package main

import (
	"errors"
	"testing"
)

// 0.83.3: der Kernel-SMB nimmt Namen mit fuehrendem Unterstrich (ZFS sharesmb=name=_Pool_Benchmark); cs-team auch
func TestShareNameLeadingUnderscore(t *testing.T) {
	for n, want := range map[string]bool{"_Pool_Benchmark": true, "a.b-c_d": true, "9x": true, ".x": false, "-x": false, "": false, "a b": false} {
		if got := shareNameRE.MatchString(n); got != want {
			t.Errorf("%q: got %v want %v", n, got, want)
		}
	}
}

func TestZFSSkipCode(t *testing.T) {
	for m, want := range map[string]string{
		"invalid or used share name (1-32 characters)": "zfsname",
		"share name already used":                      "zfsused",
		"path is not an existing folder":               "missing",
		"file-based (ACL) shares must not overlap: /x": "zfsoverlap",
		"something else":                               "zfsskip",
	} {
		if got := zfsSkipCode(errors.New(m)); got != want {
			t.Errorf("%q: got %q want %q", m, got, want)
		}
	}
}
