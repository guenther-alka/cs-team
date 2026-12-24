package main

// smbdirect_windows_amd64.go: SMB Direct on Windows (NetworkDirect), for first tests. The driver of the
// network card runs in a helper process (rdma/helper_windows_amd64.go). Recommended for SMB Direct is cs-team on Linux.

import (
	"net"
	"strings"

	"cs-team/rdma"
)

func init() { rdma.HelperMain() } // does not return in the helper process

// directTest: the interface shows "for first tests" and the recommendation for Linux
const directTest = true

func directCheck() (why string, found string) {
	if !rdma.Libraries() {
		return "kein NetworkDirect-Treiber (Version 1) gefunden: RDMA-Treiber der Netzwerkkarte installieren", ""
	}
	var s []string
	for _, d := range rdma.Devices() {
		s = append(s, d.Name+", "+d.Kind)
	}
	if len(s) == 0 {
		return "keine RDMA-Netzwerkkarte mit IPv4-Adresse gefunden (NetworkDirect eingeschaltet? Get-NetAdapterRdma)", ""
	}
	return "", strings.Join(s, "; ") + ", fuer erste Tests"
}

// directAddrs: one listener per RDMA address, iWARP uses port 5445, RoCE 445
func directAddrs() (l []string) {
	for _, d := range rdma.Devices() {
		p := "5445"
		if strings.Contains(d.Kind, "RoCE") {
			p = "445"
		}
		l = append(l, net.JoinHostPort(d.Name, p))
	}
	return l
}

func directCapable(ip net.IP) bool { return rdma.Capable(ip.String()) }
