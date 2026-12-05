//go:build solaris || illumos || netbsd

package smb

import "golang.org/x/sys/unix"

// diskFree: Gesamt-/freie Bytes des Dateisystems unter path (FileFsSize/FullSize-Information).
func diskFree(path string) (total, free uint64, ok bool) {
	var st unix.Statvfs_t
	if unix.Statvfs(path, &st) != nil {
		return 0, 0, false
	}
	bs := uint64(st.Frsize)
	if bs == 0 {
		bs = uint64(st.Bsize)
	}
	return uint64(st.Blocks) * bs, uint64(st.Bavail) * bs, true
}
