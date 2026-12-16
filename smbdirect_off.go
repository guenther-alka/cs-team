//go:build !(linux && cgo)

package main

import (
	"errors"
	"net"
)

func listenDirect(string) (net.Listener, error) {
	return nil, errors.New("this build has no SMB Direct (build with cgo, libibverbs-dev and librdmacm-dev)")
}

func directCapable(net.IP) bool { return false }

// directKinds: which kinds of RDMA devices exist (iWARP / RoCE); none in this build
func directKinds() (iw, roce bool) { return false, false }

func directCheck() (string, string) {
	return "dieser Build hat kein SMB Direct (nur Linux mit cgo; Windows: nur TCP)", ""
}