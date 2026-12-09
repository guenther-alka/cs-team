//go:build linux || freebsd || solaris || illumos

package smb

import "os"

// seekData / seekHole: naechster Datenbereich bzw. naechstes Loch ab pos (SEEK_DATA = 3, SEEK_HOLE = 4: Linux, FreeBSD, illumos).
// ENXIO (ab pos kommen keine Daten mehr) kommt als Fehler zurueck.
func seekData(f *os.File, pos int64) (int64, error) { return f.Seek(pos, 3) }
func seekHole(f *os.File, pos int64) (int64, error) { return f.Seek(pos, 4) }

const sparseSeekOK = true
