package smb

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestDssetupBasicInfo(t *testing.T) {
	req := make([]byte, 2)
	binary.LittleEndian.PutUint16(req, dsRoleBasicInformation)
	b, ok := dssetupCall(dsOpGetPrimaryDomainInfo, req)
	if !ok {
		t.Fatal("dssetupCall: not ok")
	}
	if binary.LittleEndian.Uint32(b[0:4]) == 0 {
		t.Error("info pointer is NULL")
	}
	if binary.LittleEndian.Uint16(b[4:6]) != dsRoleBasicInformation {
		t.Error("union tag is not 1")
	}
	if got := binary.LittleEndian.Uint32(b[8:12]); got != dsRoleStandaloneServer {
		t.Errorf("MachineRole %d, want %d (standalone server)", got, dsRoleStandaloneServer)
	}
	if binary.LittleEndian.Uint32(b[12:16]) != 0 {
		t.Error("Flags must be 0 (no directory service, not joined)")
	}
	if binary.LittleEndian.Uint32(b[16:20]) == 0 || binary.LittleEndian.Uint32(b[20:24]) != 0 || binary.LittleEndian.Uint32(b[24:28]) != 0 {
		t.Error("pointers: flat name set, DNS and forest NULL expected")
	}
	if len(b)%4 != 0 {
		t.Errorf("stub length %d not aligned", len(b))
	}
	wg := append(utf16le(computerName()), 0, 0)
	if !bytes.Contains(b, wg) {
		t.Error("work group name missing in the reply")
	}
	if binary.LittleEndian.Uint32(b[len(b)-4:]) != 0 {
		t.Error("WERROR is not ERROR_SUCCESS")
	}
}

func TestDssetupOtherLevelAndOpnum(t *testing.T) {
	req := make([]byte, 2)
	binary.LittleEndian.PutUint16(req, 3)
	b, ok := dssetupCall(dsOpGetPrimaryDomainInfo, req)
	if !ok || len(b) != 8 || binary.LittleEndian.Uint32(b[0:4]) != 0 || binary.LittleEndian.Uint32(b[4:8]) != werrInvalidParameter {
		t.Errorf("level 3: %v %v", b, ok)
	}
	if _, ok := dssetupCall(5, req); ok {
		t.Error("unknown opnum must fail")
	}
	if _, ok := dssetupCall(dsOpGetPrimaryDomainInfo, nil); ok {
		t.Error("short request must fail")
	}
}

func TestDssetupBindIsRecognized(t *testing.T) {
	// Bind mit einem Kontext auf DSSETUP + NDR32
	body := []byte{0xb8, 0x10, 0xb8, 0x10, 0, 0, 0, 0, 1, 0, 0, 0}
	body = append(body, 0, 0, 1, 0)
	body = append(body, dssetupUUID[:]...)
	body = append(body, 0, 0, 0, 0)
	body = append(body, ndrTransferUUID[:]...)
	body = append(body, 2, 0, 0, 0)
	hdr := rpcCommonHdr(rpcPTypeBind, 7, 16+len(body))
	pipe := &pipeState{}
	handleDCERPC(nil, nil, pipe, append(hdr, body...))
	if !pipe.bound || !pipe.dssetup {
		t.Fatalf("bound=%v dssetup=%v", pipe.bound, pipe.dssetup)
	}
	// Request Opnum 0, Level 1 -> Response
	rb := make([]byte, 8)
	rb = append(rb, 1, 0)
	binary.LittleEndian.PutUint16(rb[6:8], dsOpGetPrimaryDomainInfo)
	handleDCERPC(nil, nil, pipe, append(rpcCommonHdr(rpcPTypeRequest, 8, 16+len(rb)), rb...))
	if len(pipe.out) < 16 || pipe.out[2] != rpcPTypeResponse {
		t.Errorf("no response PDU: % x", pipe.out)
	}
}
