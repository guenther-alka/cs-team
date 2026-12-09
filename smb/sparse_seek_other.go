//go:build !(linux || freebsd || solaris || illumos || darwin)

package smb

import (
	"errors"
	"os"
)

// ohne SEEK_DATA/SEEK_HOLE (z.B. Windows): die Datei gilt als ein einziger Datenbereich
func seekData(f *os.File, pos int64) (int64, error) { return 0, errors.ErrUnsupported }
func seekHole(f *os.File, pos int64) (int64, error) { return 0, errors.ErrUnsupported }

const sparseSeekOK = false
