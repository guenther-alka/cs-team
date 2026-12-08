package smb

// svcctl (0.83.5): leere Dienste-Liste. Windows liest beim Auflisten der Objekte eines Computers
// (Dialog "Benutzer oder Gruppen auswaehlen", ADSI WinNT) auch die Dienste; ohne diese Schnittstelle
// wartet der Client mehrere Sekunden auf Zeitueberschreitungen. cs-team hat keine Dienste.

import (
	"crypto/rand"
	"encoding/binary"
)

func svcctlCall(pipe *pipeState, opnum uint16, stub []byte) ([]byte, bool) {
	var e ndrEnc
	switch opnum {
	case 15, 27: // OpenSCManagerW / A
		var h [20]byte
		rand.Read(h[4:])
		e.raw(h[:])
		e.u32(0)
		return e.b, true
	case 0: // CloseServiceHandle
		e.raw(make([]byte, 20))
		e.u32(0)
		return e.b, true
	case 14, 42: // EnumServicesStatusW / EnumServicesStatusExW: keine Dienste
		off := 28 // handle(20) + type(4) + state(4) -> cbBufSize
		if opnum == 42 {
			off = 32 // + InfoLevel(4)
		}
		if len(stub) < off+4 {
			return nil, false
		}
		cb := binary.LittleEndian.Uint32(stub[off : off+4])
		if cb > 1<<20 {
			return nil, false
		}
		e.u32(cb) // lpBuffer: max_count
		e.raw(make([]byte, cb))
		e.align(4)
		e.u32(0) // pcbBytesNeeded
		e.u32(0) // lpServicesReturned
		e.u32(0) // lpResumeIndex: NULL
		e.u32(0) // ERROR_SUCCESS
		return e.b, true
	}
	return nil, false
}
