//go:build !windows

package smb

import "os"

// openShared: on Unix a file may be deleted or renamed while it is open, nothing to add.
func openShared(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}
