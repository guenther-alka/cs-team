//go:build linux && cgo

package rdma

/*
#include "rdma.h"
*/
import "C"

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Device: an RDMA device as seen in /sys/class/infiniband
type Device struct {
	Name string // e.g. iwp2s0f4
	Kind string // iWARP, RoCE, InfiniBand, or software (rxe/siw)
	Soft bool   // software RDMA: works, but slower than TCP
}

// Libraries: librdmacm and libibverbs can be loaded
func Libraries() bool { return C.rd_load() == 0 }

// Devices: RDMA devices of this host (from sysfs, needs no library); empty = none
func Devices() []Device {
	dirs, _ := filepath.Glob("/sys/class/infiniband/*")
	sort.Strings(dirs)
	var l []Device
	for _, d := range dirs {
		d := Device{Name: filepath.Base(d)}
		_, err := os.Stat(filepath.Join("/sys/class/infiniband", d.Name, "device"))
		if err != nil { // no hardware behind it: rxe (RoCE) or siw (iWARP) on a normal NIC
			d.Soft = true
			if strings.Contains(d.Name, "siw") {
				d.Kind = "software iWARP (siw)"
			} else {
				d.Kind = "software RoCE (rxe)"
			}
			l = append(l, d)
			continue
		}
		nt := sysfs("/sys/class/infiniband/" + d.Name + "/node_type")
		ll := sysfs("/sys/class/infiniband/" + d.Name + "/ports/1/link_layer")
		switch {
		case strings.Contains(nt, "RNIC"):
			d.Kind = "iWARP"
		case ll == "Ethernet":
			d.Kind = "RoCE"
		default:
			d.Kind = "InfiniBand"
		}
		l = append(l, d)
	}
	return l
}

func sysfs(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
