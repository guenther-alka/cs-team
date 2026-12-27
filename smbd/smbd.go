// Package smbd: SMB Direct (MS-SMBD) server side in pure Go on top of a message link (package rdma).
// A Conn is a net.Conn that carries the Direct-TCP framing (4 byte length + SMB2 message) of the SMB
// server; here each message is fragmented into SMB Direct data transfers with credit flow control.
// RDMARead/RDMAWrite move bulk data by the buffer descriptors of an SMB2 read or write.
package smbd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Link: reliable, ordered RDMA connection. Recv reposts the receive buffer before it returns.
type Link interface {
	Recv() ([]byte, error)
	// Send blocks until a send buffer is free and does not keep b; invalidate != 0: remote invalidation of that token
	Send(b []byte, invalidate uint32) error
	// Transfers of up to maxReadWr through a registered buffer of the link, without a copy in between:
	// use gets the data read from the peer (all pieces addr/rkey/size in one buffer); fill writes into the buffer
	// and returns how much to send. WriteRemote may return before the data has arrived, a later Send never overtakes it.
	ReadRemote(n int, addr []uint64, rkey []uint32, size []int, use func(b []byte) error) error
	WriteRemote(n int, addr uint64, rkey uint32, fill func(off int, b []byte) (int, error)) (int, error)
	RemoteAddr() net.Addr
	LocalAddr() net.Addr
	Close() error
}

// gatherer: a link that sends one buffer to several pieces of client memory (Windows, where every piece costs a message to
// the helper process and Windows clients describe 1 MB as two halves)
type gatherer interface {
	WriteGather(n int, addr []uint64, rkey []uint32, size []int, fill func(b []byte) (int, error)) (int, error)
}

const (
	Version     = 0x0100
	RecvCredits = 255  // receive buffers the Link has posted
	PacketSize  = 8192 // size of send and receive buffers
	maxReadWr   = 1 << 20
	maxFrag     = 8<<20 + 1<<16 // largest reassembled message we accept
	headerLen   = 20
	dataOffset  = 24
	flagRespond = 0x0001
)

// packets: send messages are built here (Send copies them)
var packets = sync.Pool{New: func() any { return new([PacketSize]byte) }}

type Conn struct {
	link Link

	mu          sync.Mutex
	cond        *sync.Cond
	sendCredits int
	newGrant    int // reposted receive buffers not yet granted to the peer
	peerCredits int // granted and not yet used by the peer
	respond     bool
	queue       [][]byte
	queued      int
	partial     []byte
	rest        []byte // unread part of the current frame
	err         error
	deadline    time.Time
	timer       *time.Timer

	wmu      sync.Mutex // one upper layer message at a time
	kick     chan struct{}
	done     chan struct{}
	sendSize int
	peerFrag int
	peerRecv int // receive buffer size of the peer
	// peerCredits0: receive buffers the peer asked to have granted
	peerCredits0 int
	inv          map[uint64]uint32 // message id -> token to invalidate with the reply
}

// Accept: SMB Direct negotiation on a new link, then start of the receive loop
func Accept(l Link) (*Conn, error) {
	guard := time.AfterFunc(10*time.Second, func() { l.Close() })
	defer guard.Stop()
	req, err := l.Recv()
	if err != nil {
		l.Close()
		return nil, fmt.Errorf("smbd negotiate: %w", err)
	}
	le := binary.LittleEndian
	if len(req) < 20 || le.Uint16(req[0:]) > Version || le.Uint16(req[2:]) < Version {
		l.Close()
		return nil, errors.New("smbd negotiate: bad request")
	}
	peerRecv, peerFrag := int(le.Uint32(req[12:])), int(le.Uint32(req[16:]))
	if le.Uint16(req[6:]) == 0 || peerRecv < 128 || peerFrag < 128<<10 {
		l.Close()
		return nil, fmt.Errorf("smbd negotiate: credits %d, receive %d, fragmented %d", le.Uint16(req[6:]), peerRecv, peerFrag)
	}
	c := &Conn{link: l, kick: make(chan struct{}, 1), done: make(chan struct{}),
		sendSize: min(PacketSize, peerRecv), peerFrag: peerFrag, peerCredits: RecvCredits,
		peerRecv: peerRecv, peerCredits0: min(int(le.Uint16(req[6:])), RecvCredits)}
	c.cond = sync.NewCond(&c.mu)
	r := make([]byte, 32)
	le.PutUint16(r[0:], Version)
	le.PutUint16(r[2:], Version)
	le.PutUint16(r[4:], Version)
	le.PutUint16(r[8:], RecvCredits)  // CreditsRequested
	le.PutUint16(r[10:], RecvCredits) // CreditsGranted
	le.PutUint32(r[16:], maxReadWr)
	le.PutUint32(r[20:], uint32(c.sendSize))
	le.PutUint32(r[24:], PacketSize)
	le.PutUint32(r[28:], maxFrag)
	if err := l.Send(r, 0); err != nil {
		l.Close()
		return nil, fmt.Errorf("smbd negotiate: %w", err)
	}
	go c.receive()
	go c.grant()
	return c, nil
}

// MaxIO: largest SMB2 read/write when the data moves by RDMA
func (c *Conn) MaxIO() uint32 { return maxReadWr }

// MaxMessage: largest read/write that travels in messages. A peer reassembles a message in its
// receive buffers (Linux: 255 of 1364 bytes), so it must fit into them, not only into peerFrag.
func (c *Conn) MaxMessage() uint32 {
	n := min(maxReadWr, c.peerFrag, (c.peerCredits0-2)*(c.peerRecv-dataOffset)) - 4096
	return uint32(max(n, 8192) &^ 4095)
}

// Peer: receive buffer size, largest message and credits the client named in the SMB Direct negotiation (log)
func (c *Conn) Peer() (recv, frag, credits int) { return c.peerRecv, c.peerFrag, c.peerCredits0 }

func (c *Conn) fail(err error) {
	c.mu.Lock()
	first := c.err == nil
	if first {
		c.err = err
		close(c.done)
	}
	c.cond.Broadcast()
	c.mu.Unlock()
	if first {
		c.link.Close()
	}
}

func (c *Conn) receive() {
	defer c.guard("smbd receive")
	le := binary.LittleEndian
	for {
		m, err := c.link.Recv()
		if err != nil {
			c.fail(err)
			return
		}
		if len(m) < headerLen {
			c.fail(errors.New("smbd: short message"))
			return
		}
		remaining, off, n := int(le.Uint32(m[8:])), int(le.Uint32(m[12:])), int(le.Uint32(m[16:]))
		if n > 0 && (off < headerLen || off > len(m) || n > len(m)-off) {
			c.fail(errors.New("smbd: bad data offset or length"))
			return
		}
		c.mu.Lock()
		c.sendCredits += int(le.Uint16(m[2:]))
		c.peerCredits--
		c.newGrant++
		if le.Uint16(m[4:])&flagRespond != 0 {
			c.respond = true
		}
		var bad error
		if n > 0 {
			if len(c.partial)+n+remaining > maxFrag+4 || c.queued > 8*maxFrag {
				bad = errors.New("smbd: message too large")
			} else {
				if c.partial == nil { // 4 bytes in front for the frame length, room for the announced rest
					c.partial = make([]byte, 4, 4+max(n, min(n+remaining, maxReadWr+1<<16)))
				}
				c.partial = append(c.partial, m[off:off+n]...)
				if remaining == 0 {
					c.queue = append(c.queue, c.partial)
					c.queued += len(c.partial)
					c.partial = nil
				}
			}
		}
		c.cond.Broadcast()
		c.mu.Unlock()
		if bad != nil {
			c.fail(bad)
			return
		}
		select {
		case c.kick <- struct{}{}:
		default:
		}
	}
}

// grant: empty messages that give credits back, or answer a keepalive
func (c *Conn) grant() {
	defer c.guard("smbd grant")
	for {
		select {
		case <-c.kick:
		case <-c.done:
			return
		}
		c.mu.Lock()
		need := c.sendCredits > 0 && (c.respond || c.newGrant > 0 && c.peerCredits < RecvCredits/2)
		c.mu.Unlock()
		if need {
			if err := c.transmit(nil, 0, 0); err != nil {
				c.fail(err)
				return
			}
		}
	}
}

// transmit: one data transfer message; waits for a send credit. The last credit is only used
// together with a grant, otherwise both sides could stop.
func (c *Conn) transmit(data []byte, remaining int, invalidate uint32) error {
	c.mu.Lock()
	for c.err == nil && (c.sendCredits == 0 || c.sendCredits == 1 && c.newGrant == 0) {
		c.cond.Wait()
	}
	if c.err != nil {
		defer c.mu.Unlock()
		return c.err
	}
	c.sendCredits--
	grant := c.newGrant
	c.newGrant = 0
	c.peerCredits += grant
	c.respond = false
	c.mu.Unlock()

	n := headerLen
	if len(data) > 0 {
		n = dataOffset + len(data)
	}
	p := packets.Get().(*[PacketSize]byte)
	defer packets.Put(p)
	m := p[:n]
	clear(m[:min(n, dataOffset)])
	le := binary.LittleEndian
	le.PutUint16(m[0:], RecvCredits)
	le.PutUint16(m[2:], uint16(grant))
	le.PutUint32(m[8:], uint32(remaining))
	if len(data) > 0 {
		le.PutUint32(m[12:], dataOffset)
		le.PutUint32(m[16:], uint32(len(data)))
		copy(m[dataOffset:], data)
	}
	return c.link.Send(m, invalidate)
}

// Invalidate: the reply to SMB2 request messageID ends the memory registration named in desc
// (SMB2 channel RDMA_V1_INVALIDATE: the Linux client does not invalidate by itself then).
func (c *Conn) Invalidate(messageID uint64, desc []byte) {
	if len(desc) < 16 {
		return
	}
	c.mu.Lock()
	if c.inv == nil {
		c.inv = map[uint64]uint32{}
	}
	c.inv[messageID] = binary.LittleEndian.Uint32(desc[8:])
	c.mu.Unlock()
}

// NoInvalidate: the link cannot do the remote invalidation (Windows)
func (c *Conn) NoInvalidate() bool {
	l, ok := c.link.(interface{ NoInvalidate() bool })
	return ok && l.NoInvalidate()
}

// invalidation: the token for this reply, if it is one that was announced
func (c *Conn) invalidation(m []byte) uint32 {
	// not for interim replies (STATUS_PENDING), the request is still running then
	if len(m) < 64 || m[0] != 0xFE || binary.LittleEndian.Uint32(m[8:]) == 0x00000103 {
		return 0
	}
	id := binary.LittleEndian.Uint64(m[24:])
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.inv[id]
	delete(c.inv, id)
	return t
}

// Write: exactly one frame (4 byte length + message) per call, as the SMB server writes it
func (c *Conn) Write(p []byte) (int, error) {
	if len(p) < 4 || int(binary.BigEndian.Uint32(p)&0xFFFFFF) != len(p)-4 {
		return 0, errors.New("smbd: write is not one frame")
	}
	m := p[4:]
	if len(m) > c.peerFrag {
		return 0, fmt.Errorf("smbd: message of %d bytes larger than the peer accepts (%d)", len(m), c.peerFrag)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	chunk := c.sendSize - dataOffset
	token := c.invalidation(m)
	for len(m) > 0 {
		n := min(chunk, len(m))
		inv := uint32(0)
		if n == len(m) { // with the last fragment
			inv = token
		}
		if err := c.transmit(m[:n], len(m)-n, inv); err != nil {
			c.fail(err)
			return 0, err
		}
		m = m[n:]
	}
	return len(p), nil
}

// Read: the frames of the received messages as a byte stream
func (c *Conn) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.rest) == 0 {
		if len(c.queue) > 0 {
			m := c.queue[0]
			c.queue = c.queue[1:]
			c.queued -= len(m)
			binary.BigEndian.PutUint32(m, uint32(len(m)-4))
			c.rest = m
			break
		}
		if c.err != nil {
			return 0, io.EOF
		}
		if !c.deadline.IsZero() && !time.Now().Before(c.deadline) {
			return 0, os.ErrDeadlineExceeded
		}
		c.cond.Wait()
	}
	n := copy(b, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

// descriptors: Buffer Descriptor V1 (offset 8, token 4, length 4), covering size bytes. op moves one
// piece and returns how much; less than asked ends the transfer (end of file). Result: bytes moved.
func descriptors(size int, desc []byte, op func(off, n int, addr uint64, rkey uint32) (int, error)) (int, error) {
	le := binary.LittleEndian
	if len(desc) == 0 || len(desc)%16 != 0 || len(desc) > 16*16 {
		return 0, errors.New("smbd: bad buffer descriptor")
	}
	done := 0
	for ; len(desc) > 0 && done < size; desc = desc[16:] {
		addr, rkey, n := le.Uint64(desc), le.Uint32(desc[8:]), int(le.Uint32(desc[12:]))
		for n > 0 && done < size {
			k := min(n, size-done, maxReadWr)
			got, err := op(done, k, addr, rkey)
			done += got
			if err != nil || got < k {
				return done, err
			}
			addr, n = addr+uint64(k), n-k
		}
	}
	if done < size {
		return done, errors.New("smbd: peer buffer too small")
	}
	return done, nil
}

// RDMARead: read size bytes of the client memory; use gets them in one piece per maxReadWr
func (c *Conn) RDMARead(size int, desc []byte, use func(off int, b []byte) error) error {
	var addr []uint64
	var rkey []uint32
	var part []int
	at, sum := 0, 0 // offset and size of the collected pieces
	flush := func() error {
		if sum == 0 {
			return nil
		}
		err := c.link.ReadRemote(sum, addr, rkey, part, func(b []byte) error { return use(at, b) })
		at, sum = at+sum, 0
		addr, rkey, part = addr[:0], rkey[:0], part[:0]
		return err
	}
	_, err := descriptors(size, desc, func(_, n int, a uint64, k uint32) (int, error) {
		if sum+n > maxReadWr {
			if err := flush(); err != nil {
				return 0, err
			}
		}
		addr, rkey, part = append(addr, a), append(rkey, k), append(part, n)
		sum += n
		return n, nil
	})
	if err != nil {
		return err
	}
	return flush()
}

// RDMAWrite: put up to size bytes into the client memory, fill provides them piece by piece
func (c *Conn) RDMAWrite(size int, desc []byte, fill func(off int, b []byte) (int, error)) (int, error) {
	if g, ok := c.link.(gatherer); ok && size <= maxReadWr && len(desc) <= 16*16 { // one file read for all pieces
		var addr []uint64
		var rkey []uint32
		var part []int
		n, err := descriptors(size, desc, func(_, n int, a uint64, k uint32) (int, error) {
			addr, rkey, part = append(addr, a), append(rkey, k), append(part, n)
			return n, nil
		})
		if err != nil {
			return 0, err
		}
		return g.WriteGather(n, addr, rkey, part, func(b []byte) (int, error) { return fill(0, b) })
	}
	return descriptors(size, desc, func(off, n int, addr uint64, rkey uint32) (int, error) {
		return c.link.WriteRemote(n, addr, rkey, func(rel int, b []byte) (int, error) { return fill(off+rel, b) })
	})
}

func (c *Conn) Close() error         { c.fail(net.ErrClosed); return nil }
func (c *Conn) LocalAddr() net.Addr  { return c.link.LocalAddr() }
func (c *Conn) RemoteAddr() net.Addr { return c.link.RemoteAddr() }

func (c *Conn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if !t.IsZero() {
		c.timer = time.AfterFunc(time.Until(t), func() {
			c.mu.Lock()
			c.cond.Broadcast()
			c.mu.Unlock()
		})
	}
	return nil
}
func (c *Conn) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }
func (c *Conn) SetWriteDeadline(time.Time) error { return nil }
