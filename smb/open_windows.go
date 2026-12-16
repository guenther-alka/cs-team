//go:build windows

package smb

import (
	"os"
	"syscall"
)

// openShared: like os.OpenFile, but with FILE_SHARE_DELETE. Go opens files without it, and then Windows
// refuses to delete or rename a file as long as any handle of this server (another client's open, a
// handle the client keeps open for a moment after close) is still open. SMB expects that to work.
func openShared(name string, flag int, perm os.FileMode) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	var access uint32
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_RDONLY:
		access = syscall.GENERIC_READ
	case os.O_WRONLY:
		access = syscall.GENERIC_WRITE
	case os.O_RDWR:
		access = syscall.GENERIC_READ | syscall.GENERIC_WRITE
	}
	if flag&os.O_APPEND != 0 {
		access &^= syscall.GENERIC_WRITE
		access |= syscall.FILE_APPEND_DATA
	}
	var mode uint32
	switch {
	case flag&(os.O_CREATE|os.O_EXCL) == (os.O_CREATE | os.O_EXCL):
		mode = syscall.CREATE_NEW
	case flag&(os.O_CREATE|os.O_TRUNC) == (os.O_CREATE | os.O_TRUNC):
		mode = syscall.CREATE_ALWAYS
	case flag&os.O_CREATE != 0:
		mode = syscall.OPEN_ALWAYS
	case flag&os.O_TRUNC != 0:
		mode = syscall.TRUNCATE_EXISTING
	default:
		mode = syscall.OPEN_EXISTING
	}
	attrs := uint32(syscall.FILE_ATTRIBUTE_NORMAL | syscall.FILE_FLAG_BACKUP_SEMANTICS) // BACKUP_SEMANTICS: directories can be opened too
	if perm&0o200 == 0 && flag&os.O_CREATE != 0 {
		attrs = syscall.FILE_ATTRIBUTE_READONLY | syscall.FILE_FLAG_BACKUP_SEMANTICS
	}
	h, err := syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, mode, attrs, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}