//go:build unix

package smb

import (
	"os"
	"syscall"
)

// recordOf: block size of the file (ZFS: its record size, others mostly 4 KB = nothing to join) and its length
var recordOf = func(f *os.File) (rec, size int64) {
	fi, err := f.Stat()
	if err != nil {
		return 0, 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		rec = int64(st.Blksize)
	}
	return rec, fi.Size()
}
