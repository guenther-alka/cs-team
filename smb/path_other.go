//go:build !windows

package smb

// hostName: Unix file systems have no second names for a file, see path_windows.go
func hostName(dir, seg string) bool { return true }

func hostChars(seg string) bool { return true }
