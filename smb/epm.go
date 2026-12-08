package smb

import (
	"encoding/binary"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// RPC-Endpunktzuordnung (epmapper, TCP 135), nur als Minimalstub.
//
// Windows fragt nach dem Anwaehlen eines Kontos im Berechtigungsdialog TCP 135 auf dem Server
// ab (Fallback fuer die Namensaufloesung). Ist der Port zu, wiederholt der Client jeden Versuch
// mehrfach im 0,5-s-Takt, das sind je Versuch mehrere Sekunden Wartezeit. Dieser Stub nimmt die
// Verbindung an, beantwortet Bind und ept_map sofort mit "nicht registriert" (0x16c9a0d6), der
// Client faellt dann ohne Verzoegerung auf die SMB-Pipes zurueck.

const epmNotRegistered = 0x16c9a0d6

// Grenzen (DoS): der Stub braucht nur wenige kurze PDUs je Verbindung.
const (
	epmMaxConns      = 64               // gleichzeitig, gesamt
	epmMaxPerIP      = 8                // gleichzeitig je Adresse
	epmMaxPDUs       = 8                // je Verbindung
	epmMaxFrag       = 4096             // Bytes je PDU
	epmConnTimeLimit = 10 * time.Second // gesamte Lebensdauer einer Verbindung
)

var epmLim struct {
	mu    sync.Mutex
	total int
	perIP map[string]int
}

func epmAcquire(ip string) bool {
	epmLim.mu.Lock()
	defer epmLim.mu.Unlock()
	if epmLim.perIP == nil {
		epmLim.perIP = map[string]int{}
	}
	if epmLim.total >= epmMaxConns || epmLim.perIP[ip] >= epmMaxPerIP {
		return false
	}
	epmLim.total++
	epmLim.perIP[ip]++
	return true
}

func epmRelease(ip string) {
	epmLim.mu.Lock()
	defer epmLim.mu.Unlock()
	epmLim.total--
	if epmLim.perIP[ip]--; epmLim.perIP[ip] <= 0 {
		delete(epmLim.perIP, ip)
	}
}

// startEPM: bindet :135 (abschaltbar mit CS_SMB_EPM=0); Fehler (Port belegt, kein Recht) sind nur
// ein Hinweis im Log, SMB laeuft unabhaengig davon.
func (s *Server) startEPM(smbAddr string) {
	if os.Getenv("CS_SMB_EPM") == "0" {
		return
	}
	if !strings.HasSuffix(smbAddr, ":445") {
		return // nur beim echten SMB-Port; Tests/Sonderports bleiben unberuehrt
	}
	host := strings.TrimSuffix(smbAddr, ":445")
	ln, err := net.Listen("tcp", host+":135")
	if err != nil {
		log.Printf("smb: epmapper (tcp 135) not started: %v", err)
		return
	}
	s.lmu.Lock()
	if s.closed {
		s.lmu.Unlock()
		ln.Close()
		return
	}
	s.epm = ln
	s.lmu.Unlock()
	log.Printf("smb: epmapper stub listening on %s:135", host)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			ip := hostOf(c.RemoteAddr().String())
			if !epmAcquire(ip) {
				c.Close()
				continue
			}
			go func() {
				defer epmRelease(ip)
				serveEPMConn(c)
			}()
		}
	}()
}

func serveEPMConn(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(epmConnTimeLimit))
	for n := 0; n < epmMaxPDUs; n++ {
		hdr := make([]byte, 16)
		if _, err := io.ReadFull(c, hdr); err != nil {
			return
		}
		fl := int(binary.LittleEndian.Uint16(hdr[8:10]))
		if hdr[0] != 5 || fl < 16 || fl > epmMaxFrag {
			return
		}
		pdu := make([]byte, fl)
		copy(pdu, hdr)
		if _, err := io.ReadFull(c, pdu[16:]); err != nil {
			return
		}
		h, ok := parseRPCHdr(pdu)
		if !ok {
			return
		}
		var resp []byte
		switch h.ptype {
		case rpcPTypeBind:
			resp = buildBindAck(pdu, h)
		case rpcPTypeRequest:
			// ept_map: entry_handle(20), num_towers=0, Array max/offset/actual, Status
			var e ndrEnc
			e.raw(make([]byte, 20))
			e.u32(0)
			e.u32(1)
			e.u32(0)
			e.u32(0)
			e.u32(epmNotRegistered)
			resp = rpcResponse(h.callID, 0, e.b)
		default:
			return
		}
		if resp == nil {
			return
		}
		if _, err := c.Write(resp); err != nil {
			return
		}
	}
}
