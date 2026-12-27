package smb

import (
	"encoding/binary"
	"testing"
)

// TestGrantCreditsCharge: Antwort gibt mindestens die CreditCharge der Anfrage zurueck (sonst
// verhungert der Client nach einem grossen Read/Write) und nie mehr als creditMax.
func TestGrantCreditsCharge(t *testing.T) {
	mk := func(charge, request uint16) []byte {
		b := make([]byte, 64)
		b[0] = 0xFE
		binary.LittleEndian.PutUint16(b[6:8], charge)
		binary.LittleEndian.PutUint16(b[14:16], request)
		return b
	}
	for _, c := range []struct{ charge, req, want uint16 }{
		{0, 0, 1},
		{1, 10, 10},
		{128, 1, 128},
		{0, 1000, creditMax},
		{1000, 1, creditMax},
	} {
		resp := make([]byte, 64)
		resp[0] = 0xFE
		grantCredits(mk(c.charge, c.req), resp, creditMax)
		if got := binary.LittleEndian.Uint16(resp[14:16]); got != c.want {
			t.Errorf("charge=%d req=%d: got %d want %d", c.charge, c.req, got, c.want)
		}
	}
}

// TestNegotiateLargeMTU: Negotiate meldet LARGE_MTU und maxIO als Read/Write/Transact-Grenze.
func TestNegotiateLargeMTU(t *testing.T) {
	b := negotiateBody([16]byte{})
	if binary.LittleEndian.Uint32(b[24:28])&capLargeMTU == 0 {
		t.Fatal("LARGE_MTU fehlt")
	}
	for _, off := range []int{28, 32, 36} {
		if v := binary.LittleEndian.Uint32(b[off : off+4]); v != maxIO {
			t.Errorf("offset %d: %d != maxIO", off, v)
		}
	}
	if maxFrame > 0x00FFFFFF {
		t.Fatal("maxFrame passt nicht in das 24-Bit-Laengenfeld")
	}
}
