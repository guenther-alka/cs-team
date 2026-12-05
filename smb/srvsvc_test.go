package smb

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSrvsvc(t *testing.T) {
	shares := []shareEntry{{name: "share", typ: stypeDisk}, {name: "IPC$", remark: "Remote IPC", typ: stypeIPC | stypeSpecial}}
	u32 := func(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
	last := func(b []byte) uint32 { return u32(b, len(b)-4) }

	// NetrShareEnum Stufe 1: ServerName (\\X), Level 1, switch 1, Container {0, NULL}, PrefMax, ResumeHandle -> 0
	var e ndrEnc
	e.u32(0x20000)
	e.wstr(`\\X`)
	e.u32(1)
	e.u32(1)
	e.u32(0x20004)
	e.u32(0)
	e.u32(0)
	e.u32(0xffffffff)
	e.u32(0x20008)
	e.u32(0)
	out, ok := srvsvcCall(shares, "OMNIOS", srvsOpShareEnum, e.b)
	if !ok || last(out) != 0 || u32(out, 0) != 1 || u32(out, 12) != 2 {
		t.Fatalf("ShareEnum: ok=%v out=% x", ok, out)
	}
	if !bytes.Contains(out, append(utf16le("share"), 0, 0)) || u32(out, len(out)-12) == 0 { // ResumeHandle-Zeiger gesetzt
		t.Fatalf("ShareEnum ohne Name/ResumeHandle: % x", out)
	}

	// NetrShareGetInfo Stufe 1 fuer "SHARE" (Gross/Klein egal) und unbekannte Freigabe
	gi := func(name string, level uint32) []byte {
		var e ndrEnc
		e.u32(0)
		e.wstr(name)
		e.u32(level)
		out, ok := srvsvcCall(shares, "OMNIOS", srvsOpShareGetInfo, e.b)
		if !ok {
			t.Fatalf("GetInfo %s: nicht ok", name)
		}
		return out
	}
	if out := gi("SHARE", 1); last(out) != 0 || !bytes.Contains(out, utf16le("share")) {
		t.Fatalf("GetInfo share: % x", out)
	}
	if out := gi("nix", 1); last(out) != errNetNameNotFound {
		t.Fatalf("GetInfo nix: % x", out)
	}
	if out := gi("share", 2); last(out) != errInvalidLevel {
		t.Fatalf("GetInfo Stufe 2: % x", out)
	}

	// NetrServerGetInfo 101
	e = ndrEnc{}
	e.u32(0)
	e.u32(101)
	out, ok = srvsvcCall(shares, "OMNIOS", srvsOpServerGetInfo, e.b)
	if !ok || last(out) != 0 || !bytes.Contains(out, utf16le("OMNIOS")) {
		t.Fatalf("ServerGetInfo: % x", out)
	}
	if _, ok := srvsvcCall(shares, "OMNIOS", 99, e.b); ok {
		t.Fatal("unbekannter Opnum muss Fault ergeben")
	}
}
