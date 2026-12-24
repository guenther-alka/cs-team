package smb

// multichannel.go (0.84.0): SMB Multichannel (MS-SMB2 3.3.5.5.2 Binding, 2.2.32.5 NETWORK_INTERFACE_INFO).
//
// Eine Sitzung darf ueber mehrere TCP-Verbindungen ("Kanaele") laufen. Der Zustand (Sitzungen, Baeume, offene
// Handles) liegt bei der Verbindung, ueber die die Sitzung angemeldet wurde (Zustandstraeger, conn.own()); jede
// weitere Verbindung bindet sich per SESSION_SETUP mit Flag BINDING an die Sitzung und verweist danach auf den
// Zustandstraeger (conn.prim). Je Kanal gibt es einen eigenen Signierschluessel (Preauth-Hash der Kanal-Verbindung),
// Verschluesselung bleibt Sache der Sitzung. Der Zustandstraeger lebt, solange mindestens ein Kanal offen ist
// (conn.grp); erst der letzte Kanal schliesst die Handles (closeAll).
//
// Grenzen: eine gebundene Sitzung je Kanal-Verbindung, keine neue eigene Sitzung auf einer Kanal-Verbindung,
// Leases/Durable Handles melden sich ueber die Verbindung, die das Handle geoeffnet hat.
// Abschalten: CS_SMB_MULTICHANNEL=0.

import (
	"encoding/binary"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
)

const (
	capMultiChannel uint32 = 0x08 // SMB2_GLOBAL_CAP_MULTI_CHANNEL

	sessFlagBinding byte = 0x01 // SMB2_SESSION_FLAG_BINDING (Request.Flags)

	statusUserSessionDeleted uint32 = 0xC0000203
	statusRequestNotAccepted uint32 = 0xC00000D0

	fsctlQueryNetworkInterfaceInfo uint32 = 0x001401FC
)

func multichannelOff() bool { return os.Getenv("CS_SMB_MULTICHANNEL") == "0" }

// own: Zustandstraeger dieser Verbindung (bei einer Kanal-Verbindung der Erstanmelder, sonst sie selbst)
func (c *conn) own() *conn {
	if p := c.prim.Load(); p != nil {
		return p
	}
	return c
}

// isBound: ist die Sitzung an diesen Kanal gebunden?
func (c *conn) isBound(id uint64) bool {
	c.chmu.Lock()
	defer c.chmu.Unlock()
	_, ok := c.chanKeys[id]
	return ok
}

// getSess: Sitzung id (mit gehaltenem own().mu); eine Kanal-Verbindung sieht nur die Sitzungen, an die sie gebunden ist
func (c *conn) getSess(id uint64) (*session, bool) {
	o := c.own()
	s, ok := o.sessions[id]
	if !ok {
		return nil, false
	}
	if o != c && !c.isBound(id) {
		return nil, false
	}
	return s, true
}

// chRegister/chLookup/chUnreg: serverweite Liste der bindbaren Sitzungen (Sitzungs-Nr. -> Zustandstraeger)
func (s *Server) chRegister(id uint64, p *conn) {
	s.chMu.Lock()
	if s.chReg == nil {
		s.chReg = map[uint64]*conn{}
	}
	s.chReg[id] = p
	s.chMu.Unlock()
}

func (s *Server) chLookup(id uint64) *conn {
	s.chMu.Lock()
	defer s.chMu.Unlock()
	return s.chReg[id]
}

func (s *Server) chUnreg(id uint64) {
	s.chMu.Lock()
	delete(s.chReg, id)
	s.chMu.Unlock()
}

// chUnregConn: alle Sitzungen eines Zustandstraegers austragen (letzter Kanal weg)
func (s *Server) chUnregConn(p *conn) {
	s.chMu.Lock()
	for id, c := range s.chReg {
		if c == p {
			delete(s.chReg, id)
		}
	}
	s.chMu.Unlock()
}

// bindCheck: darf diese Verbindung die Sitzung sid binden? Liefert den Zustandstraeger oder einen Fehlerstatus.
func (c *conn) bindCheck(sid uint64) (*conn, uint32) {
	if !c.s.Multichannel {
		return nil, statusNotSupported
	}
	c.mu.Lock()
	dialect, cph, n := c.dialect, c.cipher, len(c.sessions)
	c.mu.Unlock()
	if dialect != dialect311 || c.prim.Load() != nil || n > 0 {
		return nil, statusRequestNotAccepted
	}
	p := c.s.chLookup(sid)
	if p == nil {
		return nil, statusUserSessionDeleted
	}
	if p == c {
		return nil, statusRequestNotAccepted
	}
	p.mu.Lock()
	ps := p.sessions[sid]
	pd, pc := p.dialect, p.cipher
	p.mu.Unlock()
	if ps == nil || !ps.authenticated {
		return nil, statusUserSessionDeleted
	}
	if pd != dialect || pc != cph {
		return nil, statusRequestNotAccepted
	}
	return p, 0
}

// finishBind: die Anmeldung der Kanal-Verbindung (Zwischensitzung sc in c.sessions) ist durch. Pruefen, dass derselbe
// Benutzer anmeldet und die Anfrage mit dem Sitzungsschluessel signiert ist, dann den Kanal an p binden. Der
// Kanalschluessel ist KDF(Sitzungsschluessel, "SMBSigningKey", Preauth-Hash dieser Verbindung nach der letzten Anfrage).
func (c *conn) finishBind(msg, resp []byte, h parsedHeader, sc *session, p *conn, base, pre [64]byte) []byte {
	drop := func(st uint32) []byte {
		if trace {
			log.Printf("smb trace: channel bind of session 0x%x refused (status 0x%08x)", h.sessionID, st)
		}
		c.mu.Lock()
		delete(c.sessions, h.sessionID)
		c.mu.Unlock()
		return fail(cmdSessionSetup, st, h)
	}
	p.mu.Lock()
	orig := p.sessions[h.sessionID]
	p.mu.Unlock()
	if orig == nil || !orig.authenticated {
		return drop(statusUserSessionDeleted)
	}
	if !strings.EqualFold(orig.user, sc.user) {
		return drop(statusAccessDenied)
	}
	// Die Bindungs-Anfrage selbst ist mit dem Schluessel der bestehenden Sitzung signiert (MS-SMB2 3.2.4.1.1; der
	// Kanalschluessel gilt erst nach dem Erfolg), die Antwort mit dem neuen Kanalschluessel.
	if binary.LittleEndian.Uint32(msg[16:20])&flagsSigned == 0 || len(orig.signingKey) != 16 || !c.verifyIn(msg, orig.signingKey) {
		if trace {
			log.Printf("smb trace: channel bind: request not signed with the session key (signed flag %v)", binary.LittleEndian.Uint32(msg[16:20])&flagsSigned != 0)
		}
		return drop(statusAccessDenied)
	}
	// Kanalschluessel: aus dem Sitzungsschluessel der NEUEN Authentifizierung dieser Verbindung (so rechnen Linux-cifs und Windows;
	// mit dem Schluessel der Erstsitzung stimmen die Signaturen der Kanal-Anfragen nicht - live mit cifs.ko geprueft)
	key := signingKey311(sc.sessionKey, pre)
	for { // Zustandstraeger noch am Leben?
		g := p.grp.Load()
		if g <= 0 {
			return drop(statusUserSessionDeleted)
		}
		if p.grp.CompareAndSwap(g, g+1) {
			break
		}
	}
	c.chmu.Lock()
	c.chanKeys = map[uint64][]byte{h.sessionID: key}
	c.chmu.Unlock()
	c.mu.Lock()
	delete(c.sessions, h.sessionID)
	c.mu.Unlock()
	c.prim.Store(p)
	if orig.enc != nil && len(resp) >= 68 {
		f := binary.LittleEndian.Uint16(resp[66:68])
		binary.LittleEndian.PutUint16(resp[66:68], f|sessFlagEncrypt)
	}
	if trace {
		log.Printf("smb trace: session 0x%x user=%q: channel bound (connection %d, %d channels)", h.sessionID, orig.user, c.id, p.grp.Load())
	}
	return resp
}

// handleQueryNetIf: FSCTL_QUERY_NETWORK_INTERFACE_INFO (MS-SMB2 2.2.32.5): die Adressen dieses Servers
func (c *conn) handleQueryNetIf(b []byte, h parsedHeader) []byte {
	if !c.s.Multichannel {
		return nil
	}
	capable := c.s.RDMACapable
	if capable != nil && !c.rdmaFaster() {
		capable = nil // direct.go: the client stays with TCP
		log.Printf("smb: %s: SMB Direct not offered, normal SMB is faster with signing or encryption", c.ip)
	}
	out := netInterfaceInfo(capable)
	var fid [16]byte
	copy(fid[:], b[8:24])
	if c.nc != nil {
		log.Printf("smb: %s asked for the network interfaces: %s", c.nc.RemoteAddr(), describeInterfaces(out))
	}
	if len(out) == 0 {
		return fail(cmdIoctl, statusNotSupported, h)
	}
	if max := int(binary.LittleEndian.Uint32(b[44:48])); len(out) > max {
		return fail(cmdIoctl, statusBufferTooSmall, h)
	}
	return append(header(cmdIoctl, statusSuccess, h.messageID, h.treeID, h.sessionID), ioctlBody(fsctlQueryNetworkInterfaceInfo, fid, out)...)
}

// netInterfaceInfo: Liste der NETWORK_INTERFACE_INFO-Eintraege (je 152 Byte), eine je Adresse einer aktiven,
// nicht lokalen Schnittstelle (IPv4 und globale IPv6; Link-Local bleibt aussen vor)
func netInterfaceInfo(rdma func(net.IP) bool) []byte {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []byte
	for _, in := range ifs {
		if in.Flags&net.FlagUp == 0 || in.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := in.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			e := make([]byte, 152)
			binary.LittleEndian.PutUint32(e[4:8], uint32(in.Index))
			caps := uint32(0x1) // RSS_CAPABLE: der Client darf mehrere Verbindungen je Schnittstelle oeffnen
			if rdma != nil && rdma(ipn.IP) && !ipn.IP.IsLinkLocalUnicast() {
				caps |= 0x2 // RDMA_CAPABLE
			}
			binary.LittleEndian.PutUint32(e[8:12], caps)
			binary.LittleEndian.PutUint64(e[16:24], linkSpeed(in.Name))
			if v4 := ipn.IP.To4(); v4 != nil {
				if v4.IsLinkLocalUnicast() {
					continue
				}
				binary.LittleEndian.PutUint16(e[24:26], 0x0002) // AF_INET
				copy(e[28:32], v4)
			} else if v6 := ipn.IP.To16(); v6 != nil && v6.IsGlobalUnicast() {
				binary.LittleEndian.PutUint16(e[24:26], 0x0017) // AF_INET6
				copy(e[32:48], v6)
			} else {
				continue
			}
			out = append(out, e...)
		}
	}
	for off := 0; off < len(out); off += 152 { // Next: Abstand zum naechsten Eintrag, 0 beim letzten
		if off+152 < len(out) {
			binary.LittleEndian.PutUint32(out[off:off+4], 152)
		}
	}
	return out
}

// linkSpeed: Bit/s einer Schnittstelle (Linux /sys/class/net/<name>/speed in Mbit/s), sonst 1 Gbit/s
func linkSpeed(name string) uint64 {
	if b, err := os.ReadFile("/sys/class/net/" + name + "/speed"); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && v > 0 {
			return uint64(v) * 1000 * 1000
		}
	}
	return 1000 * 1000 * 1000
}

// describeInterfaces: the addresses of a NETWORK_INTERFACE_INFO list, for the log
func describeInterfaces(b []byte) string {
	var l []string
	for off := 0; off+152 <= len(b); off += 152 {
		e := b[off : off+152]
		ip := net.IP(e[32:48])
		if binary.LittleEndian.Uint16(e[24:26]) == 0x0002 {
			ip = net.IP(e[28:32])
		}
		s := ip.String()
		if binary.LittleEndian.Uint32(e[8:12])&0x2 != 0 {
			s += " (RDMA)"
		}
		l = append(l, s)
	}
	return strings.Join(l, ", ")
}