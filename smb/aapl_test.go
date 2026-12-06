package smb

import (
	"encoding/binary"
	"testing"
)

// TestAAPL: Server-Abfrage des Mac (server_caps + volume_caps + model) wird mit Unix-basiert, Gross/Klein,
// FULL_SYNC (nur Time Machine) und Modellname beantwortet und als Create-Context an die Antwort gehaengt.
func TestAAPL(t *testing.T) {
	req := make([]byte, 24)
	binary.LittleEndian.PutUint32(req[0:4], 1)
	binary.LittleEndian.PutUint64(req[8:16], 1|2|4)
	d := aaplData(req, "Xserve", true, true)
	if d == nil || binary.LittleEndian.Uint64(d[8:16]) != 7 {
		t.Fatalf("reply bitmap: % x", d)
	}
	if binary.LittleEndian.Uint64(d[16:24]) != aaplServerUnix || binary.LittleEndian.Uint64(d[24:32]) != aaplVolCaseSens|aaplVolFullSync {
		t.Fatalf("caps: % x", d[16:32])
	}
	if n := binary.LittleEndian.Uint32(d[36:40]); n != 12 || len(d) != 40+12 {
		t.Fatalf("model: len %d total %d", n, len(d))
	}
	if d := aaplData(req, "", false, false); binary.LittleEndian.Uint64(d[8:16]) != 3 || binary.LittleEndian.Uint64(d[24:32]) != 0 {
		t.Fatalf("no model / no fullsync: % x", d)
	}
	req[0] = 2 // anderer Befehl: nicht beantworten
	if aaplData(req, "Xserve", true, true) != nil {
		t.Fatal("unknown command answered")
	}
	body := withCreateCtx(make([]byte, createRespFixed), "AAPL", d)
	if binary.LittleEndian.Uint32(body[80:84]) != 152 || int(binary.LittleEndian.Uint32(body[84:88])) != len(body)-createRespFixed {
		t.Fatalf("ctx offset/len: %d %d", binary.LittleEndian.Uint32(body[80:84]), binary.LittleEndian.Uint32(body[84:88]))
	}
	// Request mit Context "AAPL" -> createCtx findet ihn, anderer Name nicht, kaputte Laengen crashen nicht
	msg := make([]byte, 64+56)
	ctx := make([]byte, 24)
	binary.LittleEndian.PutUint16(ctx[4:6], 16)
	binary.LittleEndian.PutUint16(ctx[6:8], 4)
	binary.LittleEndian.PutUint16(ctx[10:12], 24)
	binary.LittleEndian.PutUint32(ctx[12:16], 4)
	copy(ctx[16:], "AAPL")
	ctx = append(ctx, 9, 8, 7, 6)
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset:], uint32(len(msg)))
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset+4:], uint32(len(ctx)))
	msg = append(msg, ctx...)
	if got, ok := createCtx(msg, "AAPL"); !ok || len(got) != 4 || got[0] != 9 {
		t.Fatalf("createCtx: %v % x", ok, got)
	}
	if _, ok := createCtx(msg, "MxAc"); ok {
		t.Fatal("wrong name found")
	}
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset+4:], 1<<30)
	if _, ok := createCtx(msg, "AAPL"); ok {
		t.Fatal("oversized context accepted")
	}
}

// TestTMFileCtxs: Time-Machine-Probe (RqLs RW + DH2Q) bekommt Lease und Durable Handle v2, Verzeichnisse nichts.
func TestTMFileCtxs(t *testing.T) {
	rq := make([]byte, 52)
	copy(rq[0:16], "0123456789abcdef")
	binary.LittleEndian.PutUint32(rq[16:20], 3) // RW
	dh := make([]byte, 32)
	chain := withCreateCtxs(make([]byte, createRespFixed), []ctxOut{{"DH2Q", dh}, {"RqLs", rq}})[createRespFixed:]
	msg := make([]byte, 64+56)
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset:], uint32(len(msg)))
	binary.LittleEndian.PutUint32(msg[64+createCtxOffset+4:], uint32(len(chain)))
	msg = append(msg, chain...)
	ctxs, lease := tmFileCtxs(msg, make([]byte, createRespFixed), nil)
	if !lease || len(ctxs) != 2 || ctxs[0].name != "RqLs" || ctxs[1].name != "DH2Q" || len(ctxs[1].data) != 8 {
		t.Fatalf("grant: %v %+v", lease, ctxs)
	}
	if binary.LittleEndian.Uint32(ctxs[0].data[16:20]) != 3 || string(ctxs[0].data[0:16]) != "0123456789abcdef" {
		t.Fatalf("lease reply: % x", ctxs[0].data)
	}
	if binary.LittleEndian.Uint32(ctxs[1].data[0:4]) != durableMs {
		t.Fatalf("durable timeout: % x", ctxs[1].data)
	}
	dir := make([]byte, createRespFixed)
	dir[56] = 0x10
	if c, l := tmFileCtxs(msg, dir, nil); len(c) != 0 || l {
		t.Fatal("directory got a lease")
	}
	body := withCreateCtxs(make([]byte, createRespFixed), ctxs)
	if n := binary.LittleEndian.Uint32(body[createRespFixed : createRespFixed+4]); n%8 != 0 || n == 0 {
		t.Fatalf("chain next %d", n)
	}
}
