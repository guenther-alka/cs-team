//go:build linux || freebsd || solaris || illumos || darwin

package smb

import (
	"os"
	"syscall"
)

// diskBytes: tatsaechlich belegter Platz (st_blocks * 512), ok=false wenn nicht ermittelbar.
// Bei Sparse-Dateien und komprimierten ZFS-Dateien ist er kleiner als die Dateigroesse.
func diskBytes(fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return uint64(st.Blocks) * 512, true
}
