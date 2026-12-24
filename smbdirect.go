//go:build linux && cgo

package main

// smbdirect.go: SMB Direct on Linux (listener: smbdirectlisten.go). Needs cgo, see smbdirect_off.go.

import (
	"net"
	"strings"

	"cs-team/rdma"
)

// directTest: SMB Direct is a normal function here, not "for first tests"
const directTest = false

// directCheck: why SMB Direct cannot run on this host ("" = nothing in the way), and the devices found
func directCheck() (why string, found string) {
	if !rdma.Libraries() {
		return "librdmacm/libibverbs fehlen: apt install librdmacm1 libibverbs1 ibverbs-providers", ""
	}
	devs := rdma.Devices()
	if len(devs) == 0 {
		return "kein RDMA-Geraet gefunden", ""
	}
	var s []string
	for _, d := range devs {
		t := d.Name + ", " + d.Kind
		if d.Soft {
			t += ", langsamer als TCP"
		}
		s = append(s, t)
	}
	return "", strings.Join(s, "; ")
}

// directKinds: which kinds of RDMA devices exist; InfiniBand and unknown kinds count as neither (default port :5445)
func directKinds() (iw, roce bool) {
	for _, d := range rdma.Devices() {
		switch {
		case strings.Contains(d.Kind, "iWARP"):
			iw = true
		case strings.Contains(d.Kind, "RoCE"):
			roce = true
		}
	}
	return iw, roce
}

// directAddrs: iWARP cards listen on :5445, RoCE cards (also soft-RoCE rxe) on :445 (RDMA port space, separate
// from TCP 445); a host with both gets both listeners
func directAddrs() (l []string) {
	iw, roce := directKinds()
	if iw || !roce {
		l = append(l, ":5445")
	}
	if roce {
		l = append(l, ":445")
	}
	return l
}

// directCapable: for FSCTL_QUERY_NETWORK_INTERFACE_INFO
func directCapable(ip net.IP) bool { return rdma.Capable(ip.String()) }
