package smb

import (
	"encoding/binary"
	"testing"
)

func TestTuningParse(t *testing.T) {
	for v, want := range map[string]string{"": "auto", "auto": "auto", "default": "auto", "OSX": osMac, "macos": osMac,
		"linux": osLinux, "windows": osWindows, "off": "off"} {
		if x, ok := parseTuning(v); !ok || x.mode != want {
			t.Errorf("%q: %+v %v", v, x, ok)
		}
	}
	x, ok := parseTuning("linux, parallel=16,credits=512,maxio=1048576")
	if p := x.profileFor(osMac); !ok || x.mode != osLinux || p != (profile{16, 512, 1 << 20, true}) {
		t.Errorf("single values: %+v %v", p, ok)
	}
	for _, v := range []string{"mac", "parallel=0", "parallel=x", "credits=100000", "maxio=1", "maxio=999999999", "foo=1"} {
		x, ok := parseTuning(v)
		if p := x.profileFor(osUnknown); ok || x.mode != "auto" || p != stdProfile {
			t.Errorf("%q must count as auto and be reported: %+v %v", v, x, ok)
		}
	}
}

func TestTuningPerClient(t *testing.T) {
	old := profiles
	defer func() { profiles = old }()
	profiles = map[string]profile{osLinux: {4, 512, 1 << 20, true}, osWindows: {6, 300, 2 << 20, false}}
	linuxNeg := negMsg([]uint16{0x0311}, 1, make([]byte, 38), 0x100, make([]byte, 16))
	other := negMsg([]uint16{0x0311}, 1, make([]byte, 38))
	for _, x := range []struct {
		set  string
		neg  []byte
		want profile
	}{
		{"", linuxNeg, profiles[osLinux]},
		{"", other, stdProfile},
		{"windows", linuxNeg, profiles[osWindows]},
		{"windows", other, profiles[osWindows]},
		{"off", linuxNeg, stdProfile},
	} {
		t.Setenv("CS_SMB_TUNING", x.set)
		s := NewServer()
		c := newConn(s)
		resp := s.negotiate(c, x.neg, parsedHeader{})
		if c.prof() != x.want {
			t.Errorf("%q: %+v, want %+v", x.set, c.prof(), x.want)
		}
		if got := binary.LittleEndian.Uint32(resp[64+32:]); got != x.want.maxIO {
			t.Errorf("%q: MaxReadSize %d, want %d", x.set, got, x.want.maxIO)
		}
		ch := newConn(s) // additional channel: as the first connection
		ch.prim.Store(c)
		if ch.prof() != x.want {
			t.Errorf("%q: channel %+v", x.set, ch.prof())
		}
	}
}

// The credits of hashed replies (pre-authentication) must not depend on the profile
func TestCreditsOfHashedReplies(t *testing.T) {
	for cmd, want := range map[uint16]uint16{cmdNegotiate: creditMax, cmdSessionSetup: creditMax, cmdRead: 1024} {
		req, resp := header(cmd, 0, 1, 0, 0), header(cmd, 0, 1, 0, 0)
		binary.LittleEndian.PutUint16(req[14:], 5000)
		grantCredits(req, resp, 1024)
		if got := binary.LittleEndian.Uint16(resp[14:]); got != want {
			t.Errorf("command %d: %d credits, want %d", cmd, got, want)
		}
	}
}
