package smb

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func TestEPMStub(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go serveEPMConn(b)
	_ = a.SetDeadline(time.Now().Add(3 * time.Second))

	// Bind (ein Kontext, NDR32)
	var e ndrEnc
	e.u16(4280)
	e.u16(4280)
	e.u32(0)
	e.u8(1)
	e.u8(0)
	e.u16(0)
	e.u16(0) // ctx id
	e.u8(1)
	e.u8(0)
	e.raw(make([]byte, 16)) // Interface-UUID
	e.u32(3)                // Version
	e.raw(ndrTransferUUID[:])
	e.u32(ndrTransferVers)
	bind := append(rpcCommonHdr(rpcPTypeBind, 7, 16+len(e.b)), e.b...)
	if _, err := a.Write(bind); err != nil {
		t.Fatal(err)
	}
	hdr := make([]byte, 16)
	if _, err := io.ReadFull(a, hdr); err != nil || hdr[2] != rpcPTypeBindAck {
		t.Fatalf("bind ack: %v %x", err, hdr)
	}
	io.CopyN(io.Discard, a, int64(binary.LittleEndian.Uint16(hdr[8:10]))-16)

	// ept_map: Antwort mit Status "nicht registriert"
	req := append(rpcCommonHdr(rpcPTypeRequest, 8, 16+8+4), make([]byte, 12)...)
	binary.LittleEndian.PutUint16(req[22:24], 3) // opnum
	if _, err := a.Write(req); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(a, hdr); err != nil || hdr[2] != rpcPTypeResponse {
		t.Fatalf("response: %v %x", err, hdr)
	}
	body := make([]byte, int(binary.LittleEndian.Uint16(hdr[8:10]))-16)
	io.ReadFull(a, body)
	if got := binary.LittleEndian.Uint32(body[len(body)-4:]); got != epmNotRegistered {
		t.Fatalf("status %#x", got)
	}
}

func TestEPMLimits(t *testing.T) {
	for i := 0; i < epmMaxPerIP; i++ {
		if !epmAcquire("203.0.113.9") {
			t.Fatalf("acquire %d refused", i)
		}
	}
	if epmAcquire("203.0.113.9") {
		t.Fatal("per-ip limit not enforced")
	}
	for i := 0; i < epmMaxPerIP; i++ {
		epmRelease("203.0.113.9")
	}
	if !epmAcquire("203.0.113.9") {
		t.Fatal("release did not free")
	}
	epmRelease("203.0.113.9")
}
