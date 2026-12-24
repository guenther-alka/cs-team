package rdma

// helper_windows_amd64.go: the child process. Reads commands from stdin, ends when stdin is closed (parent gone).

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

const helperArg = "rdma-helper"

// HelperMain: call it first in main; it does not return in the helper process
func HelperMain() {
	if len(os.Args) < 2 || os.Args[1] != helperArg {
		return
	}
	log.SetFlags(0) // the parent adds date and time
	log.SetPrefix("rdma helper: ")
	if len(os.Args) > 2 && os.Args[2] == "query" {
		json.NewEncoder(os.Stdout).Encode(queryAddresses())
		os.Exit(0)
	}
	newHelper(os.Stdout).loop(os.Stdin)
	os.Exit(0)
}

func newHelper(out io.Writer) *helper {
	return &helper{out: bufio.NewWriterSize(out, 64<<10), conns: map[uint32]*hconn{}}
}

func (h *helper) loop(r io.Reader) {
	in := bufio.NewReaderSize(r, 64<<10)
	var b [msgSize]byte
	for {
		if _, err := io.ReadFull(in, b[:]); err != nil {
			return // the parent has ended or closed the listener
		}
		var m msg
		m.get(b[:])
		h.command(&m)
	}
}

type address struct {
	IP, Provider, Error string
}

func queryAddresses() (l []address) {
	pp, err := ndProviders()
	if err != nil {
		return []address{{Error: err.Error()}}
	}
	for _, p := range pp {
		ips, err := p.addresses()
		if err != nil {
			l = append(l, address{Provider: p.path, Error: err.Error()})
		}
		for _, ip := range ips {
			l = append(l, address{IP: ip.String(), Provider: p.path})
		}
	}
	return l
}

type helper struct {
	omu sync.Mutex
	out *bufio.Writer

	mu           sync.Mutex
	conns        map[uint32]*hconn
	next         uint32
	recv, packet int
}

func (h *helper) event(l ...msg) {
	h.omu.Lock()
	defer h.omu.Unlock()
	var b [msgSize]byte
	for i := range l {
		l[i].put(b[:])
		h.out.Write(b[:])
	}
	if h.out.Flush() != nil { // the parent is gone
		os.Exit(0)
	}
}

func (h *helper) command(m *msg) {
	switch m.op {
	case cmdPing:
		h.event(msg{op: evPong})
		return
	case cmdListen:
		h.recv, h.packet = int(m.idx), int(m.n)
		a, err := openAdapter(net.IP(append([]byte(nil), m.ip[:]...)))
		var ls uintptr
		if err == nil {
			ls, err = a.listen(int(m.port))
		}
		if err != nil {
			log.Printf("%v", err)
			h.event(msg{op: evListen, status: 1})
			return
		}
		log.Printf("listen %s:%d, vendor %#x device %#x, read limits in %d out %d", a.ip, m.port,
			a.info.vendor, a.info.device, a.info.inRead, a.info.outRead)
		h.event(msg{op: evListen})
		go h.accept(a, ls)
		return
	}
	h.mu.Lock()
	c := h.conns[m.conn]
	h.mu.Unlock()
	if c == nil {
		return
	}
	switch m.op {
	case cmdAccept:
		if c.started {
			return
		}
		c.started = true
		go c.accept(uintptr(m.addr))
	case cmdClose:
		if !c.started { // refused by the parent
			c.started = true
			com(c.con, 9, 0, 0) // Reject
			close(c.polling)
			close(c.noticed)
			close(c.accepted)
		}
		c.close()
	default:
		c.post(m)
	}
}

// hconn: one connection in the helper
type hconn struct {
	h                *helper
	id               uint32
	a                *ndAdapter
	con, cq, ep      uintptr
	view, map_       uintptr
	mr               [3]uintptr // receive, send, RDMA buffers
	res, sge, list   uintptr
	nres             int
	mu               sync.Mutex // posting; closed
	closed           bool
	started          bool // accept or refusal, only used by the command loop
	once             sync.Once
	stop             chan struct{}
	accepted         chan struct{} // accept has ended
	polling, noticed chan struct{} // these goroutines have ended
	oCQ, oDis        overlapped
}

func (h *helper) accept(a *ndAdapter, ls uintptr) {
	o := newOverlapped()
	for bad := 0; ; {
		con, err := a.create("CreateConnector", 12)
		if err == nil {
			err = hrErr("GetConnectionRequest", o.wait(ls, com(ls, 5, con, o.reset())))
		}
		if err != nil {
			release(&con)
			if bad++; bad == 10 { // adapter gone or reset: the parent starts a new helper
				log.Printf("%v, giving up", err)
				os.Exit(1)
			}
			time.Sleep(time.Duration(bad) * 100 * time.Millisecond)
			continue
		}
		bad = 0
		h.mu.Lock()
		h.next++
		c := &hconn{h: h, id: h.next, a: a, con: con, stop: make(chan struct{}), polling: make(chan struct{}), noticed: make(chan struct{}), accepted: make(chan struct{})}
		h.conns[c.id] = c
		h.mu.Unlock()
		m := mem(4096)
		ev := msg{op: evRequest, conn: c.id}
		*(*uintptr)(ptr(m)) = 28
		if com(con, 12, m+64, m) == 0 {
			ip, port := getSockaddr(bytesAt(m+64, 28))
			copy(ev.ip[:], ip)
			ev.port = port
		}
		memFree(m)
		h.event(ev)
	}
}

// accept: resources, receive buffers, then the answer to the peer
func (c *hconn) accept(mapping uintptr) {
	defer close(c.accepted)
	h := c.h
	c.map_ = mapping
	err := func() error {
		var err error
		n := shmSize(h.recv, h.packet)
		if c.view, err = mapView(mapping, n); err != nil {
			return err
		}
		o := newOverlapped()
		defer o.free()
		for i, r := range [3][2]int{{0, h.recv * h.packet}, {sendOff(h.recv, h.packet), sendBuffers * h.packet}, {dataOff(h.recv, h.packet), dataBuffers * dataSize}} {
			if c.mr[i], err = c.a.register(c.view+uintptr(r[0]), r[1], o); err != nil {
				return err
			}
		}
		m := mem(4096)
		defer memFree(m)
		*(*uintptr)(ptr(m + 16)) = 512
		in, out := uintptr(16), uintptr(16)
		if hr := com(c.con, 10, m, m+8, m+256, m+16); hr == 0 || hr == hrMoreData {
			in, out = *(*uintptr)(ptr(m)), *(*uintptr)(ptr(m + 8))
		}
		lim := func(v, max uintptr) uintptr {
			if v == 0 || v > 16 { // not more than 16: some drivers refuse larger values
				v = 16
			}
			return min(v, max)
		}
		in, out = lim(in, c.a.info.inRead), lim(out, c.a.info.outRead)
		c.nres = h.recv + sendBuffers + dataBuffers*slots
		if c.cq, err = c.a.create("CreateCompletionQueue", 8, uintptr(c.nres+16)); err != nil {
			return err
		}
		if err := hrErr("CreateEndpoint", com(c.con, 5, c.cq, c.cq, uintptr(h.recv), uintptr(sendBuffers+dataBuffers*slots), 1, 1, in, out, m+32, m+40)); err != nil {
			return err
		}
		c.ep = *(*uintptr)(ptr(m + 40))
		c.res, c.sge, c.list = mem(c.nres*16), mem(4096), mem(4096)
		for i := 0; i < h.recv; i++ {
			if hr := c.postRecv(i); hr != 0 {
				return hrErr("Receive", hr)
			}
		}
		if err := hrErr("Accept", o.wait(c.con, com(c.con, 8, c.ep, 0, 0, o.reset()))); err != nil {
			return err
		}
		c.oCQ, c.oDis = newOverlapped(), newOverlapped()
		return nil
	}()
	if err != nil {
		log.Printf("connection %d: %v", c.id, err)
		close(c.polling)
		close(c.noticed)
		h.event(msg{op: evAccepted, conn: c.id, status: 1})
		c.close()
		return
	}
	h.event(msg{op: evAccepted, conn: c.id})
	go c.poll()
	go func() { // disconnect by the peer
		defer close(c.noticed)
		c.oDis.wait(c.con, com(c.con, 13, c.oDis.reset()))
		h.event(msg{op: evGone, conn: c.id})
	}()
}

func (c *hconn) postRecv(i int) uint32 {
	return post(c.ep, opReceive, c.res+uintptr(i*16), c.sge, c.view+uintptr(i*c.h.packet), c.h.packet, c.mr[0], 0, 0)
}

func (c *hconn) post(m *msg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.ep == 0 {
		return
	}
	h := c.h
	var hr uint32
	i := int(m.idx)
	switch {
	case m.op == cmdRecv && i < h.recv:
		hr = c.postRecv(i)
	case m.op == cmdSend && i < sendBuffers && int(m.n) <= h.packet:
		hr = post(c.ep, opSend, c.res+uintptr((h.recv+i)*16), c.sge, c.view+uintptr(sendOff(h.recv, h.packet)+i*h.packet), int(m.n), c.mr[1], 0, 0)
	case m.op == cmdRDMA && i < dataBuffers*slots && int(m.off)+int(m.n) <= dataSize:
		op := opRead
		if m.flag != 0 {
			op = opWrite
		}
		hr = post(c.ep, op, c.res+uintptr((h.recv+sendBuffers+i)*16), c.sge, c.view+uintptr(dataOff(h.recv, h.packet)+i/slots*dataSize+int(m.off)), int(m.n), c.mr[2], m.addr, m.key)
	default:
		hr = 0xC000000D
	}
	if hr != 0 && hr != hrPending {
		log.Printf("connection %d: post %d: 0x%08x", c.id, m.op, hr)
		h.event(msg{op: evGone, conn: c.id, status: hr})
	}
}

// poll: completions
func (c *hconn) poll() {
	defer close(c.polling)
	h := c.h
	ev := make([]msg, 0, 64)
	drain := func() int {
		ev = ev[:0]
		n := int(com(c.cq, 7, c.list, 64))
		for i := 0; i < n; i++ {
			r := *(*uintptr)(ptr(c.list + uintptr(i)*8))
			k := int(r-c.res) / 16
			m := msg{op: evDone, conn: c.id, status: *(*uint32)(ptr(r)), n: uint32(*(*uintptr)(ptr(r + 8)))}
			switch {
			case k < h.recv:
				m.flag, m.idx = kindRecv, uint32(k)
			case k < h.recv+sendBuffers:
				m.flag, m.idx = kindSend, uint32(k-h.recv)
			default:
				m.flag, m.idx = kindData, uint32(k-h.recv-sendBuffers)
			}
			ev = append(ev, m)
		}
		if n > 0 {
			h.event(ev...)
		}
		return n
	}
	for {
		select {
		case <-c.stop:
			for drain() > 0 {
			}
			return
		default:
		}
		if drain() > 0 {
			continue
		}
		hr := com(c.cq, 6, 1, c.oCQ.reset()) // arm, then look again: nothing may slip through
		if drain() > 0 && hr == hrPending {
			for drain() > 0 {
			}
		}
		if hr = c.oCQ.wait(c.cq, hr); hr != 0 && hr != hrCanceled {
			log.Printf("connection %d: Notify: 0x%08x", c.id, hr)
			h.event(msg{op: evGone, conn: c.id, status: hr})
			<-c.stop
			return
		}
	}
}

// cancel: end the pending requests of obj until the goroutine that waits for one of them has ended
func (c *hconn) cancel(obj uintptr, ended chan struct{}) {
	for {
		select {
		case <-ended:
			return
		default:
		}
		if obj != 0 {
			com(obj, 3) // CancelOverlappedRequests
		}
		select {
		case <-ended:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// close: end the connection and release everything; evFreed is the last event
func (c *hconn) close() {
	c.once.Do(func() {
		go func() {
			c.mu.Lock()
			c.closed = true
			c.mu.Unlock()
			close(c.stop)
			c.cancel(c.con, c.accepted)
			o := newOverlapped()
			if c.ep != 0 {
				o.wait(c.con, com(c.con, 14, o.reset())) // Disconnect
				com(c.ep, 3)                             // Flush
			}
			c.cancel(c.con, c.noticed)
			c.cancel(c.cq, c.polling)
			release(&c.ep)
			release(&c.con)
			release(&c.cq)
			for _, m := range c.mr {
				c.a.deregister(m, o)
			}
			o.free()
			if c.oCQ.ov != 0 {
				c.oCQ.free()
				c.oDis.free()
			}
			for _, m := range []uintptr{c.res, c.sge, c.list} {
				if m != 0 {
					memFree(m)
				}
			}
			if c.view != 0 {
				pUnmap.Call(c.view)
			}
			if c.map_ != 0 {
				syscall.CloseHandle(syscall.Handle(c.map_))
			}
			c.h.mu.Lock()
			delete(c.h.conns, c.id)
			c.h.mu.Unlock()
			c.h.event(msg{op: evFreed, conn: c.id})
		}()
	})
}
