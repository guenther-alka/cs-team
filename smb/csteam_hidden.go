package smb

import (
	"path/filepath"
	"strings"
)

// hasCsteam: enthaelt der Pfad (Trenner \\ oder /) einen Teil ".csteam"?
func hasCsteam(p string) bool {
	return strings.Contains(strings.ToLower(p), ".csteam") && func() bool {
		for _, c := range strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }) {
			if strings.EqualFold(c, ".csteam") {
				return true
			}
		}
		return false
	}()
}

// InCsteam: liegt der Ordner in einem Ordner ".csteam" (oder ist es einer)? Solche Ordner werden nie freigegeben.
func InCsteam(dir string) bool {
	return hasCsteam(filepath.ToSlash(filepath.Clean(dir)))
}
