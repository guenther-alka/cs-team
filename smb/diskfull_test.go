package smb

import (
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"testing"
)

func TestIOStatus(t *testing.T) {
	for _, e := range diskFullErrs {
		if st := ioStatus(&os.PathError{Op: "write", Path: "x", Err: e}, statusAccessDenied); st != statusDiskFull {
			t.Errorf("%v: %x", e, st)
		}
	}
	if st := ioStatus(os.ErrPermission, statusAccessDenied); st != statusAccessDenied {
		t.Errorf("permission: %x", st)
	}
	if st := ioStatus(errors.New("other"), statusUnexpectedIOError); st != statusUnexpectedIOError {
		t.Errorf("other: %x", st)
	}
}

// a write to a full disk (/dev/full: every write fails with ENOSPC)
func TestWriteDiskFull(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /dev/full")
	}
	f, err := os.OpenFile("/dev/full", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	c := newConn(NewServer())
	c.sessions[1] = &session{authenticated: true, user: "me"}
	id := c.newFileID()
	c.files[id] = &openFile{path: "/dev/full", relPath: "full", f: f}
	resp := c.handleWrite(wtWriteMsg(id, 0, "abc"), parsedHeader{cmd: cmdWrite, messageID: 1, sessionID: 1})
	if st := binary.LittleEndian.Uint32(resp[8:12]); st != statusDiskFull {
		t.Fatalf("status %x", st)
	}
}

// Session numbers after a restart must differ from those before it (Windows clients: system error 59)
func TestSessionNumbersAfterRestart(t *testing.T) {
	a, b := NewServer().sessCtr.Load(), NewServer().sessCtr.Load()
	if a == 0 || b == 0 || a == b || a>>48 != 0 {
		t.Fatalf("start values %x %x", a, b)
	}
}
