package smb

import (
	"encoding/binary"
	"strings"
	"testing"
)

// negMsg: NEGOTIATE request with these dialects and contexts (type, data)
func negMsg(dialects []uint16, ctxs ...any) []byte {
	le := binary.LittleEndian
	b := make([]byte, 36+2*len(dialects))
	le.PutUint16(b[0:], 36)
	le.PutUint16(b[2:], uint16(len(dialects)))
	for i, d := range dialects {
		le.PutUint16(b[36+2*i:], d)
	}
	for len(b)%8 != 0 {
		b = append(b, 0)
	}
	if len(ctxs) > 0 {
		le.PutUint32(b[28:], uint32(64+len(b)))
		le.PutUint16(b[32:], uint16(len(ctxs)/2))
	}
	for i := 0; i < len(ctxs); i += 2 {
		d := ctxs[i+1].([]byte)
		h := make([]byte, 8)
		le.PutUint16(h, uint16(ctxs[i].(int)))
		le.PutUint16(h[2:], uint16(len(d)))
		b = append(append(b, h...), d...)
		for len(b)%8 != 0 {
			b = append(b, 0)
		}
	}
	return append(header(cmdNegotiate, 0, 0, 0, 0), b...)
}

// ntlmMsg: NTLMSSP message of this type with a version field
func ntlmMsg(typ uint32, major, minor byte, build uint16) []byte {
	b := make([]byte, 72)
	copy(b, ntlmSig)
	le := binary.LittleEndian
	le.PutUint32(b[8:], typ)
	fl, at := 12, 32
	if typ == 3 {
		fl, at = 60, 64
	}
	le.PutUint32(b[fl:], ntlmFlagVersion)
	b[at], b[at+1] = major, minor
	le.PutUint16(b[at+2:], build)
	return b
}

func TestClientHint(t *testing.T) {
	all := []uint16{0x0202, 0x0210, 0x0300, 0x0302, 0x0311}
	pre, enc, sig, name := make([]byte, 38), make([]byte, 6), make([]byte, 6), []byte("s\x00")
	noComp := []byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0} // Apple: one algorithm, NONE
	posix := make([]byte, 16)
	linuxNeg := negMsg(all[1:], 1, pre, 2, enc, 5, name, 0x100, posix)
	macNeg := negMsg(all, 1, pre, 2, enc, 3, noComp, 8, sig, 5, name)
	comp := []byte{5, 0, 0, 0, 1, 0, 0, 0, 4, 0, 2, 0, 3, 0, 1, 0, 5, 0}
	winNeg := negMsg(all, 1, pre, 2, enc, 3, comp, 8, sig, 5, name, 7, make([]byte, 12)) // Windows 11 as measured
	win10Neg := negMsg(all, 1, pre, 2, enc, 3, comp, 5, name)
	for _, x := range []struct {
		what string
		neg  []byte
		ntlm []byte
		aapl bool
		want string
	}{
		{"linux", linuxNeg, ntlmMsg(1, 6, 12, 48), false, "Linux 6.12.48"},
		{"linux 6.1 is not Windows 7", linuxNeg, ntlmMsg(3, 6, 1, 119), false, "Linux 6.1.119"},
		{"linux without version", linuxNeg, nil, false, "Linux"},
		{"linux vers=3.0", negMsg([]uint16{0x0300}), ntlmMsg(1, 6, 1, 119), false, "Linux 6.1.119"},
		{"mac before AAPL", macNeg, nil, false, "macOS"},
		{"mac 12 as measured", negMsg(all, 1, pre, 2, enc, 3, noComp, 5, name), ntlmMsg(1, 6, 1, 7600), false, "macOS"},
		{"mac by AAPL only", negMsg([]uint16{0x0311}, 1, pre), nil, true, "macOS"},
		{"windows 11", winNeg, ntlmMsg(1, 10, 0, 26100), false, "Windows 10.0.26100"},
		{"windows, name last", win10Neg, ntlmMsg(1, 10, 0, 19045), false, "Windows 10.0.19045"},
		{"windows 7", negMsg(all[:2]), ntlmMsg(3, 6, 1, 7601), false, "Windows 6.1.7601"},
		{"samba", linuxNeg, ntlmMsg(1, 6, 1, 0), false, "Samba"},
		{"unknown", winNeg, nil, false, ""},
	} {
		c := newConn(NewServer())
		c.noteNegotiate(x.neg)
		c.noteNTLM(x.ntlm)
		if x.aapl {
			c.noteAAPL()
		}
		if got, info := c.clientName(); got != x.want {
			t.Errorf("%s: %q, want %q (%s)", x.what, got, x.want, info)
		}
	}

	// a channel connection shows the client of the first connection
	p, ch := newConn(NewServer()), newConn(NewServer())
	p.noteNegotiate(linuxNeg)
	ch.noteNegotiate(negMsg([]uint16{0x0311}, 1, pre))
	ch.prim.Store(p)
	if got, _ := ch.clientName(); got != "Linux" {
		t.Errorf("channel: %q", got)
	}

	// switched off: nothing is recorded
	t.Setenv("CS_SMB_TUNING", "off")
	c := newConn(NewServer())
	c.noteNegotiate(linuxNeg)
	c.noteNTLM(ntlmMsg(1, 10, 0, 26100))
	c.noteAAPL()
	if got, info := c.clientName(); got != "" || info != "" {
		t.Errorf("off: %q %q", got, info)
	}
}

// Truncated and nonsensical messages must neither panic nor grow the lists
func TestClientHintBroken(t *testing.T) {
	good := negMsg([]uint16{0x0210, 0x0311}, 1, make([]byte, 38), 3, []byte{0xFF, 0xFF, 0, 0, 0, 0, 0, 0, 2, 0}, 5, []byte("s\x00"))
	c := newConn(NewServer())
	for n := range good {
		c.noteNegotiate(good[:n])
	}
	for at := 64; at < len(good); at++ {
		m := append([]byte{}, good...)
		m[at] = 0xFF
		c.noteNegotiate(m)
		c.clientName()
	}
	if len(c.hint.dialects) > hintMaxList || len(c.hint.ctxs) > hintMaxList || len(c.hint.comp) > hintMaxList {
		t.Fatal("list too long")
	}
	tok := ntlmMsg(3, 10, 0, 26100)
	for n := range tok {
		c.noteNTLM(tok[:n])
	}
	if c.hint.hasVer {
		t.Fatal("version from a truncated message")
	}
	if _, info := c.clientName(); strings.ContainsAny(info, "\r\n") {
		t.Fatal("line break in the log line")
	}
}
