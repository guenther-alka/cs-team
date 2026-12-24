package rdma

// wire_windows_amd64.go: messages between cs-team (parent) and the RDMA helper process (child). The driver DLL of
// the NIC vendor runs only in the helper: if it crashes, the parent loses the RDMA connections and nothing else.
// Commands go through stdin of the helper, events through its stdout; bulk data is in shared memory.

import "encoding/binary"

const (
	sendBuffers = 64
	dataBuffers = 16
	dataSize    = 1 << 20
	slots       = 16 // RDMA requests in flight per data buffer

	cmdListen = 1
	cmdAccept = 2
	cmdSend   = 3
	cmdRDMA   = 4
	cmdRecv   = 5
	cmdClose  = 6
	cmdPing   = 7

	evListen   = 1
	evRequest  = 2
	evAccepted = 3
	evDone     = 4
	evGone     = 5 // connection ended
	evFreed    = 6 // resources released, last event of a connection
	evPong     = 7

	kindRecv = 1
	kindSend = 2
	kindData = 3

	msgSize = 64
)

// msg: fixed size, the meaning of the fields depends on op
type msg struct {
	op, flag    uint32
	conn        uint32
	idx, off, n uint32
	key         uint32
	status      uint32
	addr        uint64
	ip          [16]byte
	port        uint16
}

func (m *msg) put(b []byte) {
	le := binary.LittleEndian
	for i, v := range [...]uint32{m.op, m.flag, m.conn, m.idx, m.off, m.n, m.key, m.status} {
		le.PutUint32(b[i*4:], v)
	}
	le.PutUint64(b[32:], m.addr)
	copy(b[40:56], m.ip[:])
	le.PutUint16(b[56:], m.port)
}

func (m *msg) get(b []byte) {
	le := binary.LittleEndian
	for i, p := range [...]*uint32{&m.op, &m.flag, &m.conn, &m.idx, &m.off, &m.n, &m.key, &m.status} {
		*p = le.Uint32(b[i*4:])
	}
	m.addr = le.Uint64(b[32:])
	copy(m.ip[:], b[40:56])
	m.port = le.Uint16(b[56:])
}

// shared memory of one connection: receive buffers, send buffers, RDMA buffers
func shmSize(recv, packet int) int { return dataOff(recv, packet) + dataBuffers*dataSize }
func sendOff(recv, packet int) int { return (recv*packet + 0xFFFF) &^ 0xFFFF }
func dataOff(recv, packet int) int {
	return (sendOff(recv, packet) + sendBuffers*packet + 0xFFFF) &^ 0xFFFF
}
