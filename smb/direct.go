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

// unsignedOK: unsigned requests are accepted on this connection.
func (c *conn) unsignedOK() bool { return (c.s != nil && c.s.NoSigning) || c.plain() }

// ioLimit: MaxTransact/Read/Write size offered in NEGOTIATE. Signed or encrypted data travels in
// messages, which the client must be able to buffer as a whole.
func (c *conn) ioLimit() uint32 {
	r, ok := c.nc.(rdmaConn)
	if !ok {
		return maxIO
	}
	if c.plain() {
		return min(maxIO, r.MaxIO())
	}
	return min(maxIO, r.MaxIO(), r.MaxMessage())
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
		n, e := of.f.ReadAt(b, int64(offset)+int64(off))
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
