//go:build windows

package smb

import (
	"os"
	"sync"
	"syscall"
	"unsafe"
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

// rawFile: a second handle of the same open file that reads past the file cache of Windows. Only for large reads over
// SMB Direct on ZFS: ZFS has its own cache (ARC), and copying the data through the Windows cache as well halves the speed.
// Tested with OpenZFS 2.4.4: normal writes of any handle are seen at once; what a local program writes through a memory
// mapped file only after Windows has flushed it. NTFS is excluded: it returned old data next to buffered writes.
type rawFile struct {
	mu   sync.Mutex
	f    *os.File
	done bool // tried
}

const flagNoBuffering = 0x20000000

var (
	k32          = syscall.NewLazyDLL("kernel32.dll")
	procReOpen   = k32.NewProc("ReOpenFile")
	procVolInfoH = k32.NewProc("GetVolumeInformationByHandleW")
)

// zfsHandle: the open file is on a ZFS volume
func zfsHandle(h uintptr) bool {
	var fs [64]uint16
	r, _, _ := procVolInfoH.Call(h, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs)))
	return r != 0 && syscall.UTF16ToString(fs[:]) == "ZFS"
}

func (r *rawFile) get(f *os.File) *os.File {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return r.f
	}
	r.done = true
	c, err := f.SyscallConn()
	if err != nil {
		return nil
	}
	c.Control(func(h uintptr) {
		if !zfsHandle(h) {
			return
		}
		n, _, _ := procReOpen.Call(h, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, flagNoBuffering|syscall.FILE_FLAG_OVERLAPPED)
		if syscall.Handle(n) != syscall.InvalidHandle {
			r.f = os.NewFile(n, f.Name())
		}
	})
	return r.f
}

func (r *rawFile) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil {
		r.f.Close()
	}
	r.f, r.done = nil, true // not again, a read that still runs must not open it a second time
}

// readRDMA: read for SMB Direct; whatever the direct way does not deliver comes the normal way
func (of *openFile) readRDMA(b []byte, off int64) (int, error) {
	n := 0
	if len(b) >= 64<<10 && len(b)%4096 == 0 && off%4096 == 0 && uintptr(unsafe.Pointer(&b[0]))%4096 == 0 {
		if f := of.raw.get(of.f); f != nil {
			n, _ = f.ReadAt(b, off)
		}
	}
	if n == len(b) {
		return n, nil
	}
	m, err := of.f.ReadAt(b[n:], off+int64(n))
	return n + m, err
}
