//go:build darwin

package smb

import "os"

// macOS: SEEK_HOLE = 3, SEEK_DATA = 4 (umgekehrt zu Linux)
func seekData(f *os.File, pos int64) (int64, error) { return f.Seek(pos, 4) }
func seekHole(f *os.File, pos int64) (int64, error) { return f.Seek(pos, 3) }

const sparseSeekOK = true
