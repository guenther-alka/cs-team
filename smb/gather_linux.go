package smb

import (
	"os"

	"golang.org/x/sys/unix"
)

// writeBufs: consecutive pieces in one write, without copying them together (pwritev)
func writeBufs(f *os.File, bufs [][]byte, off int64) error {
	if len(bufs) == 1 {
		_, err := f.WriteAt(bufs[0], off)
		return err
	}
	total, n := 0, 0
	for _, b := range bufs {
		total += len(b)
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var werr error
	if err := rc.Control(func(fd uintptr) { // Control keeps the file open meanwhile
		for {
			n, werr = unix.Pwritev(int(fd), bufs, off)
			if werr != unix.EINTR {
				return
			}
		}
	}); err != nil {
		return err
	}
	if werr != nil {
		return &os.PathError{Op: "write", Path: f.Name(), Err: werr}
	}
	if n != total { // cut short: write everything again the ordinary way, which reports the reason
		return joinWrite(f, bufs, off)
	}
	return nil
}
