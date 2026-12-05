//go:build windows

package smb

import "golang.org/x/sys/windows"

// diskFree: Gesamt-/freie Bytes des Dateisystems unter path (FileFsSize/FullSize-Information).
func diskFree(path string) (total, free uint64, ok bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	var avail, tot, totFree uint64
	if windows.GetDiskFreeSpaceEx(p, &avail, &tot, &totFree) != nil {
		return 0, 0, false
	}
	return tot, avail, true
}
