package rdma

// nd_windows_amd64.go: NetworkDirect SPI version 1 (ndspi.h, MIT license of Microsoft), only used in the helper process.
// Version 1 because the Chelsio driver offers nothing else. All calls into the vendor DLL go through com() with method
// numbers from this file; a version 2 backend would replace it.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"
	"unsafe"
)

type ndProvider struct {
	path string
	id   [16]byte
	dll  *syscall.DLL
}

// ndProviders: NetworkDirect version 1 providers in the Winsock catalog
func ndProviders() ([]*ndProvider, error) {
	var size, werr uint32
	pEnum.Call(0, 0, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&werr)))
	if size == 0 {
		return nil, errors.New("winsock catalog is empty")
	}
	buf := make([]byte, size)
	if r, _, _ := pEnum.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&werr))); int32(r) < 0 {
		return nil, fmt.Errorf("WSCEnumProtocols: %d", werr)
	}
	const entry = 628
	le := binary.LittleEndian
	var l []*ndProvider
	for ; len(buf) >= entry; buf = buf[entry:] {
		e := buf[:entry]
		const flags = 0x2 | 0x4 | 0x8 | 0x80 // guaranteed delivery and order, message oriented, connect data
		af := le.Uint32(e[76:])
		if le.Uint32(e[0:])&flags != flags || le.Uint32(e[16:])&4 == 0 || le.Uint32(e[72:]) != 1 ||
			af != syscall.AF_INET && af != syscall.AF_INET6 || int32(le.Uint32(e[88:])) != -1 || le.Uint32(e[92:]) != 0 {
			continue
		}
		p := &ndProvider{}
		copy(p.id[:], e[20:36])
		path := make([]uint16, 520)
		n := uint32(len(path))
		if r, _, _ := pProvPath.Call(uintptr(unsafe.Pointer(&p.id[0])), uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&werr))); int32(r) != 0 {
			continue
		}
		full := make([]uint16, 1024)
		pExpand.Call(uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&full[0])), uintptr(len(full)))
		p.path = syscall.UTF16ToString(full)
		l = append(l, p)
	}
	return l, nil
}

// open: the INDProvider object
func (p *ndProvider) open() (uintptr, error) {
	if p.dll == nil {
		d, err := syscall.LoadDLL(p.path)
		if err != nil {
			return 0, err
		}
		p.dll = d
	}
	get, err := p.dll.FindProc("DllGetClassObject")
	if err != nil {
		return 0, err
	}
	m := mem(4096)
	defer memFree(m)
	copy(bytesAt(m, 16), p.id[:])
	copy(bytesAt(m+16, 16), iidFactory[:])
	copy(bytesAt(m+32, 16), iidProvider[:])
	r, _, _ := get.Call(m, m+16, m+64)
	if err := hrErr("DllGetClassObject", uint32(r)); err != nil {
		return 0, err
	}
	fac := *(*uintptr)(ptr(m + 64))
	defer release(&fac)
	if err := hrErr("CreateInstance", com(fac, 3, 0, m+32, m+72)); err != nil {
		return 0, err
	}
	return *(*uintptr)(ptr(m + 72)), nil
}

// addresses: local addresses this provider serves
func (p *ndProvider) addresses() ([]net.IP, error) {
	o, err := p.open()
	if err != nil {
		return nil, err
	}
	defer release(&o)
	m := mem(65536)
	defer memFree(m)
	*(*uintptr)(ptr(m)) = 65536 - 64
	list := m + 64
	if err := hrErr("QueryAddressList", com(o, 3, list, m)); err != nil {
		return nil, err
	}
	n := int(*(*int32)(ptr(list)))
	var l []net.IP
	for i := 0; i < n && i < 256; i++ { // SOCKET_ADDRESS_LIST: count, then {sockaddr*, length}
		sa := *(*uintptr)(ptr(list + 8 + uintptr(i)*16))
		sl := int(*(*int32)(ptr(list + 16 + uintptr(i)*16)))
		if sa == 0 || sl < 16 {
			continue
		}
		b := bytesAt(sa, sl)
		if af := binary.LittleEndian.Uint16(b); af != syscall.AF_INET && (af != syscall.AF_INET6 || sl < 28) {
			continue
		}
		ip, _ := getSockaddr(b)
		l = append(l, ip)
	}
	return l, nil
}

// overlapped: OVERLAPPED with its event, outside the Go heap
type overlapped struct{ ov, n uintptr }

func newOverlapped() overlapped {
	m := mem(4096)
	ev, _, _ := pEvent.Call(0, 1, 0, 0)
	*(*uintptr)(ptr(m + 24)) = ev
	return overlapped{m, m + 64}
}

func (o overlapped) free() {
	syscall.CloseHandle(syscall.Handle(*(*uintptr)(ptr(o.ov + 24))))
	memFree(o.ov)
}

func (o overlapped) reset() uintptr {
	ev := *(*uintptr)(ptr(o.ov + 24))
	clear(bytesAt(o.ov, 24))
	pReset.Call(ev)
	return o.ov
}

// wait: result of an operation of obj that may be pending
func (o overlapped) wait(obj uintptr, hr uint32) uint32 {
	if hr == hrPending {
		hr = com(obj, 4, o.ov, o.n, 1)
	}
	return hr
}

type ndInfo struct {
	vendor, device                               uint32
	inSge, inReq, inLen, outSge, outReq, outLen  uintptr
	inline, inRead, outRead, cq, reg, win, large uintptr
	caller, callee                               uintptr
}

type ndAdapter struct {
	o    uintptr
	ip   net.IP
	info ndInfo
}

func openAdapter(ip net.IP) (*ndAdapter, error) {
	pp, err := ndProviders()
	if err != nil {
		return nil, err
	}
	if len(pp) == 0 {
		return nil, errors.New("no NetworkDirect version 1 provider installed")
	}
	m := mem(4096)
	defer memFree(m)
	for _, p := range pp {
		o, e := p.open()
		if e != nil {
			err = fmt.Errorf("%s: %w", p.path, e)
			continue
		}
		n := putSockaddr(m, ip, 0)
		hr := com(o, 4, m, n, m+64)
		release(&o)
		if hr != 0 {
			err = hrErr("OpenAdapter "+ip.String(), hr)
			continue
		}
		a := &ndAdapter{o: *(*uintptr)(ptr(m + 64)), ip: ip}
		*(*uintptr)(ptr(m + 128)) = unsafe.Sizeof(a.info)
		if hr := com(a.o, 6, 1, m+256, m+128); hr != 0 {
			return nil, hrErr("adapter Query", hr)
		}
		a.info = *(*ndInfo)(ptr(m + 256))
		return a, nil
	}
	return nil, err
}

func (a *ndAdapter) listen(port int) (uintptr, error) {
	m := mem(4096)
	defer memFree(m)
	nbo := uintptr(port>>8 | port&0xFF<<8)
	hr := com(a.o, 13, 0, 6, nbo, 0, m)
	if err := hrErr("Listen", hr); err != nil {
		return 0, err
	}
	return *(*uintptr)(ptr(m)), nil
}

// register: the driver pins the memory
func (a *ndAdapter) register(p uintptr, n int, o overlapped) (uintptr, error) {
	h := o.ov + 128
	hr := o.wait(a.o, com(a.o, 9, p, uintptr(n), o.reset(), h))
	return *(*uintptr)(ptr(h)), hrErr("RegisterMemory", hr)
}

func (a *ndAdapter) deregister(h uintptr, o overlapped) {
	if h != 0 {
		o.wait(a.o, com(a.o, 10, h, o.reset()))
	}
}

// create: method i of the adapter returns a new object in its last parameter
func (a *ndAdapter) create(op string, i int, args ...uintptr) (uintptr, error) {
	m := mem(4096)
	defer memFree(m)
	if err := hrErr(op, com(a.o, i, append(args, m)...)); err != nil {
		return 0, err
	}
	return *(*uintptr)(ptr(m)), nil
}

// post: Send, Receive, Read, Write with one buffer. res = ND_RESULT, sge = scratch of the caller (128 bytes)
func post(ep uintptr, op int, res, sge, p uintptr, n int, mr uintptr, addr uint64, key uint32) uint32 {
	s := (*[3]uintptr)(ptr(sge))
	s[0], s[1], s[2] = p, uintptr(n), mr
	switch op {
	case opReceive:
		return com(ep, 8, res, sge, 1)
	case opSend:
		return com(ep, 6, res, sge, 1, 0)
	}
	d := bytesAt(sge+64, 20) // ND_MW_DESCRIPTOR, network byte order
	binary.BigEndian.PutUint64(d[0:], addr)
	binary.BigEndian.PutUint64(d[8:], uint64(n))
	binary.BigEndian.PutUint32(d[16:], key)
	switch op {
	case opRead:
		return com(ep, 11, res, sge, 1, sge+64, 0, 0)
	}
	return com(ep, 12, res, sge, 1, sge+64, 0, 0)
}

const (
	opReceive = iota
	opSend
	opRead
	opWrite
)
