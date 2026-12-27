//go:build !linux

package smb

import "os"

func writeBufs(f *os.File, bufs [][]byte, off int64) error {
	if len(bufs) == 1 {
		_, err := f.WriteAt(bufs[0], off)
		return err
	}
	return joinWrite(f, bufs, off)
}
