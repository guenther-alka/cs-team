//go:build !(linux || freebsd || solaris || illumos || darwin)

package smb

import "os"

// diskBytes: auf dieser Plattform nicht ermittelbar, AllocationSize = Dateigroesse (auf 4K gerundet).
func diskBytes(fi os.FileInfo) (uint64, bool) { return 0, false }
