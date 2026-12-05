//go:build windows

package smb

import "golang.org/x/sys/windows"

// fileKey: Volume-Seriennummer und File-Index von path (Grundlage der Objekt-ID, objectid.go).
// FILE_FLAG_BACKUP_SEMANTICS, damit auch Ordner geoeffnet werden koennen; Zugriff 0 = nur Attribute.
func fileKey(path string) (vol, idx uint64, ok bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	hd, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(hd)
	var fi windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(hd, &fi) != nil {
		return 0, 0, false
	}
	return uint64(fi.VolumeSerialNumber), uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow), true
}
