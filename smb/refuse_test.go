package smb

import (
	"encoding/binary"
	"net"
	"testing"
)

// noInvLink: SMB Direct connection of a server whose driver has no remote invalidation (Windows)
type noInvLink struct {
	net.Conn
	no bool
}

func (noInvLink) MaxIO() uint32                                                      { return 1 << 20 }
func (noInvLink) MaxMessage() uint32                                                 { return 1 << 20 }
func (noInvLink) RDMARead(int, []byte, func(int, []byte) error) error                { return nil }
func (noInvLink) RDMAWrite(int, []byte, func(int, []byte) (int, error)) (int, error) { return 0, nil }
func (noInvLink) Invalidate(uint64, []byte)                                          {}
func (l noInvLink) NoInvalidate() bool                                               { return l.no }
func (noInvLink) RemoteAddr() net.Addr                                               { return &net.TCPAddr{} }

func negotiateWith(ctx ...uint16) []byte {
	le := binary.LittleEndian
	m := make([]byte, 64+40)
	le.PutUint16(m[64+2:], 1)
	le.PutUint16(m[64+36:], dialect311)
	le.PutUint32(m[64+28:], uint32(len(m)))
	le.PutUint16(m[64+32:], uint16(len(ctx)))
	for _, t := range ctx {
		c := make([]byte, 16)
		le.PutUint16(c, t)
		le.PutUint16(c[2:], 5) // odd length: the next one is aligned to 8
		m = append(m, c...)
	}
	return m
}

// TestRefuseLinux: over SMB Direct without remote invalidation Linux clients get an error instead of a hang; Windows
// clients, TCP and servers with remote invalidation are not affected.
func TestRefuseLinux(t *testing.T) {
	linux, windows := negotiateWith(1, 2, 0x0100), negotiateWith(1, 2, 3)
	for _, x := range []struct {
		name string
		nc   net.Conn
		msg  []byte
		v311 bool
		want bool
	}{
		{"linux, no invalidate", noInvLink{no: true}, linux, true, true},
		{"old dialect, no invalidate", noInvLink{no: true}, windows, false, true},
		{"windows, no invalidate", noInvLink{no: true}, windows, true, false},
		{"linux, invalidate", noInvLink{}, linux, true, false},
		{"linux, tcp", &net.TCPConn{}, linux, true, false},
	} {
		c := &conn{}
		c.nc = x.nc
		if got := c.refuseLinux(x.msg, x.v311); got != x.want {
			t.Errorf("%s: %v", x.name, got)
		}
	}
	for i := range linux { // truncated and damaged requests must not panic
		hasContext(linux[:i], 0x0100)
		b := append([]byte(nil), linux...)
		b[i] = 0xFF
		hasContext(b, 0x0999)
	}
}
