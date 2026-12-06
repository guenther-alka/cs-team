//go:build !windows

package mdns

import (
	"context"
	"net"
	"syscall"
)

// listenReuse: UDP-Socket mit SO_REUSEADDR, damit Port 5353 mit einem schon laufenden mDNS-Dienst geteilt werden kann
func listenReuse(addr string) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) { err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1) }); e != nil {
			return e
		}
		return err
	}}
	return lc.ListenPacket(context.Background(), "udp4", addr)
}
