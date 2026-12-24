//go:build !windows

package smb

import "os"

// openShared: on Unix a file may be deleted or renamed while it is open, nothing to add.
func openShared(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}

// rawFile: only used on Windows
type rawFile struct{}

func (*rawFile) close() {}

func (of *openFile) readRDMA(b []byte, off int64) (int, error) { return of.f.ReadAt(b, off) }
