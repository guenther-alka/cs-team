package smb

import (
	"encoding/binary"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// NetBIOS-Namensdienst (UDP 137), nur Antworten auf Namensabfragen fuer den eigenen Rechnernamen.
//
// Windows sucht den Servernamen vor der Verbindung per mDNS und NetBIOS-Broadcast und wartet
// dabei mehrere Sekunden auf eine Antwort, wenn der Name nicht ueber DNS aufgeloest wird. Die
// sofortige Antwort ersetzt dieses Warten (wie nmbd/ein echter SMB-Server). Abschaltbar mit
// CS_SMB_NBNS=0; Fehler beim Binden (Port belegt) sind nur ein Hinweis im Log.

func (s *Server) startNBNS(smbAddr string) {
	if os.Getenv("CS_SMB_NBNS") == "0" || !strings.HasSuffix(smbAddr, ":445") {
		return
	}
	host := strings.TrimSuffix(smbAddr, ":445")
	pc, err := net.ListenPacket("udp4", host+":137")
	if err != nil {
		log.Printf("smb: netbios name service (udp 137) not started: %v", err)
		return
	}
	s.lmu.Lock()
	if s.closed {
		s.lmu.Unlock()
		pc.Close()
		return
	}
	s.nbns = pc
	s.lmu.Unlock()
	log.Printf("smb: netbios name responder listening on %s:137", host)
	go func() {
		buf := make([]byte, 1024)
		for {
			n, ra, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if !nbnsAllow(ra) {
				continue
			}
			if resp := nbnsAnswer(buf[:n], localIPFor(ra)); resp != nil {
				_, _ = pc.WriteTo(resp, ra)
			}
		}
	}()
}

// localIPFor: eigene Adresse, ueber die ra erreicht wird (4 Byte), nil wenn unbekannt.
func localIPFor(ra net.Addr) net.IP {
	u, ok := ra.(*net.UDPAddr)
	if !ok {
		return nil
	}
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: u.IP, Port: 137})
	if err != nil {
		return nil
	}
	defer c.Close()
	if la, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return la.IP.To4()
	}
	return nil
}

// nbnsAnswer: positive Antwort fuer eine Namensabfrage (Opcode 0, Typ NB) auf computerName()
// mit Suffix 0x00 oder 0x20, sonst nil.
func nbnsAnswer(q []byte, ip net.IP) []byte {
	if len(ip) != 4 || len(q) < 12+34+4 {
		return nil
	}
	flags := binary.BigEndian.Uint16(q[2:4])
	if flags&0x8000 != 0 || (flags>>11)&0xf != 0 || binary.BigEndian.Uint16(q[4:6]) != 1 {
		return nil
	}
	nm := q[12 : 12+34]
	if nm[0] != 0x20 || nm[33] != 0 {
		return nil
	}
	var raw [16]byte
	for i := 0; i < 16; i++ {
		a, b := nm[1+2*i], nm[2+2*i]
		if a < 'A' || a > 'P' || b < 'A' || b > 'P' {
			return nil
		}
		raw[i] = (a-'A')<<4 | (b - 'A')
	}
	if binary.BigEndian.Uint16(q[46:48]) != 0x0020 || (raw[15] != 0x00 && raw[15] != 0x20) {
		return nil
	}
	want := strings.ToUpper(computerName())
	if len(want) > 15 {
		want = want[:15]
	}
	if strings.ToUpper(strings.TrimRight(string(raw[:15]), " ")) != want {
		return nil
	}
	r := make([]byte, 0, 62)
	r = append(r, q[0], q[1], 0x85, 0x00, 0, 0, 0, 1, 0, 0, 0, 0)
	r = append(r, nm...)
	r = append(r, 0x00, 0x20, 0x00, 0x01) // NB, IN
	r = append(r, 0, 0, 0x01, 0x2c)       // TTL 300 s
	r = append(r, 0x00, 0x06, 0x00, 0x00) // RDLENGTH 6, NB_FLAGS: B-Knoten, eindeutig
	r = append(r, ip...)
	return r
}

// nbnsAllow: nur Anfragen aus den eigenen Netzen (kein Reflektieren fuer gefaelschte Absender von
// ausserhalb) und hoechstens nbnsRate je Absender und Sekunde.
const nbnsRate = 10

var nbnsLim struct {
	mu    sync.Mutex
	sec   int64
	count map[string]int
}

func nbnsAllow(ra net.Addr) bool {
	u, ok := ra.(*net.UDPAddr)
	if !ok || !sameNetwork(u.IP) {
		return false
	}
	nbnsLim.mu.Lock()
	defer nbnsLim.mu.Unlock()
	if now := time.Now().Unix(); now != nbnsLim.sec || len(nbnsLim.count) > 4096 {
		nbnsLim.sec, nbnsLim.count = now, map[string]int{}
	}
	k := u.IP.String()
	nbnsLim.count[k]++
	return nbnsLim.count[k] <= nbnsRate
}

// sameNetwork: liegt ip in einem Netz einer eigenen Schnittstelle?
func sameNetwork(ip net.IP) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}
