package smb

import "testing"

func TestHiddenRoots(t *testing.T) {
	for _, n := range []string{"$EXTEND", ".csteam", ".Spotlight-V100", ".SPOTLIGHT-V100", ".fseventsd", ".VolumeIcon.icns", ".Trashes", ".DocumentRevisions-V100", ".csteam\\sub"} {
		if !isHiddenRoot(n) {
			t.Errorf("%q should be hidden", n)
		}
	}
	for _, n := range []string{"", "docs", ".git", "Spotlight", ".fseventsd2"} {
		if isHiddenRoot(n) {
			t.Errorf("%q should be visible", n)
		}
	}
}
