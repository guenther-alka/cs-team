package smb

// path_windows.go: names that Windows itself would read differently from what the client sent.

import (
	"path/filepath"
	"strings"
	"syscall"
)

// hostName: seg may be used on this host as the entry name in dir. ':' would address a stream or, on NTFS, the same
// folder a second time ("dir::$INDEX_ALLOCATION"), and "SECRET~1.TXT" is a second name of a file (8.3). Both would reach
// a file under a name for which no ACL is stored. Clients never see such names, so they are refused.
func hostName(dir, seg string) bool {
	if !hostChars(seg) {
		return false
	}
	if !strings.Contains(seg, "~") {
		return true
	}
	p, err := syscall.UTF16PtrFromString(filepath.Join(dir, seg))
	if err != nil {
		return false
	}
	var d syscall.Win32finddata
	h, err := syscall.FindFirstFile(p, &d)
	if err != nil {
		return true // does not exist (yet)
	}
	syscall.FindClose(h)
	return strings.EqualFold(syscall.UTF16ToString(d.FileName[:]), seg)
}

// hostChars: Windows does not allow these characters in a name
func hostChars(seg string) bool { return !strings.ContainsAny(seg, `<>:"|?*`) }
