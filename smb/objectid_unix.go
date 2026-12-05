//go:build !windows

package smb

import "syscall"

// fileKey: Geraet und Inode von path (Grundlage der Objekt-ID, objectid.go).
func fileKey(path string) (vol, idx uint64, ok bool) {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}
