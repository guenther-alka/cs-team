package smb

import (
	"context"
	"encoding/binary"
	"os"
	"testing"
	"time"

	"cs-team/osacct"
)

// TestIOThroughput: Messwerkzeug (nur mit CS_BENCH=1): schreibt und liest 256 MiB in 1-MiB-Anfragen
// ueber Loopback und gibt MB/s aus. Mit -cpuprofile zeigt es, wo die CPU-Zeit je MiB bleibt.
func TestIOThroughput(t *testing.T) {
	if os.Getenv("CS_BENCH") == "" {
		t.Skip("CS_BENCH=1 setzen")
	}
	const user, password = "alice", "Secret1!"
	ntHashHex := osacct.NTHash(password)
	srv := NewServer()
	srv.ShareName = "share"
	srv.ShareRoot = t.TempDir()
	srv.NTHashOf = func(_ context.Context, name string) (string, bool) {
		if name != user {
			return "", false
		}
		return ntHashHex, true
	}
	c := dialTestServer(t, srv)
	c.conn.SetDeadline(time.Now().Add(180 * time.Second))
	negBody := make([]byte, 38)
	binary.LittleEndian.PutUint16(negBody[0:2], 36)
	binary.LittleEndian.PutUint16(negBody[2:4], 1)
	binary.LittleEndian.PutUint16(negBody[36:38], 0x0210)
	c.send(append(header(cmdNegotiate, 0, c.nextMsgID(), 0, 0), negBody...))
	resp := c.send(reqSessionSetup(c.nextMsgID(), 0, negTokenInitEmpty()))
	sid := respSessionID(resp)
	secLen := binary.LittleEndian.Uint16(resp[70:72])
	challengeMsg, _ := parseNegTokenResp(resp[72 : 72+int(secLen)])
	var ch [8]byte
	copy(ch[:], challengeMsg[24:32])
	authMsg := buildAuthenticate(user, "", ntlmv2Response(ntHashHex, ch, user, ""))
	resp = c.send(reqSessionSetup(c.nextMsgID(), sid, derTLV(0xa1, derTLV(0x30, derTLV(0xa2, derTLV(0x04, authMsg))))))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("login %#x", respStatus(resp))
	}
	resp = c.send(reqTreeConnect(c.nextMsgID(), sid, `\\127.0.0.1\share`))
	tid := respTreeID(resp)
	resp = c.send(reqCreate(c.nextMsgID(), tid, sid, "big.bin", 5, false))
	if respStatus(resp) != statusSuccess {
		t.Fatalf("create %#x", respStatus(resp))
	}
	var fid [16]byte
	copy(fid[:], resp[128:144])
	const chunk, total = 1 << 20, 256 << 20
	data := make([]byte, chunk)
	st := time.Now()
	for off := 0; off < total; off += chunk {
		if r := c.send(reqWrite(c.nextMsgID(), tid, sid, fid, uint64(off), data)); respStatus(r) != statusSuccess {
			t.Fatalf("write %#x", respStatus(r))
		}
	}
	w := time.Since(st)
	st = time.Now()
	for off := 0; off < total; off += chunk {
		if r := c.send(reqRead(c.nextMsgID(), tid, sid, fid, chunk, uint64(off))); respStatus(r) != statusSuccess {
			t.Fatalf("read %#x", respStatus(r))
		}
	}
	rd := time.Since(st)
	t.Logf("write %.0f MB/s, read %.0f MB/s (256 MiB, 1-MiB-Anfragen, Loopback, ein Client)",
		float64(total)/1e6/w.Seconds(), float64(total)/1e6/rd.Seconds())
}
