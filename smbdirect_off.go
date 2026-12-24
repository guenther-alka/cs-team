//go:build !(linux && cgo) && !(windows && amd64)

package main

import (
	"errors"
	"net"
)

func listenDirect(string) (net.Listener, error) {
	return nil, errors.New("this build has no SMB Direct (build with cgo, libibverbs-dev and librdmacm-dev)")
}

func directCapable(net.IP) bool { return false }

const directTest = false

func directAddrs() []string { return nil }

func directCheck() (string, string) {
	return "dieser Build hat kein SMB Direct (nur Linux mit cgo und Windows x64)", ""
}
