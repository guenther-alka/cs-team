package smb

import (
	"net"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRecvBuffer(t *testing.T) {
	for v, want := range map[string]int{"": rcvBufDefault, "0": 0, "1048576": 1 << 20, "5": rcvBufDefault, "x": rcvBufDefault, "-1": rcvBufDefault} {
		t.Setenv("CS_SMB_RCVBUF", v)
		if got := rcvBufSize(); got != want {
			t.Errorf("CS_SMB_RCVBUF=%q: %d, want %d", v, got, want)
		}
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	t.Setenv("CS_SMB_RCVBUF", "")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go net.Dial("tcp", ln.Addr().String())
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fixRecvBuffer(c)
	rc, _ := c.(*net.TCPConn).SyscallConn()
	rc.Control(func(fd uintptr) {
		if n, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF); err != nil || n != 2*rcvBufDefault {
			t.Errorf("receive buffer %d %v", n, err)
		}
	})
}
