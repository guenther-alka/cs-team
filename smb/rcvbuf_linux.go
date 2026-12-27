package smb

import (
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// Linux 6.17 and 6.18 (also Proxmox VE 9) can shrink the receive buffer of a busy connection to about 1 KB ("tcp: stronger
// sk_rcvbuf checks", commit 1d2fbaad7cd8). The client may then hardly send any requests; macOS waits 5 seconds and more until
// it tries again, a video stops. A buffer size set by the program is left alone by the kernel.
const rcvBufDefault = 4 << 20 // the kernel doubles it for its own administration

// rcvBufSize: CS_SMB_RCVBUF in bytes (256 KB to 64 MB), 0 = the kernel decides
func rcvBufSize() int {
	v := os.Getenv("CS_SMB_RCVBUF")
	n, err := strconv.Atoi(v)
	if err != nil || n != 0 && (n < 256<<10 || n > 64<<20) {
		return rcvBufDefault
	}
	return n
}

// fixRecvBuffer: needs root (SO_RCVBUFFORCE); the ordinary limit of 208 KB would slow down writes, then better nothing
func fixRecvBuffer(c net.Conn) {
	t, ok := c.(*net.TCPConn)
	n := rcvBufSize()
	if !ok || n == 0 {
		return
	}
	if rc, err := t.SyscallConn(); err == nil {
		rc.Control(func(fd uintptr) { unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUFFORCE, n) })
	}
}
