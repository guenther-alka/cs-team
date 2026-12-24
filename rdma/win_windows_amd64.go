package rdma

import (
	"encoding/binary"
	"fmt"
	"net"
	"syscall"
	"unsafe"
)

var (
	k32       = syscall.NewLazyDLL("kernel32.dll")
	ws2       = syscall.NewLazyDLL("ws2_32.dll")
	pVAlloc   = k32.NewProc("VirtualAlloc")
	pVFree    = k32.NewProc("VirtualFree")
	pMapping  = k32.NewProc("CreateFileMappingW")
	pMapView  = k32.NewProc("MapViewOfFile")
	pUnmap    = k32.NewProc("UnmapViewOfFile")
	pEvent    = k32.NewProc("CreateEventW")
	pReset    = k32.NewProc("ResetEvent")
	pExpand   = k32.NewProc("ExpandEnvironmentStringsW")
	pEnum     = ws2.NewProc("WSCEnumProtocols")
	pProvPath = ws2.NewProc("WSCGetProviderPath")
)

// ptr: address outside the Go heap (VirtualAlloc, mapped view, COM object) as a pointer
func ptr(a uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&a)) }

func bytesAt(a uintptr, n int) []byte { return unsafe.Slice((*byte)(ptr(a)), n) }

// mem: memory that Go never moves and the driver may keep pointers to
func mem(n int) uintptr {
	a, _, _ := pVAlloc.Call(0, uintptr(n), 0x3000, 4) // MEM_COMMIT|MEM_RESERVE, PAGE_READWRITE
	if a == 0 {
		panic("rdma: VirtualAlloc")
	}
	return a
}

func memFree(a uintptr) { pVFree.Call(a, 0, 0x8000) }

func mapView(h uintptr, n int) (uintptr, error) {
	a, _, err := pMapView.Call(h, 6, 0, 0, uintptr(n)) // FILE_MAP_READ|WRITE
	if a == 0 {
		return 0, fmt.Errorf("MapViewOfFile: %w", err)
	}
	return a, nil
}

// com: call method i of a COM object
func com(obj uintptr, i int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(vt(obj, i), append([]uintptr{obj}, args...)...)
	return uint32(r)
}

func vt(obj uintptr, i int) uintptr {
	t := *(*uintptr)(ptr(obj))
	return *(*uintptr)(ptr(t + uintptr(i)*8))
}

func release(obj *uintptr) {
	if *obj != 0 {
		com(*obj, 2)
		*obj = 0
	}
}

const (
	hrPending  = 0x00000103
	hrMoreData = 0x80000005 // ND_BUFFER_OVERFLOW
	hrCanceled = 0xC0000120
)

func hrErr(op string, hr uint32) error {
	if hr == 0 {
		return nil
	}
	return fmt.Errorf("%s: 0x%08x", op, hr)
}

// guid in memory order
func guid(a uint32, b, c uint16, d ...byte) [16]byte {
	var g [16]byte
	binary.LittleEndian.PutUint32(g[0:], a)
	binary.LittleEndian.PutUint16(g[4:], b)
	binary.LittleEndian.PutUint16(g[6:], c)
	copy(g[8:], d)
	return g
}

var (
	iidFactory  = guid(1, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46)
	iidProvider = guid(0x0c5dd316, 0x5fdf, 0x47e6, 0xb2, 0xd0, 0x2a, 0x6e, 0xda, 0x8d, 0x39, 0xdd)
)

func putSockaddr(a uintptr, ip net.IP, port int) uintptr {
	b := bytesAt(a, 28)
	clear(b)
	if v := ip.To4(); v != nil {
		binary.LittleEndian.PutUint16(b, syscall.AF_INET)
		binary.BigEndian.PutUint16(b[2:], uint16(port))
		copy(b[4:], v)
		return 16
	}
	binary.LittleEndian.PutUint16(b, syscall.AF_INET6)
	binary.BigEndian.PutUint16(b[2:], uint16(port))
	copy(b[8:], ip.To16())
	return 28
}

func getSockaddr(b []byte) (net.IP, uint16) {
	port := binary.BigEndian.Uint16(b[2:])
	if binary.LittleEndian.Uint16(b) == syscall.AF_INET {
		return net.IP(append([]byte(nil), b[4:8]...)).To16(), port
	}
	return net.IP(append([]byte(nil), b[8:24]...)), port
}
