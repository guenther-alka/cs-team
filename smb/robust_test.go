package smb

import (
	"encoding/binary"
	"testing"
)

// C1: Offsets ausserhalb des Security Descriptors -> Fehler, kein Panic
func TestDecodeSDBadOffsets(t *testing.T) {
	for _, pos := range []int{4, 8, 16} {
		for _, off := range []uint32{0xFFFFFFFF, 20, 8, 1} {
			b := make([]byte, 20)
			b[0] = 1
			binary.LittleEndian.PutUint16(b[2:4], 0x8004) // self-relative, DACL present
			binary.LittleEndian.PutUint32(b[pos:pos+4], off)
			if _, err := DecodeSD(b); err == nil {
				t.Errorf("pos %d off %d: kein Fehler", pos, off)
			}
		}
	}
}

// C2: ein Panic in processFrame wird zur getrennten Verbindung
func TestProcessFrameRecover(t *testing.T) {
	s := NewServer()
	resp, why := s.processFrameSafe(nil, make([]byte, 128), "test", false)
	_ = resp
	if why == "" {
		t.Skip("processFrame hat nil-conn ohne Panic behandelt")
	}
}
