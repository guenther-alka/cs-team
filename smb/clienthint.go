package smb

// clienthint.go (0.88.1): guess the operating system of an SMB client from what it sends anyway (NEGOTIATE, NTLMSSP
// version, AAPL create context). Shown in the log and in the live view. A client can send anything here: the result is
// a hint for display and tuning only and must never decide on rights, signing, encryption or correctness.
// Signs measured on 2026-12-27 with macOS 12.7, Windows 11, Linux 6.14 and smbclient. Unknown = standard values (tuning.go). CS_SMB_TUNING=off switches the detection off.

import (
	"encoding/binary"
	"fmt"
	"log"
	"strings"
	"sync"
)

const (
	osUnknown = ""
	osWindows = "Windows"
	osLinux   = "Linux"
	osMac     = "macOS"
	osSamba   = "Samba"

	ctxNetname = 0x0005 // SMB2_NETNAME_NEGOTIATE_CONTEXT_ID
	ctxPosix   = 0x0100 // SMB2_POSIX_EXTENSIONS_AVAILABLE

	ntlmFlagVersion = 0x02000000

	hintMaxList = 16 // dialects, contexts and algorithms kept per client
)

// clientHint: what a connection has shown so far
type clientHint struct {
	mu       sync.Mutex
	smb1     bool // began with an SMB1 multi-protocol NEGOTIATE
	neg      bool
	dialects []uint16
	ctxs     []uint16 // NEGOTIATE contexts in the order sent
	comp     []uint16 // compression algorithms
	caps     uint32
	hasVer   bool
	major    byte // NTLMSSP version: Windows version, Linux kernel version, Samba 6.1.0
	minor    byte
	build    uint16
	aapl     bool
	logged   string // last system written to the log
	logUser  bool   // a logon was logged
}

func (c *conn) hintOff() bool { return c.s == nil || c.s.tuningNow().mode == "off" }

// noteSMB1: the connection began with the SMB1 multi-protocol NEGOTIATE
func (c *conn) noteSMB1() {
	c.hint.mu.Lock()
	c.hint.smb1 = true
	c.hint.mu.Unlock()
}

// noteNegotiate: dialects, capabilities and contexts of the NEGOTIATE request
func (c *conn) noteNegotiate(msg []byte) {
	if len(msg) < 64+36 || c.hintOff() {
		return
	}
	le := binary.LittleEndian
	b := msg[64:]
	h := &c.hint
	h.mu.Lock()
	defer h.mu.Unlock()
	defer c.retune()
	h.neg, h.dialects, h.ctxs, h.comp = true, nil, nil, nil
	h.caps = le.Uint32(b[8:])
	has311 := false
	for i := 0; i < int(le.Uint16(b[2:])) && i < hintMaxList && 36+2*i+2 <= len(b); i++ {
		d := le.Uint16(b[36+2*i:])
		h.dialects = append(h.dialects, d)
		has311 = has311 || d == dialect311
	}
	if !has311 { // the context fields are only valid with 3.1.1
		return
	}
	off := int(le.Uint32(b[28:]))
	for i := 0; i < int(le.Uint16(b[32:])) && i < hintMaxList && off >= 64 && off+8 <= len(msg); i++ {
		h.ctxs = append(h.ctxs, le.Uint16(msg[off:]))
		off += (8 + int(le.Uint16(msg[off+2:])) + 7) &^ 7
	}
	if algs, ok := clientCompression(msg); ok {
		h.comp = algs[:min(len(algs), hintMaxList)]
	}
}

// noteNTLM: version field of an NTLMSSP NEGOTIATE (type 1) or AUTHENTICATE (type 3) message
func (c *conn) noteNTLM(tok []byte) {
	if len(tok) < 12 || string(tok[:8]) != ntlmSig || c.hintOff() {
		return
	}
	le := binary.LittleEndian
	flags, at := 0, 0
	switch le.Uint32(tok[8:]) {
	case 1:
		flags, at = 12, 32
	case 3:
		flags, at = 60, 64
	default:
		return
	}
	if len(tok) < at+8 || le.Uint32(tok[flags:])&ntlmFlagVersion == 0 || tok[at] == 0 {
		return
	}
	h := &c.hint
	h.mu.Lock()
	h.hasVer, h.major, h.minor, h.build = true, tok[at], tok[at+1], le.Uint16(tok[at+2:])
	c.retune()
	h.mu.Unlock()
}

// noteAAPL: the client sent the Apple create context. It arrives after the logon, so the log line may be corrected.
func (c *conn) noteAAPL() {
	if c.hintOff() {
		return
	}
	h := &c.own().hint
	h.mu.Lock()
	first := !h.aapl
	h.aapl = true
	c.own().retune()
	h.mu.Unlock()
	if first {
		c.own().logClient("")
	}
}

func hasU16(l []uint16, v uint16) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// system: the guess and the version if the client names one. Order: the surest sign first. Caller holds h.mu.
func (h *clientHint) system() (name, version string) {
	ver := fmt.Sprintf("%d.%d.%d", h.major, h.minor, h.build)
	samba := h.hasVer && h.major == 6 && h.minor == 1 && h.build == 0 // libsmbclient: smbclient, GNOME, KDE
	switch {
	case h.aapl:
		return osMac, ""
	case samba:
		return osSamba, ""
	case hasU16(h.ctxs, ctxPosix): // kernel client; its NTLMSSP version is the kernel version
		if h.hasVer && h.major < 10 {
			return osLinux, ver
		}
		return osLinux, ""
	case h.macNegotiate():
		return osMac, ""
	case h.hasVer && h.build >= 2600 && (h.major == 10 && h.minor == 0 || h.major == 6 && h.minor <= 3):
		return osWindows, ver
	case h.hasVer && h.major >= 3 && h.major < 10 && h.build < 1000: // mounted with a dialect below 3.1.1
		return osLinux, ver
	}
	return osUnknown, ""
}

// macNegotiate: Apple's client sends the five dialects, the server name as the last context and "none" as its only
// compression algorithm. Its NTLMSSP version is 6.1.7600 as of Windows 7, which does not know SMB 3.1.1.
func (h *clientHint) macNegotiate() bool {
	n := len(h.ctxs)
	if len(h.dialects) != 5 || n == 0 || h.ctxs[n-1] != ctxNetname {
		return false
	}
	return len(h.comp) == 1 && h.comp[0] == 0 || h.hasVer && h.major == 6 && h.minor == 1
}

// fingerprint: the raw signs in one line (log, tooltip of the live view); numbers only, nothing a client could inject
func (h *clientHint) fingerprint() string {
	hex := func(l []uint16) string {
		s := make([]string, len(l))
		for i, v := range l {
			s[i] = fmt.Sprintf("%x", v)
		}
		return strings.Join(s, ",")
	}
	ntlm := "-"
	if h.hasVer {
		ntlm = fmt.Sprintf("%d.%d.%d", h.major, h.minor, h.build)
	}
	return fmt.Sprintf("dialects=%s contexts=%s compression=%s caps=%x ntlm=%s smb1=%v aapl=%v",
		hex(h.dialects), hex(h.ctxs), hex(h.comp), h.caps, ntlm, h.smb1, h.aapl)
}

// clientName: system and version for the live view, empty if unknown; info = the raw signs. Channel connections
// (multichannel) show what the first connection of the client has sent.
func (c *conn) clientName() (name, info string) {
	h := &c.own().hint
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.neg {
		return "", ""
	}
	n, v := h.system()
	return strings.TrimSpace(n + " " + v), h.fingerprint()
}

// logClient: one line per connection at the first logon, a second one only if AAPL changes the result
// (user empty = called by noteAAPL)
func (c *conn) logClient(user string) {
	h := &c.hint
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.neg || user != "" && h.logUser || user == "" && !h.logUser {
		return
	}
	n, v := h.system()
	if user == "" && n == h.logged {
		return
	}
	h.logUser, h.logged = true, n
	if n == osUnknown {
		n = "unknown"
	}
	log.Printf("smb: client %s: %s (%s)", c.ip, strings.TrimSpace(n+" "+v), h.fingerprint())
}
