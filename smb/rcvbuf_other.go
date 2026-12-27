//go:build !linux

package smb

import "net"

func fixRecvBuffer(net.Conn) {}
