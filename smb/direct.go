package smb

// direct.go (cs-smbdirekt): the two places where SMB Direct differs from TCP. The transport itself is
// outside this package: a net.Conn that also offers rdmaConn.

import (
	"encoding/binary"
	"io"
	"log"
)

// rdmaConn: transport with remote memory access; desc is the Buffer Descriptor V1 list of the request
type rdmaConn interface {
	MaxIO() uint32      // largest RDMA read/write of this connection
	MaxMessage() uint32 // largest message the client can buffer (without RDMA)
	// ohne Zwischenpuffer: use bekommt die gelesenen Daten, fill fuellt den RDMA-Puffer (weniger = Ende)
	RDMARead(n int, desc []byte, use func(off int, b []byte) error) error
	RDMAWrite(n int, desc []byte, fill func(off int, b []byte) (int, error)) (int, error)
	Invalidate(messageID uint64, desc []byte)
	NoInvalidate() bool // the driver cannot do that: Linux clients would hang and are refused
}

const (
	channelNone           = 0
	channelRDMAV1         = 1
	channelRDMAInvalidate = 2 // the client invalidates the memory itself if the server does not
)

// plain: SMB Direct without signing and encryption (Server.RDMAPlain); only then the Linux client uses
// RDMA read/write. For isolated storage networks. TCP connections are not affected.
func (c *conn) plain() bool {
	_, ok := c.nc.(rdmaConn)
	return ok && c.s.RDMAPlain
}

// rdmaFaster: does this client gain from SMB Direct? Signed or encrypted data travels in messages instead of RDMA
// read/write and is slower than TCP (measured with Linux and Windows as server: reads 3 to 16 %, writes 28 to 40 %).
// Windows clients demand signing in the default configuration; the server then only offers TCP.
func (c *conn) rdmaFaster() bool {
	return c.s.RDMAPlain && c.s.NoSigning && !c.s.Encrypt && !c.own().signReq.Load() && !c.own().encReq.Load()
}

// noteSigning: the client demands signing (SecurityMode of NEGOTIATE or SESSION_SETUP, SIGNING_REQUIRED)
func (c *conn) noteSigning(mode byte) {
	if mode&2 != 0 {
		c.own().signReq.Store(true)
	}
}

// unsignedOK: unsigned requests are accepted on this connection. Not from a client that demands signing and signs its
// requests (Windows, Linux): an unsigned one does not come from it. macOS 12 (nsmb.conf signing_required=yes) demands
// signing but signs only the TREE_CONNECT, so the demand alone is not enough.
func (c *conn) unsignedOK() bool {
	return ((c.s != nil && c.s.NoSigning) || c.plain()) && !c.own().signAll.Load()
}

// noteSigned: a request with a valid signature arrived. TREE_CONNECT does not count: 3.1.1 clients always sign it.
func (c *conn) noteSigned(cmd uint16) {
	if o := c.own(); cmd != cmdTreeConnect && cmd != cmdSessionSetup && o.signReq.Load() && !o.signAll.Load() {
		o.signAll.Store(true)
	}
}

// ioLimit: MaxTransact/Read/Write size offered in NEGOTIATE. Signed or encrypted data travels in
// messages, which the client must be able to buffer as a whole.
func (c *conn) ioLimit() uint32 {
	r, ok := c.nc.(rdmaConn)
	if !ok {
		return c.prof().maxIO
	}
	if c.plain() && !c.own().signReq.Load() { // a client that demands signing (Linux: rdma,sign) moves its data in messages
		return min(maxIO, r.MaxIO())
	}
	return min(maxIO, r.MaxIO(), r.MaxMessage())
}

// sealTooBig: the client encrypts on a SMB Direct connection although larger requests were agreed than its messages can
// hold (Linux: rdma,seal; NEGOTIATE does not tell). It would hang for ever, so the connection ends; TCP works.
func (c *conn) sealTooBig() bool {
	r, ok := c.nc.(rdmaConn)
	return ok && c.plain() && r.MaxMessage() < c.ioLimit()
}

// refuseLinux: the Linux client leaves the end of its memory registrations to the server. Where the driver of the
// server cannot do that (Windows), it would hang for ever; TCP works. It is known by its POSIX extensions context.
func (c *conn) refuseLinux(msg []byte, want311 bool) bool {
	r, ok := c.nc.(rdmaConn)
	if !ok || !r.NoInvalidate() || want311 && !hasContext(msg, 0x0100) {
		return false
	}
	log.Printf("smb direct %v: this server cannot serve Linux clients over SMB Direct, mount without the option rdma", c.nc.RemoteAddr())
	return true
}

// hasContext: NEGOTIATE context of this type
func hasContext(msg []byte, typ uint16) bool {
	if len(msg) < 64+36 {
		return false
	}
	le := binary.LittleEndian
	off := int(le.Uint32(msg[64+28:]))
	for i := int(le.Uint16(msg[64+32:])); i > 0 && off >= 64 && off+8 <= len(msg); i-- {
		if le.Uint16(msg[off:]) == typ {
			return true
		}
		off += (8 + int(le.Uint16(msg[off+2:])) + 7) &^ 7
	}
	return false
}

// channelDesc: transport and descriptor of a read/write that moves its data by RDMA.
// at = offset of the Channel field in the body, info = offset of the ChannelInfo offset/length fields.
func (c *conn) channelDesc(msg []byte, at, info int) (rdmaConn, []byte, bool) {
	b := msg[64:]
	ch := binary.LittleEndian.Uint32(b[at:])
	r, ok := c.nc.(rdmaConn)
	if !ok || ch != channelRDMAV1 && ch != channelRDMAInvalidate {
		return nil, nil, false
	}
	desc, ok := sliceAt(msg, int(binary.LittleEndian.Uint16(b[info:])), int(binary.LittleEndian.Uint16(b[info+2:])))
	return r, desc, ok
}

// announceInvalidate: with channel V1_INVALIDATE every reply, also an error, has to end the client's
// memory registration. at, info as for channelDesc.
func (c *conn) announceInvalidate(msg []byte, at, info int) {
	if len(msg) < 64+48 || binary.LittleEndian.Uint32(msg[64+at:]) != channelRDMAInvalidate {
		return
	}
	if r, desc, ok := c.channelDesc(msg, at, info); ok {
		r.Invalidate(binary.LittleEndian.Uint64(msg[24:]), desc)
	}
}

// rdmaReadReply: read the file straight into the client memory; the reply carries only the count (DataRemaining)
func (c *conn) rdmaReadReply(msg []byte, of *openFile, offset uint64, length uint32, h parsedHeader) []byte {
	r, desc, ok := c.channelDesc(msg, 36, 44)
	if !ok {
		return fail(cmdRead, statusInvalidParameter, h)
	}
	var ferr error
	n, err := r.RDMAWrite(int(length), desc, func(off int, b []byte) (int, error) {
		n, e := of.readRDMA(b, int64(offset)+int64(off))
		if n == 0 && e != nil && e != io.EOF {
			ferr = e
			return 0, e
		}
		return n, nil
	})
	if ferr != nil && n == 0 {
		return fail(cmdRead, statusAccessDenied, h)
	}
	if err != nil {
		log.Printf("smb direct: write to client: %v", err)
		return fail(cmdRead, statusUnexpectedIOError, h)
	}
	if n == 0 {
		return fail(cmdRead, statusEndOfFile, h)
	}
	of.audRead.Store(true)
	resp := make([]byte, 64+16)
	copy(resp, header(cmdRead, statusSuccess, h.messageID, h.treeID, h.sessionID))
	b := resp[64:]
	binary.LittleEndian.PutUint16(b[0:2], 17)
	b[2] = 64 + 16
	binary.LittleEndian.PutUint32(b[8:12], uint32(n)) // DataRemaining
	return resp
}
