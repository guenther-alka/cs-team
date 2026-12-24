//go:build linux && cgo

// Package rdma: listener and reliable message connections on librdmacm/libibverbs (iWARP, also RoCE/IB).
// No SMB knowledge.
package rdma

/*
#cgo LDFLAGS: -ldl
#include <stdlib.h>
#include "rdma.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	sendBuffers = 64
	dataBuffers = 16
	dataSize    = 1 << 20
	maxPieces   = 16 // of one transfer; rdma.c sizes the queues for dataBuffers * 16
)

// chunk: a transfer (up to 1 MiB) runs as several RDMA reads or writes of this size at once.
// CS_SMB_RDMA_CHUNK in bytes (65536 to 1048576), 0 = one piece.
var chunk = chunkSize(envInt("CS_SMB_RDMA_CHUNK", 256<<10))

func chunkSize(n int) int {
	if n < 64<<10 || n > dataSize {
		return dataSize
	}
	return n
}

func envInt(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func rcErr(op string, rc C.int) error {
	if rc >= 0 {
		return nil
	}
	if rc == -C.int(syscall.ENOENT) && op != "" && strings.HasPrefix(op, "rdma listen") && C.rd_load() != 0 {
		return fmt.Errorf("%s: SMB Direct needs librdmacm and libibverbs (Debian/Ubuntu: apt install librdmacm1 libibverbs1 ibverbs-providers)", op)
	}
	return fmt.Errorf("%s: %w", op, syscall.Errno(-rc))
}

type Listener struct {
	ch           *C.struct_rdma_event_channel
	id           *C.struct_rdma_cm_id
	recv, packet int

	mu     sync.Mutex // conns, closed
	conns  map[*C.rd_conn]*Conn
	closed bool
	amu    sync.Mutex // one Accept at a time, not during Close
}

// Listen: addr like ":5445"; recv = posted receive buffers, packet = size of send and receive buffers
func Listen(addr string, recv, packet int) (*Listener, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	l := &Listener{recv: recv, packet: packet, conns: map[*C.rd_conn]*Conn{}}
	h, p := C.CString(host), C.CString(port)
	defer C.free(unsafe.Pointer(h))
	defer C.free(unsafe.Pointer(p))
	if err := rcErr("rdma listen "+addr, C.rd_listen(h, p, &l.ch, &l.id)); err != nil {
		return nil, err
	}
	return l, nil
}

// Accept: next connection; also handles disconnect events of the open ones
func (l *Listener) Accept() (*Conn, error) {
	l.amu.Lock()
	defer l.amu.Unlock()
	for {
		l.mu.Lock()
		closed := l.closed
		l.mu.Unlock()
		if closed {
			return nil, net.ErrClosed
		}
		var ev C.rd_event
		rc := C.rd_event_next(l.ch, 500, C.int(l.recv), C.int(l.packet), sendBuffers, C.int(l.packet), dataBuffers, dataSize, &ev)
		if err := rcErr("rdma event", rc); err != nil {
			return nil, err
		}
		switch ev._type {
		case 1:
			c := newConn(l, ev.conn)
			l.mu.Lock()
			l.conns[ev.conn] = c
			l.mu.Unlock()
			err := rcErr("rdma accept", C.rd_accept(ev.conn))
			go c.run()
			if err != nil {
				log.Printf("rdma accept: %v", err)
				c.Close()
				continue
			}
			return c, nil
		case 2:
			l.mu.Lock()
			c := l.conns[ev.conn]
			l.mu.Unlock()
			if c != nil {
				c.fail(io.EOF)
			}
		}
	}
}

func (l *Listener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	var all []*Conn
	for _, c := range l.conns {
		all = append(all, c)
	}
	l.mu.Unlock()
	for _, c := range all {
		c.Close()
		<-c.freed
	}
	l.amu.Lock()
	defer l.amu.Unlock()
	C.rd_unlisten(l.ch, l.id)
	return nil
}

type message struct{ i, n int }

type Conn struct {
	l             *Listener
	c             *C.rd_conn
	local, remote net.Addr

	mu    sync.RWMutex // held for reading around every use of c, for writing to free it
	gone  bool
	once  sync.Once
	err   error
	done  chan struct{}
	freed chan struct{}
	recv  chan message
	send  chan int   // free send buffers
	data  chan int   // free RDMA buffers
	res   []chan int // completion status per RDMA buffer
}

func newConn(l *Listener, rc *C.rd_conn) *Conn {
	c := &Conn{l: l, c: rc, done: make(chan struct{}), freed: make(chan struct{}),
		recv: make(chan message, l.recv), send: make(chan int, sendBuffers), data: make(chan int, dataBuffers)}
	for i := 0; i < sendBuffers; i++ {
		c.send <- i
	}
	for i := 0; i < dataBuffers; i++ {
		c.data <- i
		c.res = append(c.res, make(chan int, maxPieces))
	}
	addr := func(peer C.int) net.Addr {
		var ip [64]C.char
		var port C.int
		C.rd_addr(rc, peer, &ip[0], 64, &port)
		return &net.TCPAddr{IP: net.ParseIP(C.GoString(&ip[0])), Port: int(port)}
	}
	c.local, c.remote = addr(0), addr(1)
	return c
}

func (c *Conn) fail(err error) {
	c.once.Do(func() {
		c.err = err
		close(c.done)
	})
}

// run: completions; frees the connection when it has failed or was closed
func (c *Conn) run() {
	defer func() {
		c.l.mu.Lock()
		delete(c.l.conns, c.c)
		c.l.mu.Unlock()
		c.mu.Lock()
		c.gone = true
		C.rd_disconnect(c.c)
		C.rd_free(c.c)
		c.mu.Unlock()
		close(c.freed)
	}()
	defer c.guard("rdma completions")
	var wc [32]C.rd_wc
	for {
		select {
		case <-c.done:
			return
		default:
		}
		n := C.rd_poll(c.c, &wc[0], 32, 100)
		if n < 0 {
			c.fail(rcErr("rdma poll", n))
			return
		}
		for _, w := range wc[:n] {
			kind, i := uint64(w.id)>>56, int(uint64(w.id)&0xFFFFFFFF)
			if w.status != 0 {
				c.fail(fmt.Errorf("rdma completion: status %d (kind %d)", int(w.status), kind))
				return
			}
			switch kind {
			case C.RD_RECV:
				c.recv <- message{i, int(w.len)} // never full: one entry per posted buffer
			case C.RD_SEND:
				c.send <- i
			case C.RD_DATA:
				c.res[i] <- 0
			}
		}
	}
}

// use: run f while c is valid
func (c *Conn) use(f func() error) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.gone {
		return net.ErrClosed
	}
	return f()
}

func buf(base *C.char, i, size, n int) []byte {
	return unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(base), i*size)), n)
}

// Recv: the next message; its receive buffer is posted again before Recv returns
func (c *Conn) Recv() (b []byte, err error) {
	var m message
	select {
	case m = <-c.recv:
	case <-c.done:
		return nil, c.err
	}
	err = c.use(func() error {
		b = append([]byte(nil), buf(c.c.rbuf, m.i, c.l.packet, m.n)...)
		return rcErr("rdma post recv", C.rd_post_recv(c.c, C.int(m.i)))
	})
	return b, err
}

func (c *Conn) Send(b []byte, invalidate uint32) error {
	if len(b) > c.l.packet {
		return errors.New("rdma: message larger than the send buffer")
	}
	var i int
	select {
	case i = <-c.send:
	case <-c.done:
		return c.err
	}
	return c.use(func() error {
		copy(buf(c.c.sbuf, i, c.l.packet, len(b)), b)
		return rcErr("rdma post send", C.rd_post_send(c.c, C.int(i), C.int(len(b)), C.uint32_t(invalidate)))
	})
}

// buffer: a free registered RDMA buffer; it goes back with release
func (c *Conn) buffer() (i int, mem []byte, err error) {
	select {
	case i = <-c.data:
	case <-c.done:
		return 0, nil, c.err
	}
	err = c.use(func() error {
		if err := rcErr("rdma register", C.rd_buffer(c.c, C.int(i))); err != nil {
			return err
		}
		mem = unsafe.Slice((*byte)(unsafe.Pointer(unsafe.Slice(c.c.bbuf, dataBuffers)[i])), dataSize)
		return nil
	})
	if err != nil {
		c.data <- i
	}
	return i, mem, err
}

// release: buffer i is free again when its k outstanding transfers have ended. Without this a later transfer
// would take their completions for its own.
func (c *Conn) release(i, k int) {
	for ; k > 0; k-- {
		select {
		case <-c.res[i]:
		case <-c.done:
			return
		}
	}
	c.data <- i
}

// ReadRemote: read n bytes, described by up to 16 pieces of client memory (Windows describes 1 MB as two halves),
// into one buffer. use gets all of it at once, so the file sees one write and ZFS does not have to read a record
// that is overwritten as a whole.
func (c *Conn) ReadRemote(n int, addr []uint64, rkey []uint32, size []int, use func(b []byte) error) error {
	if n <= 0 || n > dataSize {
		return errors.New("rdma: bad transfer size")
	}
	csz := chunk
	pieces := func() (k int) {
		for _, s := range size {
			k += (s + csz - 1) / csz
		}
		return
	}
	for pieces() > maxPieces && csz < dataSize {
		csz *= 2
	}
	if pieces() > maxPieces {
		return errors.New("rdma: too many buffer descriptors")
	}
	i, mem, err := c.buffer()
	if err != nil {
		return err
	}
	posted := 0
	err = c.use(func() error {
		at := 0
		for j, s := range size {
			for off := 0; off < s; off += csz {
				l := min(csz, s-off)
				if err := rcErr("rdma post", C.rd_post_rdma_at(c.c, C.int(i), C.int(at), C.int(l), C.uint64_t(addr[j]+uint64(off)), C.uint32_t(rkey[j]), 0)); err != nil {
					return err
				}
				at += l
				posted++
			}
		}
		return nil
	})
	if err != nil {
		go c.release(i, posted)
		return err
	}
	for ; posted > 0; posted-- {
		select {
		case <-c.res[i]:
		case <-c.done:
			return c.err
		}
	}
	err = c.use(func() error { return use(mem[:n]) })
	c.data <- i
	return err
}

// WriteRemote: fill provides the data piece by piece with its offset in n and returns how much it put into b;
// a short piece (end of file) ends it. Piece j+1 is filled while piece j is on its way. It does not wait for the
// last pieces: the reply is sent afterwards on the same connection and cannot overtake them; if one of them fails,
// the connection ends and the reply never arrives.
func (c *Conn) WriteRemote(n int, addr uint64, rkey uint32, fill func(off int, b []byte) (int, error)) (int, error) {
	if n <= 0 || n > dataSize {
		return 0, errors.New("rdma: bad transfer size")
	}
	csz := max(chunk, (n+maxPieces-1)/maxPieces)
	i, mem, err := c.buffer()
	if err != nil {
		return 0, err
	}
	total, posted := 0, 0
	var ferr error
	for off := 0; off < n; off += csz {
		l, got := min(csz, n-off), 0
		err = c.use(func() error {
			if got, ferr = fill(off, mem[off:off+l]); ferr != nil || got <= 0 {
				got = 0
				return nil
			}
			return rcErr("rdma post", C.rd_post_rdma_at(c.c, C.int(i), C.int(off), C.int(got), C.uint64_t(addr+uint64(off)), C.uint32_t(rkey), 1))
		})
		if err != nil || got == 0 {
			break
		}
		posted++
		total = off + got
		if got < l {
			break
		}
	}
	go c.release(i, posted)
	if err != nil {
		return 0, err
	}
	if total == 0 {
		return 0, ferr
	}
	return total, nil
}

func (c *Conn) RemoteAddr() net.Addr { return c.remote }
func (c *Conn) LocalAddr() net.Addr  { return c.local }
func (c *Conn) Close() error         { c.fail(net.ErrClosed); return nil }

// Capable: an RDMA device serves this local address
func Capable(ip string) bool {
	s := C.CString(ip)
	defer C.free(unsafe.Pointer(s))
	return C.rd_capable(s) == 1
}
