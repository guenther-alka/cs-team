//go:build !(solaris || illumos || netbsd || linux || freebsd || darwin || openbsd || dragonfly || windows)

package smb

// diskFree: auf nicht unterstuetzten Systemen unbekannt - Aufrufer melden dann Platzhalterwerte.
func diskFree(path string) (total, free uint64, ok bool) { return 0, 0, false }
